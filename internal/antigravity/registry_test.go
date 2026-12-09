package antigravity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/registry"
)

func TestRegistrySnapshots(t *testing.T) {
	reg := Registry{Dir: filepath.Join(t.TempDir(), "antigravity")}

	none, err := reg.ByPID(os.Getpid())
	require.NoError(t, err)
	assert.Nil(t, none, "no snapshot before the bridge saves one")
	assert.Nil(t, reg.LiveByName("zm-dev"))

	rec := Record{Session: registry.Session{PID: os.Getpid(), SessionID: "s1", Name: "zm-dev", Status: "idle"},
		Turn: registry.Turn{Ended: true, Context: 42}}
	require.NoError(t, reg.Save(rec))

	info, err := os.Stat(filepath.Join(reg.Dir, filepathPID()))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	s, err := reg.ByPID(os.Getpid())
	require.NoError(t, err)
	require.NotNil(t, s)
	assert.Equal(t, "s1", s.SessionID)
	assert.Equal(t, "zm-dev", reg.LiveByName("zm-dev").Name)
	assert.Nil(t, reg.LiveByName("zm-other"))

	last, err := reg.Last("s1")
	require.NoError(t, err)
	assert.Equal(t, 42, last.Context)

	// A snapshot whose process is gone is no live bridge.
	require.NoError(t, reg.Save(Record{Session: registry.Session{PID: 1 << 30, Name: "zm-gone"}}))
	assert.Nil(t, reg.LiveByName("zm-gone"))

	require.NoError(t, reg.Remove(os.Getpid()))
	require.NoError(t, reg.Remove(os.Getpid()), "removing what is gone is no error")
	s, err = reg.ByPID(os.Getpid())
	require.NoError(t, err)
	assert.Nil(t, s)
}

func filepathPID() string { return filepath.Base((&Registry{}).path(os.Getpid())) }
