package ssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"github.com/rs/zerolog/log"
	"github.com/thomiceli/opengist/internal/config"
	"github.com/thomiceli/opengist/internal/db"
	"golang.org/x/crypto/ssh"
	"gorm.io/gorm"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func Start() {
	if !config.C.SshBuiltin() {
		return
	}

	sshConfig := &ssh.ServerConfig{
		PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			strKey := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
			exists, err := db.SSHKeyDoesExists(strKey)
			if !exists || err != nil {
				if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					errorSsh("Failed to check SSH key", err)
					return nil, err
				}

				log.Warn().Msg("Invalid SSH authentication attempt from " + conn.RemoteAddr().String())
				return nil, errors.New("unknown public key")
			}
			return &ssh.Permissions{Extensions: map[string]string{"key": strKey}}, nil
		},
		AuthLogCallback: logAuthAttempt,
	}

	key, err := setupHostKey()
	if err != nil {
		log.Fatal().Err(err).Msg("SSH: Could not setup host key")
	}

	sshConfig.AddHostKey(key)
	go listen(sshConfig)
}

// logAuthAttempt warns about the failed authentication attempts that
// PublicKeyCallback doesn't see, like bots trying passwords, so they show up
// with the client address (and can be banned by fail2ban).
func logAuthAttempt(conn ssh.ConnMetadata, method string, err error) {
	// Clients start with "none" to get the methods the server accepts, and
	// unknown public keys are already logged by PublicKeyCallback
	if err == nil || method == "none" || method == "publickey" {
		return
	}

	// The method name is chosen by the client, don't log arbitrary values
	if method != "password" && method != "keyboard-interactive" {
		method = "other"
	}

	log.Warn().Str("method", method).Msg("Invalid SSH authentication attempt from " + conn.RemoteAddr().String())
}

func listen(serverConfig *ssh.ServerConfig) {
	addr := net.JoinHostPort(config.C.SshHost, config.C.SshPort)
	log.Info().Msg("Starting SSH server on ssh://" + addr)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal().Err(err).Msg("SSH: Failed to start SSH server")
	}
	defer listener.Close()

	for {
		nConn, err := listener.Accept()
		if err != nil {
			errorSsh("Failed to accept incoming connection", err)
			continue
		}

		go func() {
			sConn, channels, reqs, err := ssh.NewServerConn(nConn, serverConfig)
			if err != nil {
				var authErr *ssh.ServerAuthError
				if errors.As(err, &authErr) {
					// The client failed to log in, which is not a server error.
					// Its attempts are logged as warnings by the auth callbacks.
					log.Debug().Err(err).Msg("SSH: Authentication failed from " + nConn.RemoteAddr().String())
				} else if err != io.EOF && !errors.Is(err, syscall.ECONNRESET) {
					errorSsh("Failed to handshake", err)
				}
				return
			}

			go ssh.DiscardRequests(reqs)
			go handleConnexion(channels, sConn.Permissions.Extensions["key"], sConn.RemoteAddr().String())
		}()
	}
}

func handleConnexion(channels <-chan ssh.NewChannel, key string, ip string) {
	for channel := range channels {
		if channel.ChannelType() != "session" {
			_ = channel.Reject(ssh.UnknownChannelType, "Unknown channel type")
			continue
		}

		ch, reqs, err := channel.Accept()
		if err != nil {
			errorSsh("Could not accept channel", err)
			continue
		}

		go func(in <-chan *ssh.Request) {
			defer func() {
				_ = ch.Close()
			}()
			for req := range in {
				switch req.Type {
				case "env":

				case "shell":
					_, _ = ch.Write([]byte("Successfully connected to Opengist SSH server.\r\n"))
					_, _ = ch.SendRequest("exit-status", false, []byte{0, 0, 0, 0})
					return
				case "exec":
					payloadCmd := string(req.Payload)
					i := strings.Index(payloadCmd, "git")
					if i != -1 {
						payloadCmd = payloadCmd[i:]
					}

					if err = RunGitCommand(ch, ch, ch, payloadCmd, key, ip); err != nil {
						_, _ = ch.Stderr().Write([]byte("Opengist: " + err.Error() + "\r\n"))
					}
					_, _ = ch.SendRequest("exit-status", false, []byte{0, 0, 0, 0})
					return
				}
			}
		}(reqs)
	}
}

func setupHostKey() (ssh.Signer, error) {
	dir := filepath.Join(config.GetHomeDir(), "ssh")

	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}

	keyPath := filepath.Join(dir, "opengist-ed25519")
	if _, err := os.Stat(keyPath); errors.Is(err, os.ErrNotExist) {
		if err = generateHostKey(keyPath); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}

	keyData, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, err
	}

	signer, err := ssh.ParsePrivateKey(keyData)
	if err != nil {
		return nil, err
	}

	return signer, nil
}

func generateHostKey(keyPath string) error {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}

	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		return err
	}

	return os.WriteFile(keyPath, pem.EncodeToMemory(block), 0600)
}

func errorSsh(message string, err error) {
	log.Error().Err(err).Msg("SSH: " + message)
}
