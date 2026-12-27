package cmd

import (
	"io"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A command set aside is out of every list a reader meets (help all, the owner's page, the reference's index) and
// still runs: its own help prints, and the reference names it in the section of the set-aside ones.
func TestSetAsideCommandsAreOutOfTheHelpAndStillRun(t *testing.T) {
	root := NewRoot(io.Discard, io.Discard)

	all, err := zmHelp(t, "help", "all")
	require.NoError(t, err)

	page, err := zmHelp(t, "--help")
	require.NoError(t, err)

	front, err := zmHelp(t, "skill")
	require.NoError(t, err)
	assert.Contains(t, front, "- `set-aside` (")

	section, err := zmHelp(t, "skill", "set-aside")
	require.NoError(t, err)

	require.NotEmpty(t, setAside)

	for _, name := range setAside {
		c, _, err := root.Find([]string{name})
		require.NoError(t, err, name)
		require.Equal(t, name, c.Name())
		assert.True(t, c.Hidden, "%s is set aside and not hidden", name)

		line := regexp.MustCompile(`(?m)^  ` + regexp.QuoteMeta(name) + `\s`)
		assert.NotRegexp(t, line, all, "help all lists %s", name)
		assert.NotRegexp(t, line, page, "the owner's page lists %s", name)
		assert.NotContains(t, front, "- `"+name+"` (", "the reference's index lists %s", name)
		assert.Contains(t, section, "`"+name+"`", "the set-aside section does not name %s", name)

		one, err := zmHelp(t, "help", name)
		require.NoError(t, err, name)
		assert.Contains(t, one, "zmina "+name, "%s keeps its own help", name)
	}

	// The command a role's own instructions name stays in the help.
	c, _, err := root.Find([]string{"map"})
	require.NoError(t, err)
	assert.False(t, c.Hidden)
}
