package cmd

import (
	"io"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The owner's page (zmina --help) lists ownerCommands, and help all lists the owner's group (groupOwner): a name on the page that is no
// top-level command of that group would print a line for nothing, or none; a command of the group that is not on the page is only in help
// all, and the ones that may be are named here (root.go says why).
func TestOwnerCommandsAreTheOwnerGroupOfTopLevelCommands(t *testing.T) {
	root := NewRoot(io.Discard, io.Discard)

	inGroup, hidden := map[string]bool{}, map[string]bool{}

	for _, c := range root.Commands() {
		if c.GroupID == groupOwner {
			inGroup[c.Name()] = true
			hidden[c.Name()] = c.Hidden
		}
	}

	for _, n := range ownerCommands {
		c, _, err := root.Find([]string{n})
		require.NoError(t, err, n)
		require.NotEqual(t, root, c, "%s is no command", n)
		assert.Equal(t, n, c.Name(), "%s is a top-level command", n)
		assert.True(t, inGroup[n], "%s is on the owner's page but registered outside groupOwner", n)
		assert.False(t, hidden[n], "%s is on the owner's page and hidden", n)
	}

	// The owner's group commands he reads now and then: in his group of help all, not on his short page. A hidden one
	// (set_aside.go) is on no page.
	offThePage := []string{"flow", "learn"}

	for n := range inGroup {
		if !slices.Contains(ownerCommands, n) && !hidden[n] {
			assert.Contains(t, offThePage, n, "%s is in groupOwner but not on the owner's page (ownerCommands): add it there, or to offThePage here if it should stay off", n)
		}
	}

	for _, n := range offThePage {
		assert.True(t, inGroup[n], "%s is named off the owner's page and is not in groupOwner", n)
	}
}
