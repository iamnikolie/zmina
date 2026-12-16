package crewing

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// A merge is made on the pair's node, of two roles, neither the dispatcher, with no session of the pair up.
func TestSeatMergeRefusals(t *testing.T) {
	file := testCrew(t, "  analyst: {place: alpha}\n  analyst-beta: {place: beta}\n"+spreadDecl)
	asNode(t, "alpha")

	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"analyst-beta", "--into", "analyst"}, "merge it on that node"},
		{[]string{"analyst-beta"}, "--into <role>"},
		{[]string{"analyst", "--into", "analyst"}, "is the role itself"},
		{[]string{"nope", "--into", "analyst"}, `no role "nope"`},
		{[]string{"analyst", "--into", "dispatcher"}, "is the dispatcher"},
		{[]string{"analyst#2", "--into", "analyst-beta"}, "not copies"},
	} {
		_, _, err := zm(t, file, append([]string{"seat", "merge"}, c.args...)...)
		require.ErrorContains(t, err, c.want, c.args)
	}

	assert.Contains(t, readString(t, file), "analyst-beta: {place: beta}", "the file is as it was")
}

// Without nodes: a merge is of the file and the state alone: no place is written.
func TestSeatMergeOnACrewWithoutNodes(t *testing.T) {
	file := testCrew(t, "  analyst: {}\n  analyst-two: {was: [analyst-old]}\n")

	_, _, err := zm(t, file, "seat", "merge", "analyst-two", "--into", "analyst")
	require.NoError(t, err)

	c := mustCrew(t, file)
	assert.Equal(t, []string{"analyst-two", "analyst-old"}, c.Roles["analyst"].Was)
	assert.Empty(t, c.Roles["analyst"].Place)
}

// place add puts a copy of a role on one more node; place rm drops one, on the node of that copy, while it holds nothing.
func TestSeatPlaceAddAndRm(t *testing.T) {
	file := spreadCrew(t, "alpha")

	_, _, err := zm(t, file, "seat", "place", "add", "dev", "alpha")
	require.NoError(t, err)

	c := mustCrew(t, file)
	assert.Equal(t, []string{"beta", "alpha"}, c.PlacesOf(c.Roles["dev"]))

	_, _, err = zm(t, file, "seat", "place", "add", "dev", "beta")
	require.ErrorContains(t, err, "dev is placed on beta already")

	_, _, err = zm(t, file, "seat", "place", "add", "dev", "gamma")
	require.ErrorContains(t, err, "gamma is not one of nodes:")

	_, _, err = zm(t, file, "seat", "place", "add", "dispatcher", "beta")
	require.ErrorContains(t, err, "is the dispatcher")

	// Another node's copy keeps its tasks there: it is dropped there, or unasked with --force.
	_, _, err = zm(t, file, "seat", "place", "rm", "dev", "beta")
	require.ErrorContains(t, err, "run this on beta")

	// This node's copy: refused while it holds a task.
	plain := &task.Store{Dir: filepath.Join(filepath.Dir(file), "tasks")}
	made, err := plain.Add(task.Task{Role: "dev", Asked: "build it", State: task.Open}, time.Now())
	require.NoError(t, err)

	_, _, err = zm(t, file, "seat", "place", "rm", "dev", "alpha")
	require.ErrorContains(t, err, "holds "+made.ID+" here")

	made.State = task.Done
	require.NoError(t, plain.Put(made))

	out, _, err := zm(t, file, "seat", "place", "rm", "dev", "alpha")
	require.NoError(t, err)
	assert.Contains(t, out, "dev no longer placed on alpha")
	assert.Contains(t, readString(t, file), "place: beta\n", "one node is written as one name again")

	_, _, err = zm(t, file, "seat", "place", "rm", "dev", "beta", "--force")
	require.ErrorContains(t, err, "a role keeps one node at least")

	_, _, err = zm(t, file, "seat", "place", "rm", "ops", "beta")
	require.ErrorContains(t, err, "ops is not placed on beta (it is on alpha)")
}

func TestSeatPlaceNeedsNodes(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "seat", "place", "add", "dev", "beta")
	require.ErrorContains(t, err, "declares no nodes:")
}
