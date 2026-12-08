package crew

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiffFilesNamesRolesAndKeys(t *testing.T) {
	a := []byte(`# here
nodes: {alpha: {}, beta: {}}
dispatcher: boss
roles:
  boss: {model: sonnet}
  dev: {model: opus, place: alpha, keep: manual}
  local: {}
`)
	b := []byte(`nodes: {alpha: {}, beta: {}}
dispatcher: boss
morning: off
roles:
  dev:
    keep: always
    model: opus
  boss: {model: sonnet}
  poller: {model: haiku}
`)

	d, err := DiffFiles(a, b)
	require.NoError(t, err)
	assert.Equal(t, []string{"local"}, d.OnlyA)
	assert.Equal(t, []string{"poller"}, d.OnlyB)
	assert.Equal(t, map[string][]string{"dev": {"keep", "place"}}, d.Roles)
	assert.Equal(t, []string{"morning"}, d.Keys)
	assert.False(t, d.Same())
	assert.Equal(t, []string{"roles only on here: local", "roles only on there: poller", "role dev differs in keep, place",
		"keys that differ: morning"}, d.Lines("here", "there"))

	same, err := DiffFiles(a, append([]byte("# a comment\n"), a...))
	require.NoError(t, err)
	assert.True(t, same.Same())
}

// Same reports two files that run the same.
func (d FileDiff) Same() bool {
	return len(d.OnlyA) == 0 && len(d.OnlyB) == 0 && len(d.Roles) == 0 && len(d.Keys) == 0
}
