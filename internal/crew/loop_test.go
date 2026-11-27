package crew

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const loopRoles = "namespace: /ns\nroles:\n  dispatcher:\n  dev:\n"

// loop is off unless the crew file names it; a block needs repo, and install may be written only as off. A relative repo is
// the crew's dir's.
func TestLoopKey(t *testing.T) {
	c, err := Load(write(t, loopRoles))
	require.NoError(t, err)
	assert.False(t, c.Loop.On())
	assert.Empty(t, c.LoopRepo())

	c, err = Load(write(t, "loop: off\n"+loopRoles))
	require.NoError(t, err)
	assert.False(t, c.Loop.On())

	c, err = Load(write(t, "loop: {repo: /src/acme}\n"+loopRoles))
	require.NoError(t, err)
	require.True(t, c.Loop.On())
	assert.Equal(t, "/src/acme", c.LoopRepo())
	assert.Empty(t, c.Warnings)

	c, err = Load(write(t, "loop:\n  repo: acme\n  install: off\n"+loopRoles))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(c.Dir, "acme"), c.LoopRepo())
}

func TestLoopRefusesWhatItCannotRead(t *testing.T) {
	for body, says := range map[string]string{
		"loop: on\n":             "want off or",
		"loop: [a]\n":            "want off or",
		"loop: {install: off}\n": "loop needs repo",
		"loop: {repo: /src/acme, install: macos}\n": "loop install is off, not \"macos\": the loop only merges; install by hand",
		"loop: {repo: /src/acme, check: 30m}\n":     `loop has no key "check"`,
		"loop: {repo: [/src/acme]}\n":               "loop repo is one value",
	} {
		_, err := Load(write(t, body+loopRoles))
		assert.ErrorContains(t, err, says, body)
	}
}
