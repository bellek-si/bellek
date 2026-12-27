//go:build darwin || linux

package config

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLoadRefusesAProjectFileBehindALink(t *testing.T) {
	clearEnv(t)
	t.Setenv("BELLEK_TOKEN", testToken)
	target := filepath.Join(t.TempDir(), "settings")
	require.NoError(t, os.WriteFile(target, []byte("BELLEK_TOKEN=bk_x"), 0o600))
	require.NoError(t, os.Symlink(target, ".env"))
	_, err := LoadWithoutKey()
	require.ErrorIs(t, err, ErrProjectFile)
}

func TestLoadDoesNotWaitOnAProjectFileThatIsAPipe(t *testing.T) {
	clearEnv(t)
	require.NoError(t, syscall.Mkfifo(".env", 0o600))
	loaded := make(chan error, 1)
	go func() {
		_, err := LoadWithoutKey()
		loaded <- err
	}()
	select {
	case err := <-loaded:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the load waits for someone to write to the pipe")
	}
}
