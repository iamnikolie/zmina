package crew

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRoleDirResolvesUnderEachNodesCrewDir(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	path := write(t, `dir: work
home: node1
nodes:
  node1: {dir: first}
  node2: {dir: ~/second}
roles:
  dispatcher: {}
  dev: {dir: api}
  ops: {dir: /opt/acme}
  analyst: {dir: ~/research}
`)

	for _, node := range []struct {
		name string
		dir  string
	}{
		{"node1", filepath.Join(filepath.Dir(path), "first")},
		{"node2", ExpandHome("~/second")},
	} {
		t.Run(node.name, func(t *testing.T) {
			c, err := LoadFor(path, node.name)
			require.NoError(t, err)
			assert.Equal(t, node.dir, c.Dir)
			assert.Equal(t, filepath.Join(node.dir, "api"), c.Roles["dev"].Dir)
			assert.True(t, c.Roles["dev"].ownDir)
			assert.Equal(t, node.dir, c.Roles["dispatcher"].Dir)
			assert.False(t, c.Roles["dispatcher"].ownDir)
			assert.Equal(t, "/opt/acme", c.Roles["ops"].Dir)
			assert.Equal(t, ExpandHome("~/research"), c.Roles["analyst"].Dir)
		})
	}
}

func TestRoleDirWithoutCrewDirUsesHome(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	c, err := Load(write(t, "roles:\n  dispatcher: {}\n  dev: {dir: api}\n"))
	require.NoError(t, err)
	assert.Equal(t, ExpandHome("~"), c.Dir)
	assert.Equal(t, c.Dir, c.Roles["dispatcher"].Dir)
	assert.Equal(t, ExpandHome("~/api"), c.Roles["dev"].Dir)
}
