package cmd

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// instancesYAML is dev with three instances, and ops, an ordinary role; every one is down, so nothing starts.
const instancesYAML = "  dev:\n    instances: 3\n  ops: {}\n"

func TestTaskNewForARoleWithInstancesTakesAFreeInstancePerTask(t *testing.T) {
	file := testCrew(t, instancesYAML)

	for _, want := range []string{
		"T-1 · dev (dev is down: a free instance of dev)",
		"T-2 · dev#2 (no instance of dev is free: a new one, dev#2 (2 of 3))",
		"T-3 · dev#3 (no instance of dev is free: a new one, dev#3 (3 of 3))",
	} {
		out, _, err := zm(t, file, "task", "new", "dev", "a piece of work")
		require.NoError(t, err)
		assert.Equal(t, want+"\n", out)
	}

	assert.Empty(t, dispatcherLines(t, file), "a free instance or a new one is no news")

	// All three busy: it queues at the least loaded, and the dispatcher hears it.
	out, _, err := zm(t, file, "task", "new", "dev", "one more")
	require.NoError(t, err)
	assert.Equal(t, "T-4 · dev (all 3 instances of dev are taken: it queues at the least loaded, dev (busy: holds T-1 while down))\n", out)
	assert.Contains(t, strings.Join(dispatcherLines(t, file), "\n"), "T-4 queues at dev: every instance of dev is busy (instances: 3)")

	// A second task for an instance named that holds one is refused: it would not start fresh.
	_, _, err = zm(t, file, "task", "new", "dev#2", "and this")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "dev#2 is busy: holds T-2 while down; a role with instances takes one task per instance: name dev")

	tasks, err := taskStoreOf(t, file).All()
	require.NoError(t, err)
	assert.Len(t, tasks, 4, "the refused task was not made")
}

func TestTaskNewForARoleWithoutInstancesIsAsItWas(t *testing.T) {
	file := testCrew(t, instancesYAML)

	for _, want := range []string{"T-1 · ops", "T-2 · ops", "T-3 · ops#2"} {
		role := strings.Fields(want)[2]

		out, _, err := zm(t, file, "task", "new", role, "a piece of work")
		require.NoError(t, err)
		assert.Equal(t, want+"\n", out, "the named seat takes it, busy or not; a copy named is a copy")
	}

	assert.Empty(t, dispatcherLines(t, file))
}

func TestTheRoutesGiveARoleWithInstancesAFreeInstance(t *testing.T) {
	file := testCrew(t, instancesYAML+"routes:\n  - pool: {seats: [dev]}\n")

	out, _, err := zm(t, file, "task", "new", "--route", "--kind", "code", "the first piece")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "T-1 · dev (rule 6: "), out)

	out, _, err = zm(t, file, "task", "new", "--route", "--kind", "code", "the second piece")
	require.NoError(t, err)
	assert.Contains(t, out, "T-2 · dev#2 (rule 6: ")
	assert.Contains(t, out, "no instance of dev is free: a new one, dev#2 (2 of 3)")

	// The hand naming the role takes the instance the routes pick: no disagreement to log.
	out, _, err = zm(t, file, "task", "new", "dev", "the third piece")
	require.NoError(t, err)
	assert.Equal(t, "T-3 · dev#3 (rule 6, as the routes say)\n", out)

	evs := routeEvents(t, file)
	require.Len(t, evs, 3)
	assert.Equal(t, "dev#3", evs[2].RouteSaid)
	assert.Equal(t, "dev#3", evs[2].Picked)
}

func TestAReopenedTaskOfABusyInstanceGoesToAFreeOne(t *testing.T) {
	file := testCrew(t, instancesYAML)

	_, _, err := zm(t, file, "task", "new", "dev", "the first piece")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "done", "T-1")
	require.NoError(t, err)

	// dev is free again and takes the next one.
	out, _, err := zm(t, file, "task", "new", "dev", "the second piece")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "T-2 · dev "), out)

	out, _, err = zm(t, file, "task", "set", "T-1", "open")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "T-1 · dev#2 · open\n"), out)
	assert.Equal(t, "dev#2", readTaskFile(t, file, "T-1")["role"])

	// One that is free keeps its task when it is reopened.
	_, _, err = zm(t, file, "task", "done", "T-2")
	require.NoError(t, err)

	out, _, err = zm(t, file, "task", "set", "T-2", "open")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, "T-2 · dev · open\n"), out)
}
