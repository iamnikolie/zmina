package shift

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/watch"
)

const scoutYAML = crewYAML + `watch:
  errs:
    kind: exec
    every: 1h
    run: [gate]
    baseline: false
    task:
      asked: look into the new errors
      role: designer
`

// scoutFix is a crew with one scout whose tasks the fake ledger takes, as the command layer would make them.
func scoutFix(t *testing.T, body string) (fix, *[]watch.Event) {
	t.Helper()

	f := fixtureWith(t, body)

	var told []watch.Event

	f.s.ScoutTask = func(s *Shift, w *crew.Watch, e watch.Event) (task.Task, error) {
		told = append(told, e)
		text, cut, err := ReadScoutMemory(w.Task.MemoryPath())
		require.NoError(t, err)

		return s.Tasks.Add(task.Task{Role: w.Task.Role, Asked: w.Task.Asked + "\n\n" + e.Line(),
			Scout: &task.Scout{Watch: w.Name, Memory: w.Task.MemoryPath(), Text: text, Cut: cut}}, s.Now())
	}

	return f, &told
}

// closeTask closes a scout's task as the ledger does: its state and a closure.
func closeTask(t *testing.T, f fix, id string, st task.State) {
	t.Helper()

	tk, err := f.tk.Get(id)
	require.NoError(t, err)

	tk.State, tk.Updated = st, *f.now
	tk.Closed = &task.Closure{By: "designer", At: *f.now, State: st}
	require.NoError(t, f.tk.Put(tk))
}

func TestAScoutsNewsIsOneTaskAndNoNote(t *testing.T) {
	f, told := scoutFix(t, scoutYAML)

	mem := f.s.Crew.Watches["errs"].Task.MemoryPath()
	require.NoError(t, os.MkdirAll(filepath.Dir(mem), 0o700))
	require.NoError(t, os.WriteFile(mem, []byte("the timeout noise is known\n"), 0o600))

	did := cycle(t, f, watch.Result{Events: []watch.Event{ev("api", "3"), ev("web", "1")}})

	assert.Empty(t, f.s.State.Signals, "the dispatcher is not told")
	require.Len(t, *told, 1, "one run's news is one task")
	assert.Equal(t, "errs — pipeline 3, pipeline 1", (*told)[0].Text)
	assert.Contains(t, did, "errs: T-1 for api")
	assert.True(t, f.ev.has("watch:errs", "scout-task"))

	tk, err := f.tk.Get("T-1")
	require.NoError(t, err)
	require.NotNil(t, tk.Scout)
	assert.Equal(t, "the timeout noise is known\n", tk.Scout.Text, "the task carries the memory")

	st := f.s.State.Watch["errs"]
	assert.Empty(t, st.Waiting(), "a scout's news waits on no ack")
	assert.Len(t, st.Keys, 2)

	// While T-1 is open the scout does not run its gate.
	*f.now = f.now.Add(2 * time.Hour)
	assert.Empty(t, f.s.DueWatches())

	closeTask(t, f, "T-1", task.Done)
	cycle(t, f, watch.Result{Events: []watch.Event{ev("api", "5")}})
	require.Len(t, *told, 2)
	assert.Equal(t, "pipeline 5", (*told)[1].Text)
}

func TestAScoutPausesAfterItsTasksAreClosedWithNothing(t *testing.T) {
	f, told := scoutFix(t, scoutYAML)

	for i, fp := range []string{"1", "2", "3"} {
		*f.now = f.now.Add(2 * time.Hour)
		cycle(t, f, watch.Result{Events: []watch.Event{ev("api", fp)}})
		require.Len(t, *told, i+1)
		closeTask(t, f, fmt.Sprintf("T-%d", i+1), task.Dropped)
	}

	*f.now = f.now.Add(2 * time.Hour)
	assert.Empty(t, f.s.DueWatches(), "paused: the gate does not run")
	assert.Equal(t, []string{"errs: paused: its last 3 tasks were closed with nothing (T-3, T-2, T-1); " +
		"zmina watch resume errs runs it again"}, f.s.State.Signals, "it says so")
	assert.True(t, f.ev.has("watch:errs", "watch-paused"))

	*f.now = f.now.Add(2 * time.Hour)
	assert.Empty(t, f.s.DueWatches())
	assert.Len(t, f.s.State.Signals, 1, "said once")

	v := f.s.WatchViews()[0].Scout
	require.NotNil(t, v)
	assert.True(t, v.Paused)
	assert.Equal(t, []string{"T-3", "T-2", "T-1"}, v.Empty)

	// A run by hand while paused makes no task: the news waits for the resume.
	run, err := f.s.BeginWatch("errs")
	require.NoError(t, err)

	did := f.s.FinishWatch(run, watch.Result{Events: []watch.Event{ev("api", "4")}}, false)
	assert.Contains(t, strings.Join(did, "\n"), "not queued, retried next run: api: the scout makes no task now: paused")
	assert.Len(t, *told, 3)

	line, err := f.s.ResumeScout("errs")
	require.NoError(t, err)
	assert.Equal(t, "errs: resumed; its next run may make a task", line)
	assert.True(t, f.ev.has("watch:errs", "watch-resumed"))

	*f.now = f.now.Add(2 * time.Hour)
	cycle(t, f, watch.Result{Events: []watch.Event{ev("api", "4")}})
	require.Len(t, *told, 4, "resumed: the news that waited is a task")
}

func TestAScoutsEmptyRowEndsAtADoneTask(t *testing.T) {
	f, _ := scoutFix(t, scoutYAML)

	add := func(st task.State, at time.Time) {
		tk, err := f.tk.Add(task.Task{Role: "designer", Scout: &task.Scout{Watch: "errs"}}, at)
		require.NoError(t, err)
		closeTaskAt(t, f, tk.ID, st, at)
	}

	base := *f.now
	add(task.Dropped, base.Add(time.Minute))
	add(task.Dropped, base.Add(2*time.Minute))
	add(task.Done, base.Add(3*time.Minute))
	add(task.Dropped, base.Add(4*time.Minute))
	add(task.Parked, base.Add(5*time.Minute))
	add(task.Dropped, base.Add(6*time.Minute))

	// A task zmina dropped itself as it was made has no closure: it is passed over.
	_, err := f.tk.Add(task.Task{Role: "designer", State: task.Dropped, Updated: base.Add(7 * time.Minute),
		Scout: &task.Scout{Watch: "errs"}}, base)
	require.NoError(t, err)

	mine := scoutTasks("errs", f.s.allTasks())
	assert.Equal(t, []string{"T-6", "T-4"}, scoutEmpty(mine, time.Time{}), "a parked one is passed over, a done one ends it")
	assert.Equal(t, []string{"T-6"}, scoutEmpty(mine, base.Add(5*time.Minute)), "closes before the resume do not count")

	*f.now = base.Add(2 * time.Hour)
	assert.Len(t, f.s.DueWatches(), 1, "two of three: not paused")
}

func closeTaskAt(t *testing.T, f fix, id string, st task.State, at time.Time) {
	t.Helper()

	tk, err := f.tk.Get(id)
	require.NoError(t, err)

	tk.State, tk.Updated = st, at
	tk.Closed = &task.Closure{By: "designer", At: at, State: st}
	require.NoError(t, f.tk.Put(tk))
}

func TestAScoutWhoseTaskCannotBeMadeNotesTheDispatcher(t *testing.T) {
	f, _ := scoutFix(t, scoutYAML)
	f.s.ScoutTask = func(*Shift, *crew.Watch, watch.Event) (task.Task, error) {
		return task.Task{}, errors.New("no rule matched")
	}

	cycle(t, f, watch.Result{Events: []watch.Event{ev("api", "1")}})
	assert.Equal(t, []string{"errs: pipeline 1 (scout: no task made: no rule matched)"}, f.s.State.Signals)
	assert.True(t, f.ev.has("watch:errs", "scout-failed"))
	assert.Empty(t, f.s.State.Watch["errs"].Waiting(), "said once: a scout's news waits on no ack")
}

func TestAScoutTasksPacketCarriesItsMemoryAndRule(t *testing.T) {
	f, _ := scoutFix(t, scoutYAML)

	mem := f.s.Crew.Watches["errs"].Task.MemoryPath()
	assert.Equal(t, filepath.Join(filepath.Dir(f.s.Crew.Path), "scouts", "errs.md"), mem, "the default memory file")

	tk := task.Task{ID: "T-1", Role: "designer", State: task.Open, Asked: "look into the new errors",
		Scout: &task.Scout{Watch: "errs", Memory: mem, Text: "ruled out: the timeout noise"}}

	p, err := f.s.TaskPacket("designer", tk)
	require.NoError(t, err)
	require.NotNil(t, p.Task.Scout)
	assert.Equal(t, "ruled out: the timeout noise", p.Task.Scout.Text)
	assert.Contains(t, p.Instructions, "This task was made by scout errs")
	assert.Contains(t, p.Instructions, "rewrite '"+mem+"'")
	assert.Contains(t, p.Instructions, "task drop T-1 --note")
	assert.Contains(t, p.Instructions, "3 such closes in a row pause the scout")

	plain, err := f.s.TaskPacket("designer", task.Task{ID: "T-2", Role: "designer", State: task.Open})
	require.NoError(t, err)
	assert.NotContains(t, plain.Instructions, "scout", "a task no scout made has the packet it always had")
}

func TestReadScoutMemoryCutsALongFile(t *testing.T) {
	dir := t.TempDir()

	text, cut, err := ReadScoutMemory(filepath.Join(dir, "none.md"))
	require.NoError(t, err)
	assert.Empty(t, text)
	assert.False(t, cut)

	long := filepath.Join(dir, "long.md")
	require.NoError(t, os.WriteFile(long, []byte(strings.Repeat("x", ScoutMemoryMax+10)), 0o600))

	text, cut, err = ReadScoutMemory(long)
	require.NoError(t, err)
	assert.Len(t, text, ScoutMemoryMax)
	assert.True(t, cut)
}

func TestAScoutTaskBlockIsChecked(t *testing.T) {
	bad := func(task string) error {
		dir := t.TempDir()
		path := filepath.Join(dir, "crew.yaml")
		require.NoError(t, os.WriteFile(path, []byte(crewYAML+"watch:\n  errs:\n    kind: exec\n    every: 1h\n    run: [gate]\n"+
			"    task:\n"+task), 0o600))

		_, err := crew.Load(path)

		return err
	}

	assert.ErrorContains(t, bad("      role: designer\n"), "needs asked")
	assert.ErrorContains(t, bad("      asked: x\n"), "needs role:, or routes:")
	assert.ErrorContains(t, bad("      asked: x\n      role: nobody\n"), `role "nobody" is no role`)
	assert.ErrorContains(t, bad("      asked: x\n      role: dispatcher\n"), "the dispatcher hands work out")
	assert.ErrorContains(t, bad("      asked: x\n      role: designer\n      worktree: true\n"), "worktree: true needs a repo")
	assert.ErrorContains(t, bad("      asked: x\n      role: designer\n      pause_after: 0.5\n"), "pause_after")
	require.NoError(t, bad("      asked: x\n      role: designer\n      pause_after: off\n      memory: notes/errs.md\n"))
	assert.ErrorContains(t, bad("      asked: x\n      role: designer\n      class: low\n"), "class: urgent, normal or background")
	require.NoError(t, bad("      asked: x\n      role: designer\n      class: urgent\n"))
}

func TestAPauseNoticeRefusedByAFullQueueIsSaidOnceItDrains(t *testing.T) {
	f, told := scoutFix(t, strings.Replace(scoutYAML, "      role: designer\n", "      role: designer\n      pause_after: 1\n", 1))

	cycle(t, f, watch.Result{Events: []watch.Event{ev("api", "1")}})
	require.Len(t, *told, 1)
	closeTask(t, f, "T-1", task.Dropped)

	for i := range signalsMax {
		f.s.State.Signals = append(f.s.State.Signals, fmt.Sprintf("other: note %d", i))
	}

	*f.now = f.now.Add(2 * time.Hour)
	assert.Empty(t, f.s.DueWatches(), "paused")
	assert.Len(t, f.s.State.Signals, signalsMax, "the queue is full: the pause notice is not queued")
	assert.False(t, f.ev.has("watch:errs", "watch-paused"))
	assert.Empty(t, f.s.readScoutState("errs").Told, "not marked said")

	f.s.State.Signals = nil

	*f.now = f.now.Add(time.Minute)
	assert.Empty(t, f.s.DueWatches())
	assert.Equal(t, []string{"errs: paused: its last task was closed with nothing (T-1); zmina watch resume errs runs it again"},
		f.s.State.Signals, "said once the queue drained")

	*f.now = f.now.Add(time.Minute)
	assert.Empty(t, f.s.DueWatches())
	assert.Len(t, f.s.State.Signals, 1, "and only once")
}

func TestResumeIsRefusedOnANodeThatDoesNotRunTheScout(t *testing.T) {
	body := spreadYAML + "watch:\n  errs:\n    kind: exec\n    every: 1h\n    run: [gate]\n    place: beta\n" +
		"    task:\n      asked: look\n      role: dev\n"

	a, _ := placedFixture(t, body, "alpha")

	_, err := a.s.ResumeScout("errs")
	require.EqualError(t, err, "watch errs is placed on beta, not on this node (alpha): run it there")
	assert.NoFileExists(t, a.s.Crew.Layout().ScoutState("errs"), "nothing written")

	b, _ := placedFixture(t, body, "beta")

	line, err := b.s.ResumeScout("errs")
	require.NoError(t, err)
	assert.Equal(t, "errs: was not paused; the closes so far no longer count", line)
}
