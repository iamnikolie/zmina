package crewing

import (
	"io"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The one-holder rule wins over what a place list allows a copy on each node: a commit's ask to start a roaming role (seat
// place add --up) on a node that does not hold it starts nothing and says where it is (cmd's TestOneHolderWinsOverAPlaceList
// has doctor's notes of it).
func TestAStartAskedOfARoamingRoleNotHeldHereStartsNothing(t *testing.T) {
	file := testCrew(t, "  analyst: {place: [alpha, beta], roam: true}\n"+spreadDecl)
	asNode(t, "alpha")

	cr, err := crew.LoadFile(file)
	require.NoError(t, err)
	require.NoError(t, crew.WriteHolder(cr.Layout(), "analyst", crew.Holder{Node: "beta", Epoch: 1, Hop: "hop-1"}))

	a := &area{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
	line := a.startAsked(crew.UpRequest{Commit: "0123456789abcdef", Role: "analyst", Node: "alpha"})
	assert.Equal(t, "crew file: commit 01234567 asks to start analyst here, and the file does not place it here (it is on beta "+
		"(it roams over alpha, beta))", line)
	assert.Empty(t, inboxOf(t, file, "analyst"), "no first line is queued for a role this node does not hold")
}
