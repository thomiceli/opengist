package ssh_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/config"
	"github.com/thomiceli/opengist/internal/ssh"
	webtest "github.com/thomiceli/opengist/internal/web/test"
	gossh "golang.org/x/crypto/ssh"
)

// logBuffer collects the JSON log lines written while a test runs, including
// the ones written by the SSH server goroutines.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *logBuffer) entries(t *testing.T) []map[string]any {
	var entries []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry))
		entries = append(entries, entry)
	}
	return entries
}

func captureLogs(t *testing.T) *logBuffer {
	logs := &logBuffer{}
	prevLogger := log.Logger
	log.Logger = zerolog.New(logs).Level(zerolog.DebugLevel)
	t.Cleanup(func() { log.Logger = prevLogger })
	return logs
}

// fakeConn implements the part of the connection metadata used for logging.
type fakeConn struct{ gossh.ConnMetadata }

func (fakeConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(203, 0, 113, 7), Port: 51234}
}

func TestLogAuthAttempt(t *testing.T) {
	logs := captureLogs(t)

	// Steps of a regular login, or already logged by PublicKeyCallback
	ssh.LogAuthAttempt(fakeConn{}, "none", gossh.ErrNoAuth)
	ssh.LogAuthAttempt(fakeConn{}, "publickey", errors.New("unknown public key"))
	ssh.LogAuthAttempt(fakeConn{}, "publickey", nil)
	require.Empty(t, logs.entries(t))

	ssh.LogAuthAttempt(fakeConn{}, "password", errors.New("ssh: password auth not configured"))
	ssh.LogAuthAttempt(fakeConn{}, "keyboard-interactive", errors.New("ssh: keyboard-interactive auth not configured"))
	// Other method names come from the client and are not logged as is
	ssh.LogAuthAttempt(fakeConn{}, "attempt from 192.0.2.1", errors.New(`ssh: unknown method "attempt from 192.0.2.1"`))

	entries := logs.entries(t)
	require.Len(t, entries, 3)
	for i, method := range []string{"password", "keyboard-interactive", "other"} {
		require.Equal(t, "warn", entries[i]["level"])
		require.Equal(t, method, entries[i]["method"])
		require.Equal(t, "Invalid SSH authentication attempt from 203.0.113.7:51234", entries[i]["message"])
	}
	require.NotContains(t, logs.String(), "192.0.2.1")
}

func TestFailedLoginIsNotAnError(t *testing.T) {
	webtest.Setup(t)
	defer webtest.Teardown(t)

	logs := captureLogs(t)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())

	config.C.SshGit = config.SshServerBuiltin
	config.C.SshHost, config.C.SshPort, err = net.SplitHostPort(addr)
	require.NoError(t, err)
	ssh.Start()

	// A key that isn't registered in Opengist
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := gossh.NewSignerFromKey(key)
	require.NoError(t, err)
	clientConfig := &gossh.ClientConfig{
		User:            "git",
		Auth:            []gossh.AuthMethod{gossh.PublicKeys(signer)},
		HostKeyCallback: gossh.InsecureIgnoreHostKey(),
	}

	// The server starts listening in the background
	require.Eventually(t, func() bool {
		_, err := gossh.Dial("tcp", addr, clientConfig)
		return err != nil && strings.Contains(err.Error(), "unable to authenticate")
	}, 5*time.Second, 50*time.Millisecond)

	// The failed handshake is logged once the client has hung up
	require.Eventually(t, func() bool {
		return strings.Contains(logs.String(), "SSH: Authentication failed from 127.0.0.1:")
	}, 5*time.Second, 50*time.Millisecond)

	var warned bool
	for _, entry := range logs.entries(t) {
		require.NotEqual(t, "error", entry["level"], entry["message"])
		if entry["level"] == "warn" && strings.HasPrefix(entry["message"].(string), "Invalid SSH authentication attempt from 127.0.0.1:") {
			warned = true
		}
	}
	require.True(t, warned, "the unknown key should be logged as an invalid authentication attempt")
}
