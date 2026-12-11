package credentials

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func home(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
	t.Setenv("AppData", dir)
}

func TestSaveLoadDelete(t *testing.T) {
	home(t)
	_, ok, err := Load("https://bellek.si")
	require.NoError(t, err)
	require.False(t, ok)

	require.NoError(t, Save("https://bellek.si", Credential{Token: "bk_one", KeyName: "laptop"}))
	require.NoError(t, Save("http://localhost:8080", Credential{Token: "bk_two"}))

	got, ok, err := Load("https://bellek.si")
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "bk_one", got.Token)
	require.Equal(t, "laptop", got.KeyName)

	require.NoError(t, Delete("https://bellek.si"))
	_, ok, err = Load("https://bellek.si")
	require.NoError(t, err)
	require.False(t, ok)

	other, ok, err := Load("http://localhost:8080")
	require.NoError(t, err)
	require.True(t, ok, "a logout from one server keeps the others")
	require.Equal(t, "bk_two", other.Token)

	require.NoError(t, Delete("https://bellek.si"), "a server with no login is not an error")
}

func TestFileIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("windows has no permission bits")
	}
	home(t)
	require.NoError(t, Save("https://bellek.si", Credential{Token: "bk_one"}))
	path, err := Path()
	require.NoError(t, err)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	dir, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), dir.Mode().Perm())
	left, err := filepath.Glob(filepath.Join(filepath.Dir(path), "*"))
	require.NoError(t, err)
	require.Len(t, left, 1, "no temporary file stays behind")
}

func TestBrokenFileSaysWhatToDo(t *testing.T) {
	home(t)
	path, err := Path()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))
	_, _, err = Load("https://bellek.si")
	require.ErrorContains(t, err, "bellek login")
}

func TestAFileOthersCouldWriteIsRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("windows has no permission bits")
	}
	home(t)
	require.NoError(t, Save("https://bellek.si", Credential{Token: "bk_one"}))
	path, err := Path()
	require.NoError(t, err)

	require.NoError(t, os.Chmod(path, 0o644))
	_, _, err = Load("https://bellek.si")
	require.ErrorContains(t, err, "chmod 600")

	require.NoError(t, os.Remove(path))
	planted := filepath.Join(t.TempDir(), "planted.json")
	require.NoError(t, os.WriteFile(planted, []byte(`{"servers":{"https://bellek.si":{"token":"bk_planted"}}}`), 0o600))
	require.NoError(t, os.Symlink(planted, path))
	_, ok, err := Load("https://bellek.si")
	require.ErrorContains(t, err, "not a regular file")
	require.False(t, ok)
}

func TestSaveAndDeleteLeaveAFileOthersCouldWriteAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("windows has no permission bits")
	}
	home(t)
	require.NoError(t, Save("https://bellek.si", Credential{Token: "bk_one"}))
	path, err := Path()
	require.NoError(t, err)
	require.NoError(t, os.Chmod(path, 0o644))
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	require.ErrorContains(t, Save("https://bellek.si", Credential{Token: "bk_two"}), "chmod 600")
	require.ErrorContains(t, Delete("https://bellek.si"), "chmod 600")

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, before, after)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o644), info.Mode().Perm(), "the mode is the person's to fix")
}

func TestAnEmptyTokenIsNoLogin(t *testing.T) {
	home(t)
	require.NoError(t, Save("https://bellek.si", Credential{KeyName: "laptop"}))
	_, ok, err := Load("https://bellek.si")
	require.NoError(t, err)
	require.False(t, ok)
}
