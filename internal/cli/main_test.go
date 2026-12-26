package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/thomiceli/opengist/internal/config"
)

// setupSymlinkHome points Opengist at a temporary home directory and returns
// the paths createSymlink is expected to create in it.
func setupSymlinkHome(t *testing.T) (home, exe, cfg string) {
	t.Helper()

	home = t.TempDir()
	oldConfig := config.C
	t.Cleanup(func() { config.C = oldConfig })
	t.Setenv("OG_OPENGIST_HOME", home)
	t.Setenv("OG_OPENGIST_HOME_INTERNAL", "")
	require.NoError(t, config.InitConfig("", os.Stdout))

	return home, filepath.Join(home, "symlinks", "opengist"), filepath.Join(home, "symlinks", "config.yml")
}

func failSymlink(t *testing.T) {
	t.Helper()

	symlink = func(string, string) error { return errors.New("a required privilege is not held by the client") }
	t.Cleanup(func() { symlink = os.Symlink })
}

func requireSameContent(t *testing.T, expected, actual string) {
	t.Helper()

	want, err := os.ReadFile(expected)
	require.NoError(t, err)
	got, err := os.ReadFile(actual)
	require.NoError(t, err)
	require.True(t, string(want) == string(got), "%s should have the content of %s", actual, expected)
}

func TestCreateSymlink(t *testing.T) {
	home, exe, cfg := setupSymlinkHome(t)
	configPath := filepath.Join(t.TempDir(), "my-config.yml")
	require.NoError(t, os.WriteFile(configPath, []byte("log-level: info\n"), 0600))
	if err := os.Symlink(configPath, filepath.Join(t.TempDir(), "link")); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}

	// The second run replaces the links of the first one.
	for range 2 {
		require.NoError(t, createSymlink(home, configPath))

		self, err := os.Executable()
		require.NoError(t, err)
		target, err := os.Readlink(exe)
		require.NoError(t, err)
		require.Equal(t, self, target)
		target, err = os.Readlink(cfg)
		require.NoError(t, err)
		require.Equal(t, configPath, target)
	}
}

func TestCreateSymlink_CopiesWhenSymlinkFails(t *testing.T) {
	home, exe, cfg := setupSymlinkHome(t)
	failSymlink(t)
	configPath := filepath.Join(t.TempDir(), "my-config.yml")

	// The second run refreshes the copies of the first one.
	for _, content := range []string{"log-level: info\n", "log-level: warn\n"} {
		require.NoError(t, os.WriteFile(configPath, []byte(content), 0600))
		require.NoError(t, createSymlink(home, configPath))

		self, err := os.Executable()
		require.NoError(t, err)
		requireSameContent(t, self, exe)
		requireSameContent(t, configPath, cfg)

		for src, dst := range map[string]string{self: exe, configPath: cfg} {
			want, err := os.Stat(src)
			require.NoError(t, err)
			got, err := os.Lstat(dst)
			require.NoError(t, err)
			require.Equal(t, want.Mode(), got.Mode())
		}
	}
}

func TestCreateSymlink_MissingConfigWhenSymlinkFails(t *testing.T) {
	home, exe, cfg := setupSymlinkHome(t)
	failSymlink(t)

	require.NoError(t, createSymlink(home, filepath.Join(t.TempDir(), "missing.yml")))
	require.FileExists(t, exe)
	require.NoFileExists(t, cfg)
}
