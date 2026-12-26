package checkup

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cleanup"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
)

// cleanupCrew is a crew with tasks in every state and a directory of things named after them: its leftovers are the
// directory's entries, listed by ls and removed by rm.
type cleanupCrew struct {
	file   string
	c      *crew.Crew
	things string
}

func (cc *cleanupCrew) has(name string) bool {
	_, err := os.Stat(filepath.Join(cc.things, name))

	return err == nil
}

func (cc *cleanupCrew) events(t *testing.T, kind string) []events.Event {
	t.Helper()

	all, err := (&events.Log{Path: cc.c.Layout().Events()}).Read(events.Filter{})
	require.NoError(t, err)

	var out []events.Event

	for _, e := range all {
		if e.Event == kind {
			out = append(out, e)
		}
	}

	return out
}

// newCleanupCrew writes the crew: body is the cleanup block's lines after its leftovers (daily, after, timeout), in
// which %s stands for the directory of things; "-" leaves the leftovers out.
func newCleanupCrew(t *testing.T, body string) *cleanupCrew {
	t.Helper()

	file := testCrew(t, "  dev:\n")
	things := t.TempDir()

	key := fmt.Sprintf(`cleanup:
  leftovers:
    db:
      list: ls %[1]s
      name: "db-t{task}"
      remove: rm -r %[1]s/{name}
    profile:
      list: [ls, %[1]s]
      name: "p{task}-*"
      remove: [rm, -r, "%[1]s/{name}"]
`, things)

	if rest, ok := strings.CutPrefix(body, "-"); ok {
		key, body = "cleanup:\n", rest
	}

	key += strings.ReplaceAll(body, "%s", things)

	raw := mustRead(t, file)
	require.NoError(t, os.WriteFile(file, []byte(strings.Replace(string(raw), "roles:\n", key+"roles:\n", 1)), 0o600))

	c, err := crew.Load(file)
	require.NoError(t, err)

	now := time.Now().UTC()
	old, recent := now.Add(-30*24*time.Hour), now.Add(-3*24*time.Hour)
	store := cli.TaskStore(c)

	put := func(id string, state task.State, updated time.Time) {
		tk := task.Task{ID: id, Role: "dev", Asked: "work " + id, State: state, Created: updated, Updated: updated}
		if state == task.Done || state == task.Dropped {
			tk.Closed = &task.Closure{By: "dev", At: updated, State: state}
		}

		require.NoError(t, store.Put(tk))
	}

	put("T-1", task.Done, old)    // closed long ago: what it left goes
	put("T-2", task.Open, old)    // open, however old: stays
	put("T-3", task.Done, recent) // closed lately: stays
	put("T-4", task.Parked, old)  // parked comes back: stays
	put("T-5", task.Dropped, old) // given up long ago: goes

	for _, name := range []string{
		"db-t1", "db-t2", "db-t3", "db-t4", "db-t5",
		"db-t9",                          // no task T-9
		"db-t1-copy", "notes", "db-main", // not a task's by the pattern
		"p1-chrome", "p2-chrome", "p12-x", // T-1's, T-2's, and one of a T-12 there is not
	} {
		require.NoError(t, os.MkdirAll(filepath.Join(things, name, "data"), 0o700))
	}

	return &cleanupCrew{file: file, c: c, things: things}
}

// What a task left goes once the task has been done or dropped for the span; a thing of an open, parked or lately
// closed task, of no task, or with a name the pattern does not take, stays. Each removal is an event under its task.
func TestCleanupRemovesWhatLongClosedTasksLeft(t *testing.T) {
	cc := newCleanupCrew(t, "")

	out, _, err := zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)

	for _, gone := range []string{"db-t1", "db-t5", "p1-chrome"} {
		assert.False(t, cc.has(gone), "%s should be gone", gone)
	}

	for _, kept := range []string{"db-t2", "db-t3", "db-t4", "db-t9", "db-t1-copy", "notes", "db-main", "p2-chrome", "p12-x"} {
		assert.True(t, cc.has(kept), "%s should stay", kept)
	}

	assert.Contains(t, out, "db db-t1 removed: T-1 is done, last changed 30d ago")
	assert.Contains(t, out, "db db-t5 removed: T-5 is dropped, last changed 30d ago")
	assert.Contains(t, out, "profile p1-chrome removed: T-1 is done, last changed 30d ago")
	assert.Contains(t, out, "db db-t2: stays, T-2 is open")
	assert.Contains(t, out, "db db-t3: stays, T-3 is done, last changed 3d ago, and it goes after 7d")
	assert.Contains(t, out, "db db-t4: stays, T-4 is parked")
	assert.Contains(t, out, "db db-t9: stays, there is no task T-9 here")
	assert.Contains(t, out, "profile p12-x: stays, there is no task T-12 here")
	assert.NotContains(t, out, "notes")
	assert.Contains(t, out, "cleanup: removed 3 leftovers of closed tasks (db 2, profile 1)")

	removed := cc.events(t, "cleanup-removed")
	require.Len(t, removed, 3)
	assert.ElementsMatch(t, []string{"T-1", "T-5", "T-1"}, []string{removed[0].Task, removed[1].Task, removed[2].Task})
	require.Len(t, cc.events(t, "cleanup"), 1)

	st := cleanup.ReadStamp(cc.c.StateDir())
	assert.Equal(t, map[string]int{"db": 2, "profile": 1}, st.Removed)
	assert.Empty(t, st.Problems)
	assert.False(t, st.Ended.IsZero(), "the pass is stamped as over")
	assert.False(t, st.Due(cleanup.BlockOf(cc.c.Cleanup), time.Now()))

	out, _, err = zm(t, cc.file, "doctor")
	_ = err
	assert.Contains(t, out, "3 leftovers removed, 0 daily commands ran")
}

// A closed task keeps what it left while a task that is not long closed still needs it: one that goes on with its
// work, one that reviews it (a reject opens it again), and under auto_review a review that is yet to be made.
func TestCleanupKeepsWhatALiveTaskStillNeeds(t *testing.T) {
	cc := newCleanupCrew(t, "")

	raw := string(mustRead(t, cc.file))
	require.NoError(t, os.WriteFile(cc.file, []byte(strings.Replace(raw, "roles:\n", "auto_review: on\nroutes:\n  - review: {first: reviewer}\nroles:\n  reviewer:\n", 1)), 0o600))
	cc.c = mustCrew(t, cc.file)

	store := cli.TaskStore(cc.c)
	old := time.Now().UTC().Add(-30 * 24 * time.Hour)
	shut := func(state task.State) *task.Closure { return &task.Closure{By: "dev", At: old, State: state} }

	for _, tk := range []task.Task{
		{ID: "T-7", Asked: "first try", State: task.Dropped, Closed: shut(task.Dropped)},
		{ID: "T-8", Asked: "second try", State: task.Open, Checkpoint: &record.Ref{Task: "T-7", Revision: strings.Repeat("c", 64), At: old}},
		{ID: "T-10", Asked: "built", State: task.Done, Closed: shut(task.Done)},
		{ID: "T-6", Asked: "review of T-10", State: task.Open, Review: &task.Review{Of: "T-10", Round: 1}},
		{ID: "T-9", Asked: "built too", State: task.Done, Closed: &task.Closure{By: "dev", At: old, State: task.Done, Review: &task.ReviewDue{Round: 1}}},
	} {
		tk.Role, tk.Created, tk.Updated = "dev", old, old
		require.NoError(t, store.Put(tk))
	}

	for _, name := range []string{"db-t7", "db-t10", "db-t9"} {
		require.NoError(t, os.MkdirAll(filepath.Join(cc.things, name), 0o700))
	}

	out, _, err := zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)

	for _, kept := range []string{"db-t7", "db-t10", "db-t9"} {
		assert.True(t, cc.has(kept), "%s should stay", kept)
	}

	assert.Contains(t, out, "db db-t7: stays, T-8 still needs what T-7 left")
	assert.Contains(t, out, "db db-t10: stays, T-6 still needs what T-10 left")
	assert.Contains(t, out, "db db-t9: stays, the review of T-9 is yet to be made")
	assert.False(t, cc.has("db-t1"), "what nothing needs still goes")
}

// The same for a task whose review's findings are being verified, and one whose result a live task carries.
func TestCleanupKeepsWhatAVerifyOrAResultStillNeeds(t *testing.T) {
	cc := newCleanupCrew(t, "")
	store := cli.TaskStore(cc.c)
	old := time.Now().UTC().Add(-30 * 24 * time.Hour)

	for _, tk := range []task.Task{
		{ID: "T-6", Asked: "verify the review of T-1", State: task.Open, Verify: &task.Verify{Of: "T-7", Task: "T-1", Round: 1}},
		{ID: "T-8", Asked: "goes on from T-5", State: task.Waiting, Result: &record.Ref{Task: "T-5", Revision: strings.Repeat("b", 64), At: old}},
	} {
		tk.Role, tk.Created, tk.Updated = "dev", old, old
		require.NoError(t, store.Put(tk))
	}

	out, _, err := zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)

	assert.True(t, cc.has("db-t1"))
	assert.True(t, cc.has("p1-chrome"))
	assert.True(t, cc.has("db-t5"))
	assert.Contains(t, out, "db db-t1: stays, T-6 still needs what T-1 left")
	assert.Contains(t, out, "db db-t5: stays, T-8 still needs what T-5 left")
	assert.Contains(t, out, "cleanup: nothing to remove")
}

// A line of a list is one name: a thing whose name has a space in it is never taken for a task's by its first word.
func TestCleanupTakesALineForOneName(t *testing.T) {
	cc := newCleanupCrew(t, "")
	old := time.Now().UTC().Add(-30 * 24 * time.Hour)

	require.NoError(t, cli.TaskStore(cc.c).Put(task.Task{ID: "T-10", Role: "dev", Asked: "x", State: task.Done, Created: old, Updated: old,
		Closed: &task.Closure{By: "dev", At: old, State: task.Done}}))
	require.NoError(t, os.MkdirAll(filepath.Join(cc.things, "db-t10 keep"), 0o700))

	out, _, err := zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)

	assert.True(t, cc.has("db-t10 keep"))
	assert.NotContains(t, out, "T-10")
	assert.NotContains(t, out, "problem")
}

// The ledger is read when the pass begins: a task opened again before its turn comes keeps its things.
func TestCleanupLeavesATaskOpenedAgainWhileThePassRan(t *testing.T) {
	cc := newCleanupCrew(t, "")
	store := cli.TaskStore(cc.c)
	file := filepath.Join(cc.c.Layout().Tasks(), "T-1.json")
	closedFile := mustRead(t, file)

	// The list itself opens T-1 again, as a role would in the middle of a long pass.
	done, err := store.Get("T-1")
	require.NoError(t, err)

	open := done
	open.State, open.Closed, open.Updated = task.Open, nil, time.Now().UTC()
	require.NoError(t, store.Put(open))

	again := filepath.Join(t.TempDir(), "T-1.json")
	require.NoError(t, os.WriteFile(again, mustRead(t, file), 0o600))
	require.NoError(t, os.WriteFile(file, closedFile, 0o600))

	raw := string(mustRead(t, cc.file))
	raw = strings.Replace(raw, "list: ls "+cc.things, "list: cp "+again+" "+file+" && ls "+cc.things, 1)
	require.NoError(t, os.WriteFile(cc.file, []byte(raw), 0o600))

	out, _, err := zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)

	assert.True(t, cc.has("db-t1"))
	assert.Contains(t, out, "db db-t1: stays, T-1 changed while the pass ran")
	assert.False(t, cc.has("db-t5"), "the rest of the pass goes on")
}

// The same when the task was closed again at another time: it is not the closing the pass judged.
func TestCleanupLeavesATaskClosedAgainWhileThePassRan(t *testing.T) {
	cc := newCleanupCrew(t, "")
	store := cli.TaskStore(cc.c)
	file := filepath.Join(cc.c.Layout().Tasks(), "T-1.json")
	closedFile := mustRead(t, file)

	done, err := store.Get("T-1")
	require.NoError(t, err)

	lately := time.Now().UTC().Add(-time.Minute)
	redone := done
	redone.Updated, redone.Closed = lately, &task.Closure{By: "dev", At: lately, State: task.Done}
	require.NoError(t, store.Put(redone))

	again := filepath.Join(t.TempDir(), "T-1.json")
	require.NoError(t, os.WriteFile(again, mustRead(t, file), 0o600))
	require.NoError(t, os.WriteFile(file, closedFile, 0o600))

	raw := string(mustRead(t, cc.file))
	raw = strings.Replace(raw, "list: ls "+cc.things, "list: cp "+again+" "+file+" && ls "+cc.things, 1)
	require.NoError(t, os.WriteFile(cc.file, []byte(raw), 0o600))

	out, _, err := zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)

	assert.True(t, cc.has("db-t1"))
	assert.Contains(t, out, "db db-t1: stays, T-1 changed while the pass ran")
}

// A list that printed more than is read, or exited with something of its own still printing, may end in the middle
// of a name: nothing of its kind goes, and the other kind is not held back by it.
func TestCleanupDoesNotTrustAListCutShort(t *testing.T) {
	keepOut, keepWait := cleanup.MaxOutput, cleanup.WaitDelay
	cleanup.MaxOutput, cleanup.WaitDelay = 20, 200*time.Millisecond

	t.Cleanup(func() { cleanup.MaxOutput, cleanup.WaitDelay = keepOut, keepWait })

	cc := newCleanupCrew(t, "")

	// db's list is over the cap in the middle of db-t5; the profiles' list is short.
	raw := string(mustRead(t, cc.file))
	raw = strings.Replace(raw, "list: [ls, "+cc.things+"]", "list: echo p1-chrome", 1)
	require.NoError(t, os.WriteFile(cc.file, []byte(raw), 0o600))

	out, _, err := zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)

	assert.True(t, cc.has("db-t1"))
	assert.True(t, cc.has("db-t5"))
	assert.False(t, cc.has("p1-chrome"))
	assert.Contains(t, out, "cleanup: db: the list (ls "+cc.things+") printed more than is read (20 bytes): nothing of this kind is removed")

	// The same for a list whose child still prints after it exited.
	cleanup.MaxOutput = keepOut
	raw = strings.Replace(raw, "list: ls "+cc.things, "list: ls "+cc.things+"; (sleep 2; echo db-t9) &", 1)
	require.NoError(t, os.WriteFile(cc.file, []byte(raw), 0o600))

	out, _, err = zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)

	assert.True(t, cc.has("db-t1"))
	assert.Contains(t, out, "exited and left something still printing: nothing of this kind is removed")
}

// One pass removes so many and no more; a dry run counts the same way, so it says what the next pass would leave.
func TestCleanupRemovesSoManyAPass(t *testing.T) {
	keep := cleanup.MaxRemoved
	cleanup.MaxRemoved = 1

	t.Cleanup(func() { cleanup.MaxRemoved = keep })

	cc := newCleanupCrew(t, "")

	out, _, err := zm(t, cc.file, "sys", "cleanup", "--dry-run")
	require.NoError(t, err, out)
	assert.Contains(t, out, "db db-t1: would go")
	assert.Contains(t, out, "db db-t5: waits for the next pass, one removes 1 at most")
	assert.Contains(t, out, "(1 leftover would go)")

	out, _, err = zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)
	assert.False(t, cc.has("db-t1"))
	assert.True(t, cc.has("db-t5"))
	assert.True(t, cc.has("p1-chrome"))
	assert.Contains(t, out, "cleanup: removed 1 leftover of closed tasks (db 1)")
}

// A command that outlasts its timeout is killed with what it started: nothing of it goes on after the pass.
func TestCleanupTimeoutEndsWhatTheCommandStarted(t *testing.T) {
	cc := newCleanupCrew(t, "-  timeout: 1s\n  daily:\n    - (sleep 2; touch %s/late) & wait\n")

	out, _, err := zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)
	assert.Contains(t, out, "timed out after 1s")

	time.Sleep(1500 * time.Millisecond)
	assert.False(t, cc.has("late"), "the command's own child was not killed with it")
}

// A stamp that cannot be written does not stop a pass: it may be the pass that makes the room. It is a problem line.
func TestCleanupGoesOnWhenItsStampCannotBeWritten(t *testing.T) {
	cc := newCleanupCrew(t, "")
	require.NoError(t, os.MkdirAll(filepath.Join(cleanup.StampPath(cc.c.StateDir()), "in-the-way"), 0o700))

	out, _, err := zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)

	assert.False(t, cc.has("db-t1"))
	assert.Contains(t, out, "cleanup: removed 3 leftovers of closed tasks (db 2, profile 1), 1 problem")
	assert.True(t, cleanup.BeganLately(cc.c.StateDir(), time.Now()), "the lock file is marked all the same")
}

// doctor tells a pass that runs from one that began and never ended.
func TestCleanupDoctorSaysAPassDidNotFinish(t *testing.T) {
	cc := newCleanupCrew(t, "")
	dir := cc.c.StateDir()

	stamp := func(at time.Time) {
		raw, err := json.Marshal(cleanup.Stamp{At: at, Block: cleanup.BlockOf(cc.c.Cleanup)})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(cleanup.StampPath(dir), raw, 0o600))
	}

	stamp(time.Now().Add(-time.Minute))

	out, _, _ := zm(t, cc.file, "doctor")
	assert.Contains(t, out, "and is running")

	stamp(time.Now().Add(-2 * time.Hour))

	out, _, _ = zm(t, cc.file, "doctor")
	assert.Contains(t, out, "began and did not finish")

	stamp(time.Now().Add(-5 * 24 * time.Hour))

	out, _, _ = zm(t, cc.file, "doctor")
	assert.Contains(t, out, "no pass for 5d: is the ticker running?")
}

// A remove command that did its work and left something of its own running is a removal, not a failure.
func TestCleanupCountsACommandThatLeftAChildBehind(t *testing.T) {
	keep := cleanup.WaitDelay
	cleanup.WaitDelay = 200 * time.Millisecond

	t.Cleanup(func() { cleanup.WaitDelay = keep })

	cc := newCleanupCrew(t, "")
	raw := string(mustRead(t, cc.file))
	raw = strings.Replace(raw, "remove: rm -r "+cc.things+"/{name}", "remove: rm -r "+cc.things+"/{name}; sleep 2 &", 1)
	require.NoError(t, os.WriteFile(cc.file, []byte(raw), 0o600))

	out, _, err := zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)

	assert.False(t, cc.has("db-t1"))
	assert.Contains(t, out, "db db-t1 removed")
	assert.NotContains(t, out, "problem")
	assert.Len(t, cc.events(t, "cleanup-removed"), 3)
}

// A dry run runs the lists and nothing else: it says what would go, with the command, and leaves no stamp or event.
func TestCleanupDryRunRemovesNothing(t *testing.T) {
	cc := newCleanupCrew(t, "  daily:\n    - touch %s/ran\n")

	out, _, err := zm(t, cc.file, "sys", "cleanup", "--dry-run")
	require.NoError(t, err, out)

	for _, kept := range []string{"db-t1", "db-t5", "p1-chrome", "db-t2"} {
		assert.True(t, cc.has(kept), "%s should stay", kept)
	}

	assert.False(t, cc.has("ran"))
	assert.Contains(t, out, "db db-t1: would go, T-1 is done, last changed 30d ago: /bin/sh -c rm -r "+cc.things+"/db-t1")
	assert.Contains(t, out, "profile p1-chrome: would go, T-1 is done, last changed 30d ago: rm -r "+cc.things+"/p1-chrome")
	assert.Contains(t, out, "daily 1: would run touch "+cc.things+"/ran")
	assert.Contains(t, out, "cleanup: a dry run, nothing was removed or run (3 leftovers would go)")
	assert.Empty(t, cc.events(t, "cleanup"))
	assert.True(t, cleanup.ReadStamp(cc.c.StateDir()).At.IsZero(), "a dry run leaves no stamp")
}

// A task file that does not read may be the open task a name belongs to: while there is one, nothing named after a
// task goes. The daily commands still run.
func TestCleanupRemovesNothingWhileATaskFileDoesNotRead(t *testing.T) {
	cc := newCleanupCrew(t, "  daily:\n    - touch %s/ran\n")
	require.NoError(t, os.WriteFile(filepath.Join(cc.c.Layout().Tasks(), "T-6.json"), []byte("{not json"), 0o600))

	out, _, err := zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)

	assert.True(t, cc.has("db-t1"))
	assert.True(t, cc.has("p1-chrome"))
	assert.True(t, cc.has("ran"))
	assert.Contains(t, out, "1 task file cannot be read")
	assert.Contains(t, out, "cleanup: ran 1 daily command, 1 problem")
	assert.Len(t, cleanup.ReadStamp(cc.c.StateDir()).Problems, 1)
}

// The daily commands run in their order; one that fails or outlasts the timeout is a problem that names it, the rest
// still run, and doctor warns with the first problem.
func TestCleanupDailyCommandsAndTheirFailures(t *testing.T) {
	cc := newCleanupCrew(t, `-  timeout: 1s
  daily:
    - touch %s/first
    - echo no space left >&2; exit 3
    - sleep 30
    - [touch, %s/last]
`)

	out, _, err := zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)

	assert.True(t, cc.has("first"))
	assert.True(t, cc.has("last"))
	assert.True(t, cc.has("db-t1"), "no leftovers in this crew file: nothing of a task goes")
	assert.Contains(t, out, "cleanup: daily command 2 (echo no space left >&2; exit 3): no space left (exit status 3)")
	assert.Contains(t, out, "cleanup: daily command 3 (sleep 30): timed out after 1s")
	assert.Contains(t, out, "cleanup: ran 2 daily commands, 2 problems")

	st := cleanup.ReadStamp(cc.c.StateDir())
	assert.Equal(t, 2, st.Daily)
	assert.Len(t, st.Problems, 2)

	out, _, _ = zm(t, cc.file, "doctor")
	assert.Contains(t, out, "2 problems, the first: cleanup: daily command 2")
}

// A remove command that fails leaves the thing counted as not removed and says why; a list that fails stops only its
// own kind.
func TestCleanupCommandsThatFail(t *testing.T) {
	cc := newCleanupCrew(t, "")
	raw := string(mustRead(t, cc.file))
	raw = strings.Replace(raw, "remove: rm -r "+cc.things+"/{name}", "remove: echo {name} is busy >&2; false", 1)
	raw = strings.Replace(raw, "list: [ls, "+cc.things+"]", "list: [ls, "+cc.things+"/nowhere]", 1)
	require.NoError(t, os.WriteFile(cc.file, []byte(raw), 0o600))

	out, _, err := zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)

	assert.True(t, cc.has("db-t1"))
	assert.True(t, cc.has("p1-chrome"))
	assert.Contains(t, out, "cleanup: db db-t1 of T-1: db-t1 is busy (exit status 1)")
	assert.Contains(t, out, "cleanup: profile: the list (ls "+cc.things+"/nowhere):")
	assert.Empty(t, cc.events(t, "cleanup-removed"))
	assert.Empty(t, cleanup.ReadStamp(cc.c.StateDir()).Removed)
}

// The beat only notes a block it sees for the first time: the first pass comes a day later, so there is a day to
// try the block before anything is removed. After that it starts the pass in a process of its own, once a day, and a
// block that was changed waits its day again. A crew without a cleanup starts nothing.
func TestCleanupBeatWaitsADayThenStartsThePass(t *testing.T) {
	cc := newCleanupCrew(t, "")
	dir := cc.c.StateDir()

	var spawned [][]string

	beatAt := func(file string, now time.Time) {
		a := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard, Spawn: func(args []string) error {
			spawned = append(spawned, args)

			return nil
		}})
		a.cleanupBeat(now)
	}

	// The stamp's day is moved back, as if the beat had seen the block a day ago.
	aDayAgo := func() {
		st := cleanup.ReadStamp(dir)
		st.At = st.At.Add(-25 * time.Hour)

		raw, err := json.Marshal(st)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(cleanup.StampPath(dir), raw, 0o600))
	}

	beatAt(cc.file, time.Now())
	assert.Empty(t, spawned, "a block seen for the first time starts nothing")

	st := cleanup.ReadStamp(dir)
	assert.True(t, st.Waiting)
	assert.Equal(t, cleanup.BlockOf(cc.c.Cleanup), st.Block)

	out, _, _ := zm(t, cc.file, "doctor")
	assert.Contains(t, out, "the first pass comes a day after")

	// A pass started all the same does nothing: it is not due.
	out, _, err := zm(t, cc.file, "sys", "cleanup", "--beat")
	require.NoError(t, err, out)
	assert.True(t, cc.has("db-t1"))

	beatAt(cc.file, time.Now().Add(time.Hour))
	assert.Empty(t, spawned)

	// A day later the beat starts the pass, logged as the ticker's.
	aDayAgo()
	beatAt(cc.file, time.Now())
	require.Len(t, spawned, 1)
	assert.Equal(t, []string{"--crew", cc.c.Path, "sys", "cleanup", "--beat"}, spawned[0])

	out, _, err = zm(t, cc.file, "sys", "cleanup", "--beat")
	require.NoError(t, err, out)
	assert.False(t, cc.has("db-t1"))
	require.Len(t, cc.events(t, "cleanup"), 1)
	assert.Equal(t, "ticker", cc.events(t, "cleanup")[0].By)

	// The day has its pass: the beat starts none. Nor does it when only the stamp says a day has gone (it could not
	// be written, say) and the lock file's mark says the pass began lately; a pass started all the same does nothing.
	beatAt(cc.file, time.Now())
	assert.Len(t, spawned, 1)

	aDayAgo()
	beatAt(cc.file, time.Now())
	assert.Len(t, spawned, 1)

	require.NoError(t, os.MkdirAll(filepath.Join(cc.things, "db-t5"), 0o700))
	out, _, err = zm(t, cc.file, "sys", "cleanup", "--beat")
	require.NoError(t, err, out)
	assert.True(t, cc.has("db-t5"))

	// The next day, by the stamp and by the mark, the beat starts the pass again.
	yesterday := time.Now().Add(-25 * time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(dir, "cleanup.lock"), yesterday, yesterday))
	beatAt(cc.file, time.Now())
	assert.Len(t, spawned, 2)

	// The block is changed: it waits its day again, however old the stamp, and a pass started all the same does nothing.
	aDayAgo()

	raw := string(mustRead(t, cc.file))
	require.NoError(t, os.WriteFile(cc.file, []byte(strings.Replace(raw, `name: "db-t{task}"`, `name: "db-t{task}*"`, 1)), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(cc.things, "db-t5-old"), 0o700))

	out, _, err = zm(t, cc.file, "sys", "cleanup", "--beat")
	require.NoError(t, err, out)
	assert.True(t, cc.has("db-t5-old"))

	beatAt(cc.file, time.Now())
	assert.Len(t, spawned, 2)
	assert.True(t, cleanup.ReadStamp(dir).Waiting)
	assert.NotEqual(t, st.Block, cleanup.ReadStamp(dir).Block)

	// A block noted by a clock that ran ahead is noted anew once the clock is right: its day is not skipped.
	beatAt(cc.file, time.Now().Add(-10*time.Minute))
	assert.Len(t, spawned, 2)
	assert.True(t, cleanup.ReadStamp(dir).Waiting)
	assert.WithinDuration(t, time.Now().Add(-10*time.Minute), cleanup.ReadStamp(dir).At, time.Minute)

	// Turned off, the block is forgotten: put back the same a day later, it waits its day as a new one does.
	on := string(mustRead(t, cc.file))
	i, j := strings.Index(on, "cleanup:\n"), strings.Index(on, "roles:\n")
	require.NoError(t, os.WriteFile(cc.file, []byte(on[:i]+"cleanup: off\n"+on[j:]), 0o600))
	beatAt(cc.file, time.Now())
	assert.True(t, cleanup.ReadStamp(dir).At.IsZero())

	require.NoError(t, os.WriteFile(cc.file, []byte(on), 0o600))
	beatAt(cc.file, time.Now().Add(48*time.Hour))
	assert.Len(t, spawned, 2)
	assert.True(t, cleanup.ReadStamp(dir).Waiting)

	// Back to today, for what follows.
	require.NoError(t, cleanup.Seen(dir, cleanup.BlockOf(mustCrew(t, cc.file).Cleanup), time.Now()))

	// By hand a pass runs now, and the ticker's days count from it.
	out, _, err = zm(t, cc.file, "sys", "cleanup")
	require.NoError(t, err, out)
	assert.False(t, cc.has("db-t5-old"))
	assert.False(t, cleanup.ReadStamp(dir).Waiting)

	// A crew without a cleanup starts nothing, and by hand the command says there is nothing to do.
	plain := testCrew(t, "  dev:\n")
	beatAt(plain, time.Now())
	assert.Len(t, spawned, 2)

	_, _, err = zm(t, plain, "sys", "cleanup")
	require.ErrorContains(t, err, "no cleanup")
}
