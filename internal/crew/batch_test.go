package crew

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// batch is a role's own key: off by default, a duration from 1m to 1h, kept by its copies, written by seat set.
func TestBatchKey(t *testing.T) {
	c, err := Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n    batch: 5m\n  dev:\n  lead:\n    batch: 10m\n  ops:\n    batch: off\n"))
	require.NoError(t, err)
	assert.Zero(t, c.Roles["dev"].BatchWindow(), "off by default")
	assert.Zero(t, c.Roles["ops"].BatchWindow(), "off")
	assert.Equal(t, 5*time.Minute, c.Roles["dispatcher"].BatchWindow(), "the dispatcher's entry has one too")
	assert.Equal(t, 10*time.Minute, c.Roles["lead"].BatchWindow())
	assert.Equal(t, 10*time.Minute, c.Roles["lead"].Instance(2).BatchWindow(), "a copy keeps its role's")

	for _, v := range []string{"30s", "2h", "soon", "5"} {
		_, err := Load(write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n  dev:\n    batch: "+v+"\n"))
		assert.ErrorContains(t, err, "batch", v)
	}

	path := write(t, "dir: "+t.TempDir()+"\nroles:\n  dispatcher:\n  dev:\n")
	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.Set("dev", map[string]string{"batch": "5m"}))
	require.NoError(t, e.Save(), "seat set writes a value that loads")
	c, err = Load(path)
	require.NoError(t, err)
	assert.Equal(t, 5*time.Minute, c.Roles["dev"].BatchWindow())
}
