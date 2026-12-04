package crew

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const placedTwice = `home: alpha
nodes: {alpha: {}, beta: {}, gamma: {}}
roles:
  dispatcher:
  dev:
    place: [alpha, gamma]   # two copies
`

// A move of one copy of a role placed on several nodes replaces that node in the list, in its place; made twice it is the same
// file; a copy that is not there, or a node that has one, is refused.
func TestPlaceAfterMovesOneCopyOfAList(t *testing.T) {
	a, err := PlaceAfter([]byte(placedTwice), "dev", "alpha", "beta")
	require.NoError(t, err)
	assert.Contains(t, string(a), "place: [beta, gamma] # two copies")

	again, err := PlaceAfter(a, "dev", "alpha", "beta")
	require.NoError(t, err)
	assert.Equal(t, string(a), string(again))

	_, err = PlaceAfter([]byte(placedTwice), "dev", "omega", "beta")
	require.ErrorContains(t, err, "place lists no omega")

	_, err = PlaceAfter([]byte(placedTwice), "dev", "alpha", "gamma")
	require.ErrorContains(t, err, "place lists gamma already")
}
