package antigravity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBootIsPrivateAndTakenOnce(t *testing.T) {
	state := filepath.Join(t.TempDir(), "antigravity")
	path := BootFile(state, "zm-dev")
	assert.Equal(t, filepath.Join(state, "boot", "zm-dev"), path)

	require.NoError(t, WriteBoot(path, "read the brief [zmina:abcdefghijkl]"))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	boot, err := TakeBoot(path)
	require.NoError(t, err)
	assert.Equal(t, "read the brief [zmina:abcdefghijkl]", boot)
	assert.NoFileExists(t, path)

	_, err = TakeBoot(path)
	assert.Error(t, err, "a boot is read once")
}
