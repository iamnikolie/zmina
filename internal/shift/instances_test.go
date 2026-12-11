package shift

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/task"
)

// instancesCrew is a dispatcher, dev with three instances and ops, an ordinary role.
const instancesCrew = "namespace: /ns\nclaude: claude\nroles:\n  dispatcher:\n    boot: read d and boot\n  dev:\n    instances: 3\n  ops:\n"

// handed is a task of id handed to role's session at the time at.
func handed(id, role string, at time.Time) task.Task {
	t := openTask(id, role)
	t.Delivery = &task.Delivery{Role: role, QueuedAt: at}

	return t
}

// closeTask closes the task of id as done now.
func (f fix) closeTask(id string) {
	for i := range f.tk.list {
		if f.tk.list[i].ID == id {
			f.tk.list[i].State, f.tk.list[i].Updated = task.Done, *f.now
			f.tk.list[i].Closed = &task.Closure{By: f.tk.list[i].Role, At: *f.now, State: task.Done}
		}
	}
}

func TestAnInstanceGoesDownAsSoonAsItClosedItsTask(t *testing.T) {
	f := fixtureWith(t, instancesCrew)
	f.s.Tick()

	for _, name := range []string{"dev#2", "ops", "dev#3"} {
		require.NoError(t, f.s.Up(name))
	}

	f.holds("dev#2", handed("T-1", "dev#2", *f.now))
	f.holds("ops", openTask("T-2", "ops"))
	*f.now = f.now.Add(5 * time.Minute)

	for _, name := range []string{"dev#2", "ops", "dev#3"} {
		f.status(name, "idle", *f.now)
	}

	f.s.Tick()
	assert.True(t, f.tm.Has("dev#2"), "it holds its task")
	assert.Empty(t, f.s.Spent())

	f.closeTask("T-1")
	f.closeTask("T-2")
	*f.now = f.now.Add(time.Minute)
	assert.Equal(t, map[string]string{"dev#2": "T-1"}, f.s.Spent(), "a role without the key is never spent")

	did := f.s.Tick()
	assert.Contains(t, did, "dev#2: down after T-1: its next task goes to a fresh instance (instances: 3)")
	assert.False(t, f.tm.Has("dev#2"), "no idle wait, no restart_done")
	assert.Equal(t, []string{"/exit"}, f.tm.typed["dev#2"])
	assert.Equal(t, []string{"dev#2"}, f.s.Released)
	assert.False(t, f.s.State.Role("dev#2").Held, "zmina's own down: a task given to it later starts it")
	assert.True(t, f.ev.has("dev#2", "instance-down"))

	assert.True(t, f.tm.Has("ops"), "a role without the key stays up after its task, as before")
	assert.True(t, f.tm.Has("dev#3"), "an instance that closed no task stays up")

	require.NoError(t, f.s.FinishDown("dev#2"))
	assert.NotContains(t, f.s.Names(), "dev#2", "gone once down")
}

func TestAnInstanceWaitsForItsInputLineBeforeItGoesDown(t *testing.T) {
	f := fixtureWith(t, instancesCrew)
	f.s.Tick()
	require.NoError(t, f.s.Up("dev#2"))
	f.holds("dev#2", handed("T-1", "dev#2", *f.now))
	*f.now = f.now.Add(5 * time.Minute)
	f.status("dev#2", "idle", *f.now)
	f.closeTask("T-1")

	f.tm.drafts["dev#2"] = "one more thing"
	f.s.Tick()
	assert.True(t, f.tm.Has("dev#2"), "a draft in its input line")

	delete(f.tm.drafts, "dev#2")
	f.tm.attached["dev#2"] = true
	f.s.Tick()
	assert.True(t, f.tm.Has("dev#2"), "a terminal attached")

	f.tm.attached["dev#2"] = false
	f.s.Tick()
	assert.False(t, f.tm.Has("dev#2"))
}

func TestADeadInstanceHoldingItsTaskIsStartedAgain(t *testing.T) {
	f := reconciling(t, "reconcile: {restart: true}\n", instancesCrew)
	require.NoError(t, f.s.Up("dev#2"))
	require.NoError(t, f.s.Up("ops#2"))
	f.status("dev#2", "idle", *f.now)
	f.status("ops#2", "idle", *f.now)
	f.holds("dev#2", handed("T-1", "dev#2", *f.now))
	f.holds("ops#2", openTask("T-2", "ops#2"))

	f.beat(11 * time.Minute)
	f.tm.die("dev#2")
	f.tm.die("ops#2")
	did := f.beat(time.Minute)

	assert.Contains(t, did, "started dev#2")
	assert.True(t, f.tm.Has("dev#2"))
	assert.Contains(t, f.s.State.Notes, "dev#2: started again (holds T-1)")
	assert.Contains(t, f.s.Names(), "dev#2")

	assert.False(t, f.tm.Has("ops#2"), "a copy of a role without the key is gone once down, as before")
	assert.NotContains(t, f.s.Names(), "ops#2")
}

func TestADownInstanceIsKeptOnlyWhileItHoldsATask(t *testing.T) {
	f := fixtureWith(t, instancesCrew)
	f.s.Tick()
	require.NoError(t, f.s.Up("dev#2"))
	f.status("dev#2", "idle", *f.now)
	f.holds("dev#2", handed("T-1", "dev#2", *f.now))

	f.beat(time.Minute)
	f.tm.die("dev#2")
	f.beat(time.Minute)
	assert.Contains(t, f.s.Names(), "dev#2", "down, holding T-1: kept")
	assert.False(t, f.tm.Has("dev#2"), "without reconcile: restart nothing starts it")

	f.closeTask("T-1")
	f.beat(time.Minute)
	assert.NotContains(t, f.s.Names(), "dev#2", "forgotten once its task is closed")
}

func TestAnInstanceStartsFreshOnTheTaskQueuedAtIt(t *testing.T) {
	for _, assign := range []bool{true, false} {
		key := "reconcile: {assign: false}\n"
		if assign {
			key = "reconcile: {assign: true}\n"
		}

		f := reconciling(t, key, instancesCrew)
		require.NoError(t, f.s.Up("dev#2"))

		handed := openTask("T-1", "dev#2")
		handed.Delivery = &task.Delivery{Role: "dev#2", QueuedAt: *f.now}
		queued := openTask("T-2", "dev#2")
		queued.Created = f.now.Add(time.Minute)
		f.holds("dev#2", handed, queued)

		*f.now = f.now.Add(5 * time.Minute)
		f.status("dev#2", "idle", *f.now)
		assert.Empty(t, f.s.Spent(), "busy on the task handed to this session")

		f.closeTask("T-1")
		*f.now = f.now.Add(time.Minute)
		assert.Equal(t, map[string]string{"dev#2": "T-1"}, f.s.Spent(), "T-2 waits for it, never handed to this conversation")

		assert.Contains(t, f.s.Tick(), "dev#2: down after T-1: its next task goes to a fresh instance (instances: 3)")
		require.NoError(t, f.s.FinishDown("dev#2"))

		line := f.s.startNext("dev#2")

		if !assign {
			assert.Empty(t, line, "without reconcile: assign it stays down holding T-2: the dispatcher hears of it (unstarted)")
			assert.False(t, f.tm.Has("dev#2"))

			f.s.Tick()
			assert.Contains(t, f.s.Names(), "dev#2", "kept: it holds T-2")

			continue
		}

		assert.Equal(t, "dev#2: started on T-2, queued at it (fresh (no compatible task conversation))", line)
		assert.True(t, f.tm.Has("dev#2"))
		assert.True(t, f.ev.has("dev#2", "instance-next"))

		got, err := f.tk.Get("T-2")
		require.NoError(t, err)
		require.NotNil(t, got.Delivery, "handed to the fresh session")
		assert.Equal(t, "dev#2", got.Delivery.Role)
	}
}

// busyWithOverflow is dev#2 up on T-1, handed and taken, with T-2 queued at it.
func busyWithOverflow(t *testing.T) fix {
	t.Helper()

	f := fixtureWith(t, instancesCrew)
	f.s.Tick()
	require.NoError(t, f.s.Up("dev#2"))

	first := openTask("T-1", "dev#2")
	first.Delivery = &task.Delivery{Role: "dev#2", QueuedAt: *f.now, AcceptedAt: *f.now}
	f.holds("dev#2", first, openTask("T-2", "dev#2"))

	return f
}

func TestARestartOfAnInstanceHandsOnlyTheTaskItWorks(t *testing.T) {
	f := busyWithOverflow(t)
	*f.now = f.now.Add(5 * time.Minute)
	f.status("dev#2", "idle", *f.now)
	f.s.Tick()

	_, claim, err := f.s.BeginRotationDown("dev#2", KindManual, DownOptions{Force: true})
	require.NoError(t, err)
	id, err := f.s.FinishRotationDown("dev#2", claim)
	require.NoError(t, err)
	require.NoError(t, f.s.StartRotation("dev#2", id, UpOptions{Fresh: true}, KindManual))

	first, err := f.tk.Get("T-1")
	require.NoError(t, err)
	assert.True(t, first.Delivery.AcceptedAt.IsZero(), "T-1 handed again, to the fresh session")

	got, err := f.tk.Get("T-2")
	require.NoError(t, err)
	assert.Nil(t, got.Delivery, "T-2 waits for a session of its own")
}

func TestAContextRestartOfAnInstanceKeepsItsQueueQueued(t *testing.T) {
	f := busyWithOverflow(t)
	*f.now = f.now.Add(15 * time.Minute)
	f.rg.activity = map[string]registry.Activity{}
	f.idle("dev#2", 300_000, 10*time.Minute)
	f.note(t, "T-1", f.now.Add(-10*time.Minute))
	f.note(t, "T-2", f.now.Add(-9*time.Minute))

	did := f.s.Tick()
	require.Len(t, f.s.Restarts, 1, "%v", did)
	f.finish(t)

	got, err := f.tk.Get("T-2")
	require.NoError(t, err)
	assert.Nil(t, got.Delivery, "T-2 waits for a session of its own")
}

func TestAnInstanceIdleInAnotherConversationGoesDownForATaskReopenedForIt(t *testing.T) {
	f := reconciling(t, "reconcile: {assign: true}\n", instancesCrew)
	require.NoError(t, f.s.Up("dev#2"))
	f.s.State.Role("dev#2").LastSession = "another"

	// Handed to an earlier session of it, and taken there; reopened now.
	reopened := openTask("T-1", "dev#2")
	reopened.Delivery = &task.Delivery{Role: "dev#2", Session: "the-task-one", QueuedAt: f.now.Add(-time.Hour), AcceptedAt: f.now.Add(-time.Hour)}
	reopened.Conversations = []task.Conversation{{Role: "dev#2", Session: "the-task-one"}}
	f.holds("dev#2", reopened)

	*f.now = f.now.Add(5 * time.Minute)
	f.status("dev#2", "idle", *f.now)
	assert.Equal(t, map[string]string{"dev#2": "T-1"}, f.s.Spent())

	assert.Contains(t, f.s.Tick(), "dev#2: down to start T-1, queued at it, in a session of its own (instances: 3)")
	require.NoError(t, f.s.FinishDown("dev#2"))
	assert.Contains(t, f.s.startNext("dev#2"), "dev#2: started on T-1, queued at it")

	// Resumed on the task's own conversation, it is the task's session: not spent.
	f.s.State.Role("dev#2").LastSession = "the-task-one"
	assert.Empty(t, f.s.Spent())
}

// An instance was handed T-4 in its conversation, closed it, and holds T-7, queued at it, told to go on with it. T-1, made
// before T-7, is reopened for the same instance with its delivery from before T-4's: T-1 waits for a session of its own and
// is not this session's work. The go-on line is still followed on T-7, and the dispatcher hears the instance sat on it (the
// shift simulator's loss L-155: the older delivery took T-7's place, and the go-on line was dropped as if its task were no
// longer open there).
func TestADeliveryBeforeAClosedHandOutDoesNotTakeTheSessionsTask(t *testing.T) {
	f := fixtureWith(t, instancesCrew)
	f.s.Tick()

	require.NoError(t, f.s.Up("dev#2"))
	f.tm.attached["dev#2"] = true

	earlier := f.now.Add(-2 * time.Hour)
	reopened := openTask("T-1", "dev#2")
	reopened.Created = earlier
	reopened.Delivery = &task.Delivery{Role: "dev#2", Session: "sid-dev-old", Gen: 1, QueuedAt: earlier, SentAt: earlier,
		AcceptedAt: earlier}
	done := handed("T-4", "dev#2", *f.now)
	done.Delivery.Session, done.Delivery.SentAt = "sid-dev#2", *f.now
	queued := openTask("T-7", "dev#2")
	queued.Created = *f.now
	f.holds("dev#2", done, queued)

	*f.now = f.now.Add(5 * time.Minute)
	f.closeTask("T-4")
	f.status("dev#2", "idle", *f.now)
	f.s.Tick()

	rs := f.s.State.Role("dev#2")
	assert.Equal(t, []task.Task{queued}, f.s.heldTasks("dev#2"))

	rs.GoOn = &GoOn{At: *f.now, Session: "sid-dev#2", Tasks: []string{"T-7"}, Why: "your conversation was compacted"}
	f.holds("dev#2", reopened)
	assert.Equal(t, []task.Task{queued}, f.s.heldTasks("dev#2"), "T-1 was handed before T-4")

	*f.now = f.now.Add(time.Minute)
	f.status("dev#2", "idle", *f.now)
	f.rg.endedAt["sid-dev#2"] = *f.now
	f.s.Tick()
	require.NotNil(t, rs.GoOn, "still followed on T-7")

	*f.now = f.now.Add(goOnStall)
	did := f.s.Tick()
	assert.Contains(t, strings.Join(did, "\n"), "dev#2: holds T-7 open and sat idle")
	assert.Equal(t, 1, f.ev.count("dev#2", "stalled"))

	// Handed after T-4, T-1 is the session's task again.
	f.tk.list[2].Delivery = &task.Delivery{Role: "dev#2", Session: "sid-dev#2", QueuedAt: *f.now, SentAt: *f.now}
	assert.Equal(t, "T-1", f.s.heldTasks("dev#2")[0].ID)
}

// An instance resumed on the conversation T-1 was handed to, with T-2 queued at it, is cleared by the owner (/clear) and
// goes on in a new conversation: T-1, handed before that conversation and before the instance started, is still its
// session's task, not T-2.
func TestAResumedTaskStaysTheSessionsAcrossAClear(t *testing.T) {
	f := fixtureWith(t, instancesCrew)
	f.s.Tick()

	old := f.now.Add(-time.Hour)
	current := handed("T-1", "dev#2", old)
	current.Delivery.Session, current.Delivery.SentAt, current.Delivery.AcceptedAt = "sid-resumed", old, old
	f.holds("dev#2", current, openTask("T-2", "dev#2"))

	require.NoError(t, f.s.UpHanding("dev#2", UpOptions{Resume: "sid-resumed"}))
	f.tm.attached["dev#2"] = true
	pid := f.tm.up["dev#2"]

	*f.now = f.now.Add(5 * time.Minute)
	f.rg.byPID[pid] = &registry.Session{SessionID: "sid-resumed", Status: "idle", StatusUpdatedAt: f.now.UnixMilli()}
	f.rg.endedAt["sid-resumed"] = *f.now
	f.s.Tick()
	require.Equal(t, "T-1", f.s.heldTasks("dev#2")[0].ID)

	*f.now = f.now.Add(time.Minute)
	f.rg.byPID[pid] = &registry.Session{SessionID: "sid-after-clear", Status: "idle", StatusUpdatedAt: f.now.UnixMilli()}
	f.rg.endedAt["sid-after-clear"] = *f.now
	f.s.Tick()
	require.Equal(t, "sid-after-clear", f.s.State.Role("dev#2").LastSession)
	assert.Equal(t, "T-1", f.s.heldTasks("dev#2")[0].ID, "a clear does not hand the session the queued task")
}

// As TestAResumedTaskStaysTheSessionsAcrossAClear, with T-3 handed to the instance in another conversation after T-1, before
// the resume, and closed: a hand-out the resumed session never had does not push T-1 out of it, before the clear or after.
func TestAResumedOlderTaskKeepsItsSessionWithClosedHistory(t *testing.T) {
	f := fixtureWith(t, instancesCrew)
	f.s.Tick()

	old := f.now.Add(-time.Hour)
	current := handed("T-1", "dev#2", old)
	current.Delivery.Session, current.Delivery.SentAt, current.Delivery.AcceptedAt = "sid-resumed", old, old
	history := handed("T-3", "dev#2", old.Add(30*time.Minute))
	history.Delivery.Session = "sid-other"
	f.holds("dev#2", current, openTask("T-2", "dev#2"), history)
	f.closeTask("T-3")

	require.NoError(t, f.s.UpHanding("dev#2", UpOptions{Resume: "sid-resumed"}))
	f.tm.attached["dev#2"] = true
	pid := f.tm.up["dev#2"]

	*f.now = f.now.Add(5 * time.Minute)
	f.rg.byPID[pid] = &registry.Session{SessionID: "sid-resumed", Status: "idle", StatusUpdatedAt: f.now.UnixMilli()}
	f.rg.endedAt["sid-resumed"] = *f.now
	f.s.Tick()
	require.Equal(t, "T-1", f.s.heldTasks("dev#2")[0].ID)

	*f.now = f.now.Add(time.Minute)
	f.rg.byPID[pid] = &registry.Session{SessionID: "sid-after-clear", Status: "idle", StatusUpdatedAt: f.now.UnixMilli()}
	f.rg.endedAt["sid-after-clear"] = *f.now
	f.s.Tick()
	require.Equal(t, "sid-after-clear", f.s.State.Role("dev#2").LastSession)
	assert.Equal(t, "T-1", f.s.heldTasks("dev#2")[0].ID, "a clear does not hand the session the queued task")
}

// Queued is every open task waiting at a busy instance behind the one its session works, oldest first; the task a session works,
// another role's task and an instance with only one task are not queued.
func TestQueuedAtBusyInstances(t *testing.T) {
	f := busyWithOverflow(t)

	third := openTask("T-3", "dev#2")
	third.Created = f.now.Add(-time.Hour)
	third.StateAt = f.now.Add(-10 * time.Minute)
	alone := openTask("T-4", "dev#3")
	f.holds("dev#2", third)
	f.holds("dev#3", alone)
	f.holds("ops", openTask("T-5", "ops"), openTask("T-6", "ops"))

	got := f.s.Queued("dev")
	require.Len(t, got, 2)
	assert.Equal(t, "T-2", got[0].Task.ID)
	assert.Equal(t, "dev#2", got[0].Instance)
	assert.Equal(t, "T-3", got[1].Task.ID)
	assert.Equal(t, f.now.Add(-10*time.Minute), got[1].Since, "a reopen restarts its wait")

	assert.Empty(t, f.s.Queued("ops"), "a role with no instances: queues nothing here")
	assert.Empty(t, f.s.Queued("nobody"))
}

// A task moved to a busy instance waits there since it was handed to it, not since it was made; a hand-out to another role, from
// before the move, says nothing of this wait.
func TestQueuedWaitsSinceTheHandOutToItsInstance(t *testing.T) {
	f := busyWithOverflow(t)

	moved := openTask("T-3", "dev#2")
	moved.Created = f.now.Add(-2 * time.Hour)
	moved.Delivery = &task.Delivery{Role: "dev#2", QueuedAt: f.now.Add(-5 * time.Minute)}
	stale := openTask("T-4", "dev#2")
	stale.Created = f.now.Add(-3 * time.Hour)
	stale.Delivery = &task.Delivery{Role: "ops", QueuedAt: f.now.Add(-time.Minute)}
	f.holds("dev#2", moved, stale)

	since := map[string]time.Time{}
	for _, q := range f.s.Queued("dev") {
		since[q.Task.ID] = q.Since
	}

	assert.Equal(t, f.now.Add(-5*time.Minute), since["T-3"])
	assert.Equal(t, f.now.Add(-3*time.Hour), since["T-4"])
}

// Behind the task a session works, queued tasks wait by class first: an urgent one goes before an older normal one, a background one
// after both; the session of an instance that is down starts on the most valuable one.
func TestQueuedByClassThenAge(t *testing.T) {
	f := busyWithOverflow(t)

	urgent := openTask("T-3", "dev#2")
	urgent.Class = task.Urgent
	urgent.Created = f.now.Add(time.Hour)
	background := openTask("T-4", "dev#2")
	background.Class = task.Background
	background.Created = f.now.Add(-time.Hour)
	f.holds("dev#2", urgent, background)

	var ids []string
	for _, q := range f.s.Queued("dev") {
		ids = append(ids, q.Task.ID)
	}

	assert.Equal(t, []string{"T-3", "T-2", "T-4"}, ids)

	next, ok := sessionTask("dev#3", []task.Task{openTask("T-5", "dev#3"), background, urgent})
	require.True(t, ok)
	assert.Equal(t, "T-3", next.ID)
}

// One more session of a role starts the lowest seat that is down, the role itself being copy 1; with none down it says why.
func TestNextCopyIsTheLowestSeatThatIsDown(t *testing.T) {
	upSet := func(names ...string) func(string) bool {
		return func(seat string) bool { return slices.Contains(names, seat) }
	}

	for _, c := range []struct {
		name      string
		instances int
		up        []string
		seat, why string
	}{
		{"nothing up: the role itself", 3, nil, "dev", ""},
		{"the role up: copy 2", 3, []string{"dev"}, "dev#2", ""},
		{"a gap below an upper copy is filled first", 3, []string{"dev", "dev#3"}, "dev#2", ""},
		{"the role down while a copy runs: the role", 3, []string{"dev#2"}, "dev", ""},
		{"the last one free", 3, []string{"dev", "dev#2"}, "dev#3", ""},
		{"all up", 3, []string{"dev", "dev#2", "dev#3"}, "", "all 3 copies of dev are up"},
		{"a copy beyond instances: is not counted", 2, []string{"dev", "dev#2", "dev#3"}, "", "all 2 copies of dev are up"},
		{"no instances: down, the role", 1, nil, "dev", ""},
		{"no instances: up", 1, []string{"dev"}, "", "dev is already up"},
		{"a count below 1 is one seat", 0, []string{"dev"}, "", "dev is already up"},
		{"the most there are is 9", 12, []string{"dev", "dev#2", "dev#3", "dev#4", "dev#5", "dev#6", "dev#7", "dev#8", "dev#9"}, "",
			"all 9 copies of dev are up"},
	} {
		seat, why := NextCopy("dev", c.instances, upSet(c.up...))
		assert.Equal(t, c.seat, seat, c.name)
		assert.Equal(t, c.why, why, c.name)
	}
}
