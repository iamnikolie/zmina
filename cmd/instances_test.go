package cmd

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli/clitest"
	"github.com/iamnikolie/zmina/internal/cli/tasking"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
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

// idleTmux is the fake tmux of an idle seat whose screen shows nothing.
type idleTmux struct{ nowTmux }

func (idleTmux) Capture(string, int) (string, error) { return "", nil }

// A task reopened for the one instance of its role, idle in another conversation, waits for it to go down: it is never handed
// into that conversation, by a reject in review or by hand.
func TestAReopenedTaskWaitsForTheInstanceIdleInAnotherConversation(t *testing.T) {
	for _, how := range []string{"review", "hand"} {
		file := testCrew(t, "  dev:\n    instances: 1\n")
		n := &nowRoles{Status: "idle"}
		n.Up(t, file, time.Now())

		var out, errb bytes.Buffer

		a := n.App(&out, &errb)
		a.CrewFile = file
		seams := a.ShiftSeams
		a.ShiftSeams = func(s *shift.Shift) { seams(s); s.Tmux = idleTmux{} }

		require.NoError(t, a.WithState(func(s *shift.Shift) error {
			r, err := s.Role("dev")
			require.NoError(t, err)

			old := task.Task{ID: "T-1", Role: "dev", State: task.Done, Created: s.Now().Add(-3 * time.Hour), Updated: s.Now().Add(-2 * time.Hour),
				Worktree: r.Dir}
			old.Conversations = []task.Conversation{{Role: "dev", Runtime: "claude", Home: s.Crew.Namespace, Crew: s.Crew.Name,
				CrewPath: s.Crew.Path, Node: s.Node, Cwd: r.Dir, Session: "task-one-conversation", LastObservedWork: old.Updated}}
			require.NoError(t, s.Tasks.Put(old))

			opts, _, err := s.TaskStart("dev", old, false, true)
			require.NoError(t, err)
			require.Equal(t, "task-one-conversation", opts.Resume, "the task has a conversation of its own to resume")
			require.Empty(t, s.Spent())

			return nil
		}))

		before := stateOf(t, file).Role("dev").Started

		if how == "review" {
			require.NoError(t, a.WithState(func(s *shift.Shift) error {
				root, err := s.Tasks.Get("T-1")
				require.NoError(t, err)

				_, err = tasking.ReviewRejected(a, s, root, task.Task{ID: "T-2", Role: "dispatcher", State: task.Done, Review: &task.Review{Of: "T-1", Round: 1}}, 2)

				return err
			}))
		} else {
			root := clitest.TreeOver(a)
			root.SetArgs([]string{"--crew", file, "task", "set", "T-1", "open"})
			require.NoError(t, root.Execute())
		}

		after := stateOf(t, file).Role("dev")
		got := readTask(t, file, "T-1")
		assert.Equal(t, "dev", got.Role, how)
		assert.Nil(t, got.Delivery, how+": never handed to the conversation dev runs")
		assert.True(t, after.Started.Equal(before), how)

		require.NoError(t, a.WithState(func(s *shift.Shift) error {
			assert.Equal(t, map[string]string{"dev": "T-1"}, s.Spent(), how+": dev goes down at its prompt to resume T-1 in its own")

			return nil
		}))

		assert.Contains(t, strings.Join(dispatcherLines(t, file), "\n"), "T-1 waits at dev, idle in another conversation", how)
	}
}
