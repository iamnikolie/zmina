package cmd

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/move"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// countIn is how many lines of a queue hold part.
func countIn(lines []string, part string) int {
	n := 0

	for _, l := range lines {
		if strings.Contains(l, part) {
			n++
		}
	}

	return n
}

// resultFile writes a result of one section and returns its path.
func resultFile(t *testing.T) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "result.json")
	require.NoError(t, os.WriteFile(p, []byte(`{"summary":"it is done"}`), 0o600))

	return p
}

// A task dropped while its packet still waits in the queue of the seat started for it: the packet is taken out, so the seat
// never begins on it, and the seat, which never had it, is told nothing. Its packet is neither accepted nor handed again while
// it is dropped; the owner's reopen hands it again.
func TestDroppingAQueuedTaskWithdrawsItsPacket(t *testing.T) {
	file := testCrew(t, assignSeats+assignOn)

	_, _, err := zm(t, file, "task", "new", "dev", "Fix the form")
	require.NoError(t, err)
	require.Equal(t, 1, countIn(inboxOf(t, file, "dev"), "[zmina T-1] Read handoff packet"), "started on it, its packet waits")

	d := readTask(t, file, "T-1").Delivery
	require.NotNil(t, d)

	as(t, "dispatcher")

	_, errOut, err := zm(t, file, "task", "drop", "1", "--note", "not now")
	require.NoError(t, err, errOut)
	assert.NotContains(t, errOut, "is told")

	inbox := inboxOf(t, file, "dev")
	assert.Zero(t, countIn(inbox, "Read handoff packet"), "the packet is taken out of the queue")
	assert.Zero(t, countIn(inbox, "is dropped"), "a seat that never had it is told nothing")
	assert.Len(t, eventsNamed(t, file, "withdrawn"), 1)

	// The seat that reads the packet anyway is told not to begin; nobody hands it again while it is dropped.
	as(t, "dev")

	_, _, err = zm(t, file, "task", "accept", "1", "--handoff", d.ID)
	require.ErrorContains(t, err, "T-1 is dropped: do not begin on it")

	as(t, "dispatcher")

	_, _, err = zm(t, file, "task", "handoff", "1", "--queue")
	require.ErrorContains(t, err, "T-1 is dropped: its packet is not handed out")
	assert.Zero(t, countIn(inboxOf(t, file, "dev"), "Read handoff packet"))

	// The owner reopens it: handed to its seat again, and work goes on.
	as(t, "")

	_, _, err = zm(t, file, "task", "set", "1", "open", "--note", "needed after all")
	require.NoError(t, err)
	assert.Equal(t, task.Open, readTask(t, file, "T-1").State)
	assert.Equal(t, 1, countIn(inboxOf(t, file, "dev"), "[zmina T-1] Read handoff packet"))
}

// A task dropped once its seat has it (the packet was submitted and accepted): the seat is told, once, who dropped it and why,
// as a line it acks; nothing else is done to it. Its done and its result are refused with why, the owner's forced close too, and
// the task stays dropped with no result. Reopened by the owner, it is handed again and closes as before.
func TestDroppingAnAcceptedTaskTellsItsSeatOnce(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "up", "dev")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "new", "dev", "Review the change")
	require.NoError(t, err)

	// The seat took its packet: the line left the queue, and the hand-out was submitted and accepted.
	withRole(t, file, "dev", func(rs *shift.RoleState) { rs.Inbox = nil })

	store := cli.TaskStore(mustCrew(t, file))
	tk, err := store.Get("T-1")
	require.NoError(t, err)

	now := time.Now().UTC()
	tk.Delivery.SentAt, tk.Delivery.AcceptedAt = now, now
	require.NoError(t, store.Put(tk))

	as(t, "dispatcher")

	_, errOut, err := zm(t, file, "task", "drop", "1", "--note", "not now")
	require.NoError(t, err, errOut)
	assert.Contains(t, errOut, "dev is told T-1 is dropped")

	told := "T-1 is dropped by dispatcher: not now. Stop work on it"
	inbox := inboxOf(t, file, "dev")
	require.Equal(t, 1, countIn(inbox, told), inbox)
	assert.Equal(t, 1, countIn(inbox, "zmina task set T-1 open"))

	// Dropped again: told no second time.
	_, _, err = zm(t, file, "task", "drop", "1", "--note", "still not")
	require.NoError(t, err)
	assert.Equal(t, 1, countIn(inboxOf(t, file, "dev"), "T-1 is dropped by dispatcher"))

	// The seat's done and result are refused with why; nothing of the task moves.
	as(t, "dev")

	_, _, err = zm(t, file, "task", "done", "1", "--note", "finished")
	require.ErrorContains(t, err, "T-1 is dropped (by dispatcher, ")
	require.ErrorContains(t, err, "still not): it is not closed as done, and no review is made of it")

	_, _, err = zm(t, file, "task", "result", "1", "--file", resultFile(t))
	require.ErrorContains(t, err, "no result is saved for it")

	_, _, err = zm(t, file, "task", "done", "1", "--result", resultFile(t))
	require.ErrorContains(t, err, "no result is saved for it")

	// The owner too: reopened first, not closed past it.
	as(t, "")

	_, _, err = zm(t, file, "task", "done", "1", "--force")
	require.ErrorContains(t, err, "zmina task set T-1 open")

	got := readTask(t, file, "T-1")
	assert.Equal(t, task.Dropped, got.State)
	assert.Nil(t, got.Result)
	require.NotNil(t, got.Closed)
	assert.Equal(t, task.Dropped, got.Closed.State)

	// Reopened: handed to the seat again, and its close works as before.
	_, _, err = zm(t, file, "task", "set", "1", "open", "--note", "needed after all")
	require.NoError(t, err)
	assert.Equal(t, 1, countIn(inboxOf(t, file, "dev"), "[zmina T-1] Read handoff packet"))

	as(t, "dev")

	saveHandoff(t, file, "T-1", nil)

	_, errOut, err = zm(t, file, "task", "done", "1", "--note", "finished")
	require.NoError(t, err, errOut)
	assert.Equal(t, task.Done, readTask(t, file, "T-1").State)
}

// A close already under way when the task is dropped (its check runs, with no lock held): the drop goes through, and the close
// is refused once the check ends, the task left dropped.
func TestACloseUnderWayWhenTheTaskIsDroppedIsRefused(t *testing.T) {
	marks := t.TempDir()
	started, release := filepath.Join(marks, "started"), filepath.Join(marks, "release")

	run := "touch " + started + "; i=0; while [ ! -f " + release + " ] && [ $i -lt 300 ]; do sleep 0.1; i=$((i+1)); done; test -f " + release

	c := newCheckCrew(t, "done_check: {run: \""+run+"\", timeout: 1m}\n")
	c.task(t)

	old := shift.LockWait
	shift.LockWait = 3 * time.Second

	t.Cleanup(func() { shift.LockWait = old })

	done := make(chan error, 1)

	go func() {
		_, _, err := zm(t, c.file, "task", "done", "1")
		done <- err
	}()

	require.Eventually(t, func() bool { _, err := os.Stat(started); return err == nil }, 20*time.Second,
		20*time.Millisecond, "the check began")

	_, _, err := zm(t, c.file, "task", "drop", "1", "--note", "not now")
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(release, []byte("go"), 0o600))

	select {
	case err := <-done:
		require.ErrorContains(t, err, "T-1 is dropped (")
		require.ErrorContains(t, err, "it is not closed as done")
	case <-time.After(30 * time.Second):
		t.Fatal("task done did not end")
	}

	got := readTask(t, c.file, "T-1")
	assert.Equal(t, task.Dropped, got.State)
	require.NotNil(t, got.Closed)
	assert.Nil(t, got.Closed.Check, "no check is kept as a close of it")
}

// A role's close of a dropped task in a crew whose loop reviews finished work: refused, and no review is filed for it.
func TestADroppedTaskGetsNoReview(t *testing.T) {
	file := reviewCrew(t, reviewSeats, "auto_review: on\n")
	id := workTask(t, file, "dev")

	as(t, "dispatcher")

	_, _, err := zm(t, file, "task", "drop", id, "--note", "not now")
	require.NoError(t, err)

	as(t, "dev")

	_, _, err = zm(t, file, "task", "done", id, "--note", "finished")
	require.ErrorContains(t, err, id+" is dropped (by dispatcher, ")

	as(t, "")

	assert.Equal(t, 1, taskCount(t, file), "no review task is made")
	assert.Equal(t, task.Dropped, readTask(t, file, id).State)
	assert.Nil(t, readTask(t, file, id).Closed.Review)
}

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

// A seat whose queue is full when its task is dropped is told all the same: the line goes past the bound of the queue (20 lines),
// since nothing would say it again once the queue had room.
func TestADropIsToldPastAFullQueue(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "up", "dev")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "new", "dev", "Review the change")
	require.NoError(t, err)

	full := make([]string, 20)
	for i := range full {
		full[i] = "a line the seat has not read yet " + strconv.Itoa(i)
	}

	withRole(t, file, "dev", func(rs *shift.RoleState) { rs.Inbox = full })

	store := cli.TaskStore(mustCrew(t, file))
	tk, err := store.Get("T-1")
	require.NoError(t, err)

	now := time.Now().UTC()
	tk.Delivery.SentAt, tk.Delivery.AcceptedAt = now, now
	require.NoError(t, store.Put(tk))

	as(t, "dispatcher")

	_, errOut, err := zm(t, file, "task", "drop", "1", "--note", "not now")
	require.NoError(t, err, errOut)
	assert.Contains(t, errOut, "dev is told T-1 is dropped")
	assert.NotContains(t, errOut, "was not told")

	inbox := inboxOf(t, file, "dev")
	assert.Equal(t, 1, countIn(inbox, "T-1 is dropped by dispatcher: not now. Stop work on it"), inbox)
	assert.Len(t, inbox, len(full)+1, "the lines that waited stay")
}

// The seat that was working a dropped task does not set it open or waiting again: its work was called off over it. The
// dispatcher and the owner's hand reopen it.
func TestASeatDoesNotReopenItsOwnDroppedTask(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "task", "new", "dev", "Fix the form")
	require.NoError(t, err)

	as(t, "dispatcher")

	_, _, err = zm(t, file, "task", "drop", "1", "--note", "not now")
	require.NoError(t, err)

	as(t, "dev")

	for _, state := range []string{"open", "waiting"} {
		_, _, err = zm(t, file, "task", "set", "1", state, "--note", "I want it back")
		require.ErrorContains(t, err, "T-1 is dropped: dev does not reopen a task it was working; the owner or dispatcher does")
		assert.Equal(t, task.Dropped, readTask(t, file, "T-1").State, state)
	}

	as(t, "dispatcher")

	_, _, err = zm(t, file, "task", "set", "1", "open", "--note", "needed after all")
	require.NoError(t, err)
	assert.Equal(t, task.Open, readTask(t, file, "T-1").State)

	_, _, err = zm(t, file, "task", "drop", "1", "--note", "not now again")
	require.NoError(t, err)

	as(t, "")

	_, _, err = zm(t, file, "task", "set", "1", "open")
	require.NoError(t, err)
	assert.Equal(t, task.Open, readTask(t, file, "T-1").State)
}

// A drop zmina makes itself does what task drop does to the seat: a verify task past its wait, held by its seat, is told to it.
func TestAVerifyDroppedForItsWaitTellsItsSeat(t *testing.T) {
	file := verifyCrew(t, "auto_review: {verify: on}\n")

	id := workTask(t, file, "dev")
	closeAs(t, file, "dev", id)
	rejectWithFindings(t, file, "reviewer", "T-2")

	v := readTask(t, file, "T-3")
	require.NotNil(t, v.Verify)

	// Its seat is up (the verify started it) and has it.
	now := time.Now().UTC()
	v.Created = now.Add(-review.VerifyWait - time.Minute)
	v.Delivery = &task.Delivery{ID: "pkt-v", Role: v.Role, Gen: 1, Line: "[zmina T-3] Read handoff packet \"x\"", QueuedAt: now,
		SentAt: now, AcceptedAt: now}
	require.NoError(t, cli.TaskStore(mustCrew(t, file)).Put(v))
	withRole(t, file, v.Role, func(rs *shift.RoleState) { rs.Up, rs.Inbox = true, nil })

	reviewBeatOutput(t, file)

	assert.Equal(t, task.Dropped, readTask(t, file, "T-3").State)
	assert.Equal(t, 1, countIn(inboxOf(t, file, v.Role), "T-3 is dropped by zmina: no verdicts in"), inboxOf(t, file, v.Role))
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

	a := &app{App: &cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}}
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		return a.cleanupTake(s, move.Taking{ID: "m-1", Role: "dev", From: "node1", Origins: []string{"node1/T-7"}})
	}))

	assert.Equal(t, task.Dropped, readTask(t, file, "T-1").State)
	assert.Zero(t, countIn(inboxOf(t, file, "dev"), "Read handoff packet"), "the packet is taken out")
	assert.Len(t, eventsNamed(t, file, "withdrawn"), 1)
}
