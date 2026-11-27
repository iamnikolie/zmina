package shift

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// A task the role holds that waits gets no packet on a fresh start: the restart line names it, and the rotation confirms on the
// open task alone.
func TestCrashReopenHandsNoPacketForAWaitingTask(t *testing.T) {
	f := crashed(t, "")
	f.tk.list = append(f.tk.list, task.Task{ID: "T-2", Role: "designer", State: task.Waiting, Title: "ask the owner",
		Updated: f.now.UTC()})

	f.s.Tick()

	r := lastRotation(t, f, "designer")
	require.Equal(t, KindCrash, r.Kind)
	require.Len(t, r.Lines, 2, "the line and T-1's packet: %v", r.Lines)
	assert.Contains(t, r.Lines[0], "Waiting, no packet: T-2")
	assert.True(t, strings.HasPrefix(r.Lines[1], "[zmina T-1] Read handoff packet "), r.Lines[1])

	for _, l := range f.s.State.Role("designer").Inbox {
		assert.NotContains(t, l, "[zmina T-2]", "no packet of the waiting task is queued")
	}

	f.newSession("designer", "sid-new")
	typed := f.typedAfter("designer", "sid-new", 2)
	require.Len(t, typed, 2, "%v", typed)

	f.rg.endedAt["sid-new"] = f.now.Add(-time.Minute)
	f.s.By = "designer"
	require.NoError(t, f.s.AcceptTask("T-1", deliveryOf(t, f).ID))
	f.s.By = "hand"

	f.s.Tick()
	r = lastRotation(t, f, "designer")
	require.False(t, r.Open(), "%+v", r)
	assert.Equal(t, OutcomeRebuilt, r.Closed.Outcome, "T-2 is not waited for")
}

// A packet queued for a task before it began to wait is taken out when the role is started fresh: the new session hears the task
// waits and gets no packet for it. Another line of the role's queue stays, and so does the task.
func TestCrashReopenRetiresAWaitingTasksQueuedPacket(t *testing.T) {
	f := crashed(t, "")
	pending := task.Task{ID: "T-2", Role: "designer", State: task.Open, Title: "later work", Created: f.now.UTC(), Updated: f.now.UTC()}
	f.tk.list = append(f.tk.list, pending)

	_, err := f.s.HandTask("designer", pending)
	require.NoError(t, err)

	queued, err := f.s.Tasks.Get("T-2")
	require.NoError(t, err)
	require.NotNil(t, queued.Delivery)

	old := queued.Delivery.Line
	require.Contains(t, f.s.State.Role("designer").Inbox, old)
	f.s.State.Role("designer").Inbox = append(f.s.State.Role("designer").Inbox, "[zmina] a line of its own")

	queued.State = task.Waiting
	require.NoError(t, f.s.Tasks.Put(queued))

	f.s.Tick()

	r := lastRotation(t, f, "designer")
	require.Contains(t, r.Lines[0], "Waiting, no packet: T-2")

	inbox := f.s.State.Role("designer").Inbox
	assert.NotContains(t, inbox, old, "the packet queued before it waited is taken out")
	assert.Contains(t, inbox, "[zmina] a line of its own")

	kept, err := f.s.Tasks.Get("T-2")
	require.NoError(t, err)
	assert.Equal(t, task.Waiting, kept.State)
	assert.Equal(t, old, kept.Delivery.Line, "the task's delivery is left as it is")
}
