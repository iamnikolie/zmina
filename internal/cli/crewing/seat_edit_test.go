package crewing

import (
	"io"
	"os"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A seat edit that read the file before a push replaced it fails and says to run it again: the push is not written over.
func TestSeatEditThatLostARaceToAPushFailsInsteadOfWinning(t *testing.T) {
	file := testCrew(t, "  dev: {}\n"+spreadDecl)
	asNode(t, "alpha")

	a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file})

	before, err := os.ReadFile(file)
	require.NoError(t, err)

	err = a.editSeat("dev", "", func(s *shift.Shift, e *crew.Edit) (string, error) {
		// What a push on this node does between the read of the file and the write of the edit (the target side of a push).
		pushed := append(append([]byte(nil), before...), []byte("x-pushed: 1\n")...)
		_, perr := crew.Put(file, pushed, crew.PutOptions{Node: "alpha", Base: crew.SumOf(before), By: "mesh owner", How: "crew push"})
		require.NoError(t, perr)

		return "set about", e.Set("dev", map[string]string{"about": "stale"})
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the crew file changed meanwhile, run it again")

	got, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Contains(t, string(got), "x-pushed: 1", "the push stays")
	assert.NotContains(t, string(got), "stale")
}
