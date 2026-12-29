package git

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/rs/zerolog/log"
	"github.com/thomiceli/opengist/internal/config"
)

var (
	ReposDirectory = "repos"
)

const truncateLimit = 2 << 18
const diffSize = 2 << 12
const maxFilesPerDiffCommit = 10

type RevisionNotFoundError struct{}

func (m *RevisionNotFoundError) Error() string {
	return "revision not found"
}

func RepositoryPath(user string, gist string) string {
	return filepath.Join(config.GetHomeDir(), ReposDirectory, strings.ToLower(user), gist)
}

func UserRepositoriesPath(user string) string {
	return filepath.Join(config.GetHomeDir(), ReposDirectory, strings.ToLower(user))
}

// IsValidDirectoryName reports whether name can be used as a single directory name:
// it is not empty, not "." or ".." and contains no slash or backslash.
func IsValidDirectoryName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`)
}

func RepositoryUrl(ctx echo.Context, user string, gist string) string {
	httpProtocol := "http"
	if ctx.Request().TLS != nil || ctx.Request().Header.Get("X-Forwarded-Proto") == "https" {
		httpProtocol = "https"
	}

	var baseHttpUrl string
	// if a custom external url is set, use it
	if config.C.ExternalUrl != "" {
		baseHttpUrl = config.C.ExternalUrl
	} else {
		baseHttpUrl = httpProtocol + "://" + ctx.Request().Host
	}

	return fmt.Sprintf("%s/%s/%s", baseHttpUrl, user, gist)
}

func TmpRepositoryPath(gistId string) string {
	dirname := TmpRepositoriesPath()
	return filepath.Join(dirname, gistId)
}

func TmpRepositoriesPath() string {
	return filepath.Join(config.GetHomeDir(), "tmp", "repos")
}

func InitRepository(user string, gist string) error {
	if !IsValidDirectoryName(user) || !IsValidDirectoryName(gist) {
		return fmt.Errorf("refusing to init repository with invalid user %q or gist %q", user, gist)
	}
	repositoryPath := RepositoryPath(user, gist)

	var args []string
	args = append(args, "init")
	if config.C.GitDefaultBranch != "" {
		args = append(args, "--initial-branch", config.C.GitDefaultBranch)
	}
	args = append(args, "--bare", repositoryPath)

	cmd := exec.Command("git", args...)

	if err := cmd.Run(); err != nil {
		return err
	}

	return CreateDotGitFiles(user, gist)
}

func CountCommits(user string, gist string) (string, error) {
	repositoryPath := RepositoryPath(user, gist)

	cmd := exec.Command(
		"git",
		"rev-list",
		"--all",
		"--count",
	)
	cmd.Dir = repositoryPath

	stdout, err := cmd.Output()
	return strings.TrimSuffix(string(stdout), "\n"), err
}

func GetFilesOfRepository(user string, gist string, revision string) ([]string, error) {
	repositoryPath := RepositoryPath(user, gist)

	cmd := exec.Command(
		"git",
		"ls-tree",
		"--name-only",
		"--end-of-options",
		revision,
	)
	cmd.Dir = repositoryPath

	stdout, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	slice := strings.Split(string(stdout), "\n")
	for i, s := range slice {
		slice[i] = convertOctalToUTF8(s)
	}
	return slice[:len(slice)-1], nil
}

type catFileBatch struct {
	Name, Hash, Content string
	Size                uint64
	Truncated           bool
}

func CatFileBatch(user string, gist string, revision string, truncate bool) ([]*catFileBatch, bool, error) {
	repositoryPath := RepositoryPath(user, gist)
	maxFiles := 50

	lsTreeCmd := exec.Command("git", "ls-tree", "-l", "--end-of-options", revision)
	lsTreeCmd.Dir = repositoryPath

	var lsTreeStderr bytes.Buffer
	lsTreeCmd.Stderr = &lsTreeStderr

	lsTreeStdout, err := lsTreeCmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err = lsTreeCmd.Start(); err != nil {
		return nil, false, err
	}

	fileMap := make([]*catFileBatch, 0)
	gistTruncated := false

	scanner := bufio.NewScanner(lsTreeStdout)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		if truncate && len(fileMap) >= maxFiles {
			gistTruncated = true
			break
		}

		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 {
			continue // Skip lines that don't have enough fields
		}

		hash := fields[2]
		size, err := strconv.ParseUint(fields[3], 10, 64)
		if err != nil {
			continue // Skip lines with invalid size field
		}
		name := strings.Join(fields[4:], " ") // File name may contain spaces

		fileMap = append(fileMap, &catFileBatch{
			Hash: hash,
			Size: size,
			Name: convertOctalToUTF8(name),
		})
	}
	scanErr := scanner.Err()

	// Closing the read end before git is done writing causes git's next write
	// to fail (SIGPIPE on Unix, broken-pipe error on Windows). That shows up as
	// a non-zero exit from Wait, but it's expected when we stop early — so we
	// only treat the Wait error as real if git actually printed something to stderr.
	_ = lsTreeStdout.Close()
	waitErr := lsTreeCmd.Wait()
	if scanErr != nil {
		return nil, false, scanErr
	}
	if waitErr != nil && lsTreeStderr.Len() > 0 {
		return nil, false, waitErr
	}

	catFileCmd := exec.Command("git", "cat-file", "--batch")
	catFileCmd.Dir = repositoryPath
	stdin, err := catFileCmd.StdinPipe()
	if err != nil {
		return nil, false, err
	}
	stdout, err := catFileCmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err = catFileCmd.Start(); err != nil {
		return nil, false, err
	}

	reader := bufio.NewReader(stdout)

	for _, file := range fileMap {
		_, err = stdin.Write([]byte(file.Hash + "\n"))
		if err != nil {
			return nil, false, err
		}

		header, err := reader.ReadString('\n')
		if err != nil {
			return nil, false, err
		}

		parts := strings.Fields(header)
		if len(parts) < 3 {
			continue // Not a valid header (e.g. "<hash> missing"), skip this entry
		}

		size, err := strconv.ParseUint(parts[2], 10, 64)
		if err != nil {
			return nil, false, err
		}

		// Don't truncate Jupyter notebooks
		if strings.EqualFold(filepath.Ext(file.Name), ".ipynb") {
			truncate = false
		}

		sizeToRead := size
		if truncate && sizeToRead > truncateLimit {
			sizeToRead = truncateLimit
		}

		// Read exactly size bytes from header, or the max allowed if truncated
		content := make([]byte, sizeToRead)
		if _, err = io.ReadFull(reader, content); err != nil {
			return nil, false, err
		}

		file.Content = string(content)

		if truncate && size > truncateLimit {
			// skip other bytes if truncated
			if _, err = reader.Discard(int(size - truncateLimit)); err != nil {
				return nil, false, err
			}
			file.Truncated = true
		}

		// Read the blank line following the content
		if _, err := reader.ReadByte(); err != nil {
			return nil, false, err
		}
	}

	if err = stdin.Close(); err != nil {
		return nil, false, err
	}

	if err = catFileCmd.Wait(); err != nil {
		return nil, false, err
	}

	return fileMap, gistTruncated, nil
}

func GetFileContent(user string, gist string, revision string, filename string, truncate bool) (string, bool, error) {
	repositoryPath := RepositoryPath(user, gist)

	var maxBytes int64 = -1
	if truncate {
		maxBytes = truncateLimit
	}

	// Set up a context with a timeout
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(
		ctx,
		"git",
		"--no-pager",
		"show",
		"--end-of-options",
		revision+":"+convertURLToOctal(filename),
	)
	cmd.Dir = repositoryPath

	output, err := cmd.Output()
	if err != nil {
		return "", false, err
	}

	content, truncated, err := truncateCommandOutput(bytes.NewReader(output), maxBytes)
	if err != nil {
		return "", false, err
	}

	return content, truncated, nil
}

func GetFileSize(user string, gist string, revision string, filename string) (uint64, error) {
	repositoryPath := RepositoryPath(user, gist)

	cmd := exec.Command(
		"git",
		"cat-file",
		"-s",
		"--end-of-options",
		revision+":"+convertURLToOctal(filename),
	)
	cmd.Dir = repositoryPath

	stdout, err := cmd.Output()
	if err != nil {
		return 0, err
	}

	return strconv.ParseUint(strings.TrimSuffix(string(stdout), "\n"), 10, 64)
}

// GetLog returns commits walked from `revision` (typically "HEAD" or a
// specific SHA), skipping `skip` rows from the top of the walk and limited
// to `limit` rows. Pass "HEAD" for the gist's full history; pass a SHA to
// see the history ending at (and including) that commit.
func GetLog(user string, gist string, revision string, skip int, limit int) ([]*Commit, error) {
	repositoryPath := RepositoryPath(user, gist)

	cmd := exec.Command(
		"git",
		"--no-pager",
		"log",
		"-n",
		strconv.Itoa(limit),
		"--no-color",
		"-p",
		"--skip",
		strconv.Itoa(skip),
		"--format=format:c %H%na %aN%nm %ae%nt %at",
		"--shortstat",
		"--end-of-options",
		revision,
	)
	cmd.Dir = repositoryPath
	stdout, _ := cmd.StdoutPipe()
	err := cmd.Start()
	if err != nil {
		return nil, err
	}
	defer func(cmd *exec.Cmd) {
		waitErr := cmd.Wait()
		if waitErr != nil {
			err = waitErr
		}
	}(cmd)

	return parseLog(stdout, maxFilesPerDiffCommit, diffSize)
}

func CloneTmp(user string, gist string, email string, remove bool) (string, error) {
	repositoryPath := RepositoryPath(user, gist)
	tmpPath := TmpRepositoriesPath()
	if err := os.MkdirAll(tmpPath, 0755); err != nil {
		return "", err
	}

	// Every write operation needs its own checkout. Reusing the gist ID here
	// lets concurrent requests remove and replace path components between the
	// symlink validation and the eventual write.
	tmpRepositoryPath, err := os.MkdirTemp(tmpPath, gist+"-")
	if err != nil {
		return "", err
	}
	gistTmpId := filepath.Base(tmpRepositoryPath)
	cleanup := func() {
		_ = os.RemoveAll(tmpRepositoryPath)
	}

	cmd := exec.Command("git", "clone", repositoryPath, gistTmpId)
	cmd.Dir = tmpPath
	if err = cmd.Run(); err != nil {
		cleanup()
		return "", err
	}

	// remove every file (keep the .git directory)
	// useful when user wants to edit multiple files from an existing gist
	if remove {
		if err = removeFilesExceptGit(tmpRepositoryPath); err != nil {
			cleanup()
			return "", err
		}
	}
	cmd = exec.Command("git", "config", "--local", "user.name", user)
	cmd.Dir = tmpRepositoryPath
	if err = cmd.Run(); err != nil {
		cleanup()
		return "", err
	}

	cmd = exec.Command("git", "config", "--local", "user.email", email)
	cmd.Dir = tmpRepositoryPath
	if err = cmd.Run(); err != nil {
		cleanup()
		return "", err
	}

	return gistTmpId, nil
}

func DeleteTmpRepository(gistTmpId string) error {
	return os.RemoveAll(TmpRepositoryPath(gistTmpId))
}

func ForkClone(userSrc string, gistSrc string, userDst string, gistDst string) error {
	if !IsValidDirectoryName(userDst) || !IsValidDirectoryName(gistDst) {
		return fmt.Errorf("refusing to fork repository to invalid user %q or gist %q", userDst, gistDst)
	}
	repositoryPathSrc := RepositoryPath(userSrc, gistSrc)
	repositoryPathDst := RepositoryPath(userDst, gistDst)

	cmd := exec.Command("git", "clone", "--bare", repositoryPathSrc, repositoryPathDst)
	if err := cmd.Run(); err != nil {
		return err
	}

	return CreateDotGitFiles(userDst, gistDst)
}

func SetFileContent(gistTmpId string, filename string, content string) error {
	repositoryPath := TmpRepositoryPath(gistTmpId)

	root, err := os.OpenRoot(repositoryPath)
	if err != nil {
		return err
	}
	defer root.Close()

	// Files in a gist can originate from an untrusted Git push. Refuse to
	// follow any symlink in the path: otherwise a subsequent web edit (for
	// example, toggling a Markdown checkbox) could write outside the temporary
	// clone or into its .git directory.
	cleanPath := filepath.Clean(filename)
	if filepath.IsAbs(filename) || cleanPath == ".." || strings.HasPrefix(cleanPath, ".."+string(filepath.Separator)) {
		return fmt.Errorf("file path %q escapes the repository", filename)
	}

	currentPath := ""
	for _, component := range strings.Split(cleanPath, string(filepath.Separator)) {
		if currentPath == "" {
			currentPath = component
		} else {
			currentPath = filepath.Join(currentPath, component)
		}

		info, err := root.Lstat(currentPath)
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to write through symbolic link %q", currentPath)
		}
	}

	return root.WriteFile(cleanPath, []byte(content), 0644)
}

func MoveFileToRepository(gistTmpId string, filename string, sourcePath string) error {
	repositoryPath := TmpRepositoryPath(gistTmpId)
	destPath := filepath.Join(repositoryPath, filename)

	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return err
	}

	return os.Rename(sourcePath, destPath)
}

func AddAll(gistTmpId string) error {
	tmpPath := TmpRepositoryPath(gistTmpId)

	// in case of a change where only a file name has its case changed
	cmd := exec.Command("git", "rm", "-r", "--cached", "--ignore-unmatch", ".")
	cmd.Dir = tmpPath
	err := cmd.Run()
	if err != nil {
		return err
	}

	cmd = exec.Command("git", "add", "-A")
	cmd.Dir = tmpPath

	return cmd.Run()
}

func CommitRepository(gistTmpId string, authorName string, authorEmail string) error {
	cmd := exec.Command("git",
		"commit",
		"--allow-empty",
		"-m",
		"Opengist commit",
		"--author",
		fmt.Sprintf("%s <%s>", authorName, authorEmail),
	)
	tmpPath := TmpRepositoryPath(gistTmpId)
	cmd.Dir = tmpPath

	return cmd.Run()
}

func Push(gistTmpId string) error {
	tmpRepositoryPath := TmpRepositoryPath(gistTmpId)
	cmd := exec.Command(
		"git",
		"push",
	)
	cmd.Dir = tmpRepositoryPath

	err := cmd.Run()
	if err != nil {
		return err
	}
	return os.RemoveAll(tmpRepositoryPath)
}

func DeleteRepository(user string, gist string) error {
	if !IsValidDirectoryName(user) || !IsValidDirectoryName(gist) {
		return fmt.Errorf("refusing to delete repository with invalid user %q or gist %q", user, gist)
	}
	return os.RemoveAll(RepositoryPath(user, gist))
}

func UpdateServerInfo(user string, gist string) error {
	repositoryPath := RepositoryPath(user, gist)

	cmd := exec.Command("git", "update-server-info")
	cmd.Dir = repositoryPath
	return cmd.Run()
}

func RPC(user string, gist string, service string) ([]byte, error) {
	repositoryPath := RepositoryPath(user, gist)

	cmd := exec.Command("git", service, "--stateless-rpc", "--advertise-refs", ".")
	cmd.Dir = repositoryPath
	stdout, err := cmd.Output()
	return stdout, err
}

func GcRepos() error {
	subdirs, err := os.ReadDir(filepath.Join(config.GetHomeDir(), ReposDirectory))
	if err != nil {
		return err
	}

	for _, subdir := range subdirs {
		if !subdir.IsDir() {
			continue
		}

		subRoot := filepath.Join(config.GetHomeDir(), ReposDirectory, subdir.Name())

		gitRepos, err := os.ReadDir(subRoot)
		if err != nil {
			log.Warn().Err(err).Msg("Cannot read directory")
			continue
		}

		for _, repo := range gitRepos {
			if !repo.IsDir() {
				continue
			}

			repoPath := filepath.Join(subRoot, repo.Name())

			log.Info().Msg("Running git gc for repository " + repoPath)

			cmd := exec.Command("git", "gc")
			cmd.Dir = repoPath
			err = cmd.Run()
			if err != nil {
				log.Warn().Err(err).Msg("Cannot run git gc for repository " + repoPath)
				continue
			}
		}
	}

	return err
}

func ResetHooks() error {
	entries, err := filepath.Glob(filepath.Join(config.GetHomeDir(), ReposDirectory, "*", "*"))
	if err != nil {
		return err
	}

	for _, e := range entries {
		repoPath := strings.Split(e, string(os.PathSeparator))
		if err := CreateDotGitFiles(repoPath[len(repoPath)-2], repoPath[len(repoPath)-1]); err != nil {
			log.Error().Err(err).Msgf("Cannot reset hooks for repository %s/%s", repoPath[len(repoPath)-2], repoPath[len(repoPath)-1])
		}
	}

	return nil
}

func HasNoCommits(user string, gist string) (bool, error) {
	repositoryPath := RepositoryPath(user, gist)

	cmd := exec.Command("git", "rev-parse", "--all")
	cmd.Dir = repositoryPath

	var out bytes.Buffer
	cmd.Stdout = &out

	if err := cmd.Run(); err != nil {
		return false, err
	}

	if out.String() == "" {
		return true, nil // No commits exist
	}

	return false, nil // Commits exist
}

func GetGitVersion() (string, error) {
	cmd := exec.Command("git", "--version")
	stdout, err := cmd.Output()
	if err != nil {
		return "", err
	}

	versionFields := strings.Fields(string(stdout))
	if len(versionFields) < 3 {
		return string(stdout), nil
	}

	return versionFields[2], nil
}

func CreateDotGitFiles(user string, gist string) error {
	repositoryPath := RepositoryPath(user, gist)

	f1, err := os.OpenFile(filepath.Join(repositoryPath, "git-daemon-export-ok"), os.O_RDONLY|os.O_CREATE, 0644)
	if err != nil {
		return err
	}
	defer f1.Close()

	if os.Getenv("OPENGIST_SKIP_GIT_HOOKS") != "1" {
		for _, hook := range []string{"pre-receive", "post-receive"} {
			if err = createDotGitHookFile(repositoryPath, hook, fmt.Sprintf(hookTemplate, hook)); err != nil {
				return err
			}
		}
	}

	return nil
}

func DeleteUserDirectory(user string) error {
	// An empty user resolves to the repos directory holding every user's repositories,
	// and a user that is not a single directory name to another directory
	if !IsValidDirectoryName(user) {
		return fmt.Errorf("refusing to delete user directory with invalid user %q", user)
	}
	return os.RemoveAll(UserRepositoriesPath(user))
}

// RenameUserDirectory moves the repositories directory of a user to the one of their new username.
func RenameUserDirectory(user string, newUser string) error {
	if !IsValidDirectoryName(user) || !IsValidDirectoryName(newUser) {
		return fmt.Errorf("refusing to rename user directory with invalid user %q or %q", user, newUser)
	}

	sourceDir := UserRepositoriesPath(user)
	destinationDir := UserRepositoriesPath(newUser)
	if sourceDir != destinationDir {
		if _, err := os.Stat(sourceDir); !os.IsNotExist(err) {
			return os.Rename(sourceDir, destinationDir)
		}
	}
	return nil
}

func createDotGitHookFile(repositoryPath string, hook string, content string) error {
	preReceiveDst, err := os.OpenFile(filepath.Join(repositoryPath, "hooks", hook), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0744)
	if err != nil {
		return err
	}

	if _, err = preReceiveDst.WriteString(content); err != nil {
		return err
	}
	defer preReceiveDst.Close()

	return nil
}

func removeFilesExceptGit(dir string) error {
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && filepath.Base(path) == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			return os.Remove(path)
		}
		return nil
	})
}

func convertOctalToUTF8(name string) string {
	name = strings.Trim(name, `"`)
	utf8Name, err := strconv.Unquote(name)
	if err != nil {
		utf8Name, err = strconv.Unquote(`"` + name + `"`)
		if err != nil {
			return name
		}
	}
	return utf8Name
}

func convertUTF8ToOctal(name string) string {
	if strings.Contains(name, "\\") {
		return name
	}

	needsQuoting := false
	for _, r := range name {
		if r > 127 {
			needsQuoting = true
			break
		}
	}

	if !needsQuoting {
		return name
	}

	quoted := fmt.Sprintf("%q", name)
	return strings.Trim(quoted, `"`)
}

func convertURLToOctal(name string) string {
	decoded, err := url.PathUnescape(name)
	if err != nil {
		return name
	}

	return convertUTF8ToOctal(decoded)
}

const hookTemplate = `#!/bin/sh
"$OG_OPENGIST_HOME_INTERNAL/symlinks/opengist" --config=$OG_OPENGIST_HOME_INTERNAL/symlinks/config.yml hook %s
`
