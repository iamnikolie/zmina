package meshing_test

import (
	"io"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/move"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A lead that drops its worker's task from another node (task-close over the mesh): the worker's seat there, which has the task,
// is told once as for a drop made there; its result is refused; the lead's reopen hands the task to it again.
func TestALeadsDropFromAnotherNodeTellsTheSeat(t *testing.T) {
	body := linesCrew("%s", linesNodes, acrossLeadRoles)
	w := newLinesWorld(t, body, body)

	id := w.filedOnBeta("research-lead", "researcher", "pull", "the", "numbers")

	// On beta the worker is up and has accepted the task.
	w.as("beta", func(file string) {
		withRole(t, file, "researcher", func(rs *shift.RoleState) { rs.Up = true })

		c, err := crew.Load(file)
		require.NoError(t, err)

		store := cli.TaskStore(c)
		tk, err := store.Get(id)
		require.NoError(t, err)

		now := time.Now().UTC()
		tk.Delivery = &task.Delivery{ID: "pkt-a", Role: "researcher", Gen: 1, Line: "[zmina " + id + "] Read handoff packet \"x\"",
			QueuedAt: now, SentAt: now, AcceptedAt: now}
		require.NoError(t, store.Put(tk))
	})

	_, err := w.on("alpha", "research-lead", "task", "drop", "beta/"+id, "--note", "not needed")
	require.NoError(t, err)
	assert.Equal(t, task.Dropped, w.taskOn("beta", id).State)

	told := id + " is dropped by research-lead@alpha: not needed. Stop work on it"
	assert.Equal(t, 1, countIn(w.inbox("beta", "researcher"), told), w.inbox("beta", "researcher"))

	_, err = w.on("beta", "researcher", "task", "result", id, "--file", resultFile(t))
	require.ErrorContains(t, err, "no result is saved for it")

	// Sent back by the lead: open again there, and handed to the worker again.
	_, err = w.on("alpha", "research-lead", "task", "set", "beta/"+id, "open", "--note", "needed after all")
	require.NoError(t, err)
	assert.Equal(t, task.Open, w.taskOn("beta", id).State)
	assert.Equal(t, 1, countIn(w.inbox("beta", "researcher"), "["+"zmina "+id+"] Read handoff packet"))
	assert.Equal(t, 1, countIn(w.inbox("beta", "researcher"), told), "told once")
}

// The tasks a cut-short take of a move made are dropped as task drop drops one: the packet that still waits for the seat is
// taken out.
func TestACutShortTakeWithdrawsThePacketsOfItsTasks(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "up", "dev")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "new", "dev", "Fix the form")
	require.NoError(t, err)
	require.Equal(t, 1, countIn(inboxOf(t, file, "dev"), "[zmina T-1] Read handoff packet"))

	store := cli.TaskStore(mustCrew(t, file))
	tk, err := store.Get("T-1")
	require.NoError(t, err)

	tk.Origin, tk.Note = "node1/T-7", "carried here (move m-1)"
	require.NoError(t, store.Put(tk))

	a := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		return a.CleanupTake(s, move.Taking{ID: "m-1", Role: "dev", From: "node1", Origins: []string{"node1/T-7"}})
	}))

	assert.Equal(t, task.Dropped, readTask(t, file, "T-1").State)
	assert.Zero(t, countIn(inboxOf(t, file, "dev"), "Read handoff packet"), "the packet is taken out")
	assert.Len(t, eventsNamed(t, file, "withdrawn"), 1)
}
