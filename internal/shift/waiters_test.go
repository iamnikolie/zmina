package shift

import (
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A task waiting on another task is open again once that one is closed: its seat gets a line naming both, the dispatcher
// hears of it, once. A task waiting on a role, a person, the pace or a task still open is left as it is.
func TestClosingATaskOpensTheTasksWaitingOnIt(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.tk.list = []task.Task{
		{ID: "T-1", Role: "designer", State: task.Done, Closed: &task.Closure{By: "designer", At: *f.now, State: task.Done}},
		{ID: "T-2", Role: "designer", State: task.Waiting, On: "T-1"},
		{ID: "T-3", Role: "designer", State: task.Waiting, On: "harvester"},
		{ID: "T-4", Role: "designer", State: task.Waiting, On: "T-5"},
		{ID: "T-5", Role: "harvester", State: task.Open},
		{ID: "T-6", Role: "designer", State: task.Waiting, On: task.PacedOn},
		{ID: "T-7", Role: "harvester", State: task.Dropped, Closed: &task.Closure{By: "alex", At: *f.now, State: task.Dropped}},
		{ID: "T-8", Role: "harvester", State: task.Waiting, On: "T-7"},
	}

	f.s.ReleaseWaiters()

	states := map[string]string{}
	for _, tk := range f.tk.list {
		states[tk.ID] = tk.Status()
	}

	assert.Equal(t, map[string]string{"T-1": "done", "T-2": "open", "T-3": "waiting on harvester", "T-4": "waiting on T-5",
		"T-5": "open", "T-6": "waiting on " + task.PacedOn, "T-7": "dropped", "T-8": "open"}, states)

	inbox := f.s.State.Role("designer").Inbox
	require.Len(t, inbox, 1)
	assert.Contains(t, inbox[0], "[zmina] T-1 is done, so T-2 waits on nothing now and is open again: go on with it")
	require.Len(t, f.s.State.Role("harvester").Inbox, 1)
	assert.Contains(t, f.s.State.Role("harvester").Inbox[0], "T-7 is dropped, so T-8 waits on nothing now")

	assert.Contains(t, f.s.State.Signals, "zmina: T-2 is open again: T-1 it waited on is done; designer is told to go on with it")
	assert.Contains(t, f.s.State.Signals, "zmina: T-8 is open again: T-7 it waited on is dropped; harvester is told to go on with it")

	f.s.ReleaseWaiters()
	f.s.Tick()
	assert.Len(t, f.s.State.Role("designer").Inbox, 1, "told once")
	n := 0
	for _, sig := range f.s.State.Signals {
		if strings.HasPrefix(sig, "zmina: T-") {
			n++
		}
	}
	assert.Equal(t, 2, n, "no second release")
}

// The ticker releases the waiters on its own: a task closed by any path (a command, a merge, by hand) frees what waits on it
// at the next beat.
func TestTickReleasesWaiters(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.tk.list = []task.Task{
		{ID: "T-1", Role: "harvester", State: task.Done, Closed: &task.Closure{By: "hand", At: f.now.Add(-time.Minute), State: task.Done}},
		{ID: "T-2", Role: "designer", State: task.Waiting, On: "T-1"},
	}

	f.s.Tick()

	assert.Equal(t, task.Open, f.tk.list[1].State)
	assert.Empty(t, f.tk.list[1].On)
}
