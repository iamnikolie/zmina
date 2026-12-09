package bridge

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBootFileIsWrittenPrivateAndTakenOnce(t *testing.T) {
	path := BootFile(filepath.Join(t.TempDir(), "codex"), "zm-dev")
	require.NoError(t, WriteBoot(path, "read the brief [zmina:abcdefghijkl]"))

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	dir, err := os.Stat(filepath.Dir(path))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o700), dir.Mode().Perm())

	boot, err := TakeBoot(path)
	require.NoError(t, err)
	assert.Equal(t, "read the brief [zmina:abcdefghijkl]", boot)
	assert.NoFileExists(t, path)

	_, err = TakeBoot(path)
	require.Error(t, err, "read once")
}

func TestTakeBootRefusesALink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "elsewhere")
	require.NoError(t, os.WriteFile(target, []byte("x"), 0o600))

	link := filepath.Join(dir, "boot")
	require.NoError(t, os.Symlink(target, link))

	_, err := TakeBoot(link)
	require.ErrorContains(t, err, "not a regular file")
	assert.FileExists(t, target, "what it points at is left alone")
}
