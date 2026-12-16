package cmd

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/doctor"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/taskproof"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// task show says who set each criterion list and check: the owner, the dispatcher, the author (marked self-set). A check after merge
// the author set still runs, and its pass is shown as the author's own word, not as verified.
func TestTaskShowSaysWhoSetEachCheck(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")

	_, _, err := zm(t, file, "task", "set", "T-1", "--criteria", "the login works")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dispatcher")

	_, _, err = zm(t, file, "task", "set", "T-1", "--check", "true")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dev")

	out, _, err := zm(t, file, "task", "after-merge", "T-1", "test -f fix", "--window", "0s")
	require.NoError(t, err)
	assert.Contains(t, out, "waits for the merge · set by the author (dev): self-set")

	shown, _, err := zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, shown, "T-1 · dev · open · by hand · ", "the owner handed it: not handed itself")
	assert.NotContains(t, shown, "handed itself")
	assert.Contains(t, shown, "criteria (set by the owner):\n  1. the login works\n")
	assert.Contains(t, shown, "not that the work is right · set by the dispatcher (dispatcher)\n")
	assert.Contains(t, shown, "after merge, 0s after the merge: test -f fix · waits for the merge · set by the author (dev): self-set\n")

	// The role rewrites its own exam: marked.
	_, _, err = zm(t, file, "task", "set", "T-1", "--criteria", "it compiles")
	require.NoError(t, err)

	shown, _, err = zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, shown, "criteria (set by the author (dev): self-set):\n  1. it compiles\n")

	t.Setenv("ZMINA_ROLE", "")

	// It still runs, and passes; the pass is the author's word.
	git(repo, "merge", "-q", "--no-ff", "-m", "merge", afterMergeTask(t, file, "T-1").Branch)

	line := afterMergeBeatAt(t, file, time.Now())
	assert.Contains(t, line, "after merge T-1: passed (test -f fix) (self-set by dev)")

	am := afterMergeTask(t, file, "T-1").AfterMerge
	require.NotNil(t, am.Ran)
	assert.True(t, am.Ran.Passed())

	shown, _, err = zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, shown, "(self-set: the author's own check, not verified) · set by the author (dev): self-set")

	evs, err := cli.EventLog(mustCrew(t, file)).Read(events.Filter{Task: "T-1"})
	require.NoError(t, err)

	var passed string

	for _, e := range evs {
		if e.Event == "after-merge-passed" {
			passed = e.Detail
		}
	}

	assert.Equal(t, "test -f fix (self-set by dev)", passed)
}

// A task a role made for itself says so; one the owner or the dispatcher set the after-merge check of shows no self-set mark.
func TestTaskShowMarksATaskARoleHandedItself(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err := zm(t, file, "task", "new", "dev", "--criteria", "mine", "tidy up")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "")

	shown, _, err := zm(t, file, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, shown, "T-1 · dev · open · by dev (handed itself) · ")
	assert.Contains(t, shown, "criteria (set by the author (dev): self-set):\n")
}

// A task written before zmina kept who set its criteria and check has them read from the log, and said so.
func TestTaskShowReadsAnOlderTasksSetterFromTheLog(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "task", "new", "dev", "--criteria", "a", "old work")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, file, "task", "set", "1", "--criteria", "b")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "")

	// As an older zmina wrote it: no setter on the task.
	s := cli.TaskStore(mustCrew(t, file))
	tk, err := s.Get("T-1")
	require.NoError(t, err)

	tk.CriteriaBy = ""
	require.NoError(t, s.Put(tk))

	shown, _, err := zm(t, file, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, shown, "criteria (set by the author (dev): self-set, from the log):\n")
}

func TestSetByFromLog(t *testing.T) {
	tk := task.Task{ID: "T-4", Role: "dev"}
	ev := func(by, detail string) events.Event {
		return events.Event{Event: "task", Task: "T-4", By: by, Detail: detail}
	}
	none := time.Time{}

	made := []events.Event{ev("lead", "new: fix it")}
	assert.Equal(t, "lead", taskproof.SetByFromLog(made, tk, "criteria", none), "made with them")
	assert.Equal(t, "lead", taskproof.SetByFromLog(made, tk, "check", none))

	set := append(made, ev("dev", "open, role dev, budget $2.5, criteria: 2"), ev("hand", "check: make test, then lint"),
		ev("dev", "done"), events.Event{Event: "task", Task: "T-5", By: "qa", Detail: "criteria: 1"})
	assert.Equal(t, "dev", taskproof.SetByFromLog(set, tk, "criteria", none), "zmina's own words before it")
	assert.Equal(t, "hand", taskproof.SetByFromLog(set, tk, "check", none), "a command with a comma in it is still the check")
	assert.Equal(t, "lead", taskproof.SetByFromLog(append(set[:2:2], ev("lead", "criteria cleared, check: x")), tk, "check", none),
		"criteria then a check")

	// Free text before the words could be the words: the setter is not known from there on, whoever it was before.
	for _, detail := range []string{
		"note: reviewed scope, criteria: 1",
		"title: a, criteria: 1",
		"on alex, criteria: 1",
		"check: echo done, criteria: 1",
	} {
		assert.Empty(t, taskproof.SetByFromLog(append(set[:2:2], ev("hand", detail)), tk, "criteria", none), detail)
	}

	assert.Empty(t, taskproof.SetByFromLog(append(set[:3:3], ev("hand", "note: on the check, check: x")), tk, "check", none))
	assert.Equal(t, "hand", taskproof.SetByFromLog(append(set[:3:3], ev("lead", "note: the check is slow")), tk, "check", none),
		"a note that names a check without its words is no change of it")

	// A later sure change makes it known again.
	assert.Equal(t, "lead", taskproof.SetByFromLog(append(set[:2:2], ev("hand", "note: x, criteria: 1"), ev("lead", "criteria: 3")), tk,
		"criteria", none))

	// Until: the check a closed task ran was set before its close.
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	before, after := ev("lead", "check: make test"), ev("hand", "check: false")
	before.TS, after.TS = at.Add(-time.Hour), at.Add(time.Hour)
	assert.Equal(t, "lead", taskproof.SetByFromLog([]events.Event{before, after}, tk, "check", at))

	assert.Empty(t, taskproof.SetByFromLog(nil, tk, "criteria", none))
}

// The setter of the check a legacy closure ran is read up to the start of that run, and only when the close after it is in the
// log with no change that may have been of the check between them.
func TestClosedCheckSetBy(t *testing.T) {
	ran := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	tk := task.Task{ID: "T-4", Role: "dev", Closed: &task.Closure{Check: &donecheck.Result{Run: "make test", At: ran}}}
	ev := func(by, detail string, at time.Duration) events.Event {
		return events.Event{Event: "task", Task: "T-4", By: by, Detail: detail, TS: ran.Add(at)}
	}
	set, closed := ev("dev", "check: make test", -time.Minute), ev("dev", "done", time.Second)

	assert.Equal(t, "dev", taskproof.ClosedCheckSetBy([]events.Event{set, closed}, tk))
	assert.Equal(t, "dev", taskproof.ClosedCheckSetBy([]events.Event{
		ev("hand", "check: true", -time.Hour), ev("hand", "done", -59*time.Minute), ev("hand", "open", -58*time.Minute), set,
		closed, ev("hand", "check: false", time.Minute), ev("hand", "note: more", 2*time.Minute),
	}, tk), "an earlier lifecycle and changes after the close say nothing of it")

	// A change of the check logged after the run began and before its close: the line came late, and who set what ran is not sure.
	assert.Empty(t, taskproof.ClosedCheckSetBy([]events.Event{set, ev("hand", "check: make test", 500*time.Millisecond), closed}, tk))
	assert.Empty(t, taskproof.ClosedCheckSetBy([]events.Event{set, ev("hand", "note: x, check: y", 500*time.Millisecond), closed}, tk))
	assert.Equal(t, "dev", taskproof.ClosedCheckSetBy([]events.Event{set, ev("hand", "note: slow", 500*time.Millisecond), closed}, tk))

	assert.Empty(t, taskproof.ClosedCheckSetBy([]events.Event{set}, tk), "no close after the run")

	unstarted := tk
	unstarted.Closed = &task.Closure{Check: &donecheck.Result{Run: "make test"}}
	assert.Empty(t, taskproof.ClosedCheckSetBy([]events.Event{set, closed}, unstarted), "no start kept")
}

// zmina doctor's self-judged section: each place a role judges its own case, with what stands in it now.
func TestSelfJudgedPlaces(t *testing.T) {
	c := mustCrew(t, testCrew(t, "  dev: {}\n  qa: {}\n"))

	tasks := []task.Task{
		// Handed itself, its own criteria, no worktree: done on its word.
		{ID: "T-1", Role: "dev", By: "dev", State: task.Open, Criteria: []string{"a"}, CriteriaBy: "dev"},
		// Closed, its check after merge its own and still to run.
		{ID: "T-2", Role: "dev", By: "hand", State: task.Done, Criteria: []string{"a"}, CriteriaBy: "hand",
			AfterMerge: &task.AfterMerge{Check: donecheck.Spec{Run: "true"}, By: "dev#2"}},
		// The dispatcher's own.
		{ID: "T-3", Role: "dispatcher", By: "hand", State: task.Waiting},
		// Criteria from before zmina kept the setter; a check of its own, so not on its word.
		{ID: "T-4", Role: "dev", By: "hand", State: task.Open, Criteria: []string{"a"}, Check: &donecheck.Spec{Run: "true"}},
		// A review closes on a verdict; another role set its criteria.
		{ID: "T-5", Role: "qa", By: "zmina", State: task.Open, Review: &task.Review{Of: "T-2"}, Criteria: []string{"a"},
			CriteriaBy: "dev"},
		// Dropped: its check after merge never runs.
		{ID: "T-6", Role: "dev", By: "dev", State: task.Dropped, AfterMerge: &task.AfterMerge{By: "dev", Ended: "dropped"}},
	}

	items := []asks.Ask{
		{ID: "A-1", Kind: asks.Decided, Role: "dev", Task: "T-1", State: asks.Open},
		{ID: "A-2", Kind: asks.Decision, Role: "dev", Task: "t-1", State: asks.Answered, ClosedBy: "role dev"},
		{ID: "A-3", Kind: asks.Decision, Role: "dev", Task: "T-1", State: asks.Answered, ClosedBy: "owner"},
		{ID: "A-4", Kind: asks.Decided, Role: "dev", Task: "T-2", State: asks.Open},
		{ID: "A-5", Kind: asks.Decided, Role: "qa", Task: "T-1", State: asks.Open},
		{ID: "A-6", Kind: asks.Check, Role: "dev", Task: "T-4", State: asks.Done, ClosedBy: "role dev#2, entered by dispatcher of crew x"},
	}

	lessons := []lesson.Lesson{
		{ID: "LS-1", Role: "dev", Applies: lesson.Role, State: lesson.New},
		{ID: "LS-2", Role: "dev", Applies: lesson.Every, State: lesson.Merged},
		{ID: "LS-3", Role: "qa", Applies: lesson.Task, State: lesson.New},
	}

	got := map[string]doctor.SelfJudgedPlace{}
	for _, p := range doctor.SelfJudged(c, tasks, items, lessons) {
		got[p.What] = p
	}

	at := func(what string) doctor.SelfJudgedPlace {
		p, ok := got[what]
		require.True(t, ok, "no place %q", what)

		return p
	}

	assert.Equal(t, []string{"T-2"}, at("check after merge the task's own role set (still runs; a pass shows self-set)").Tasks)
	assert.Equal(t, []string{"T-1"}, at("criteria the task's own role wrote").Tasks)
	assert.Equal(t, []string{"T-1"}, at("tasks a role handed itself").Tasks)
	assert.Equal(t, []string{"T-1"}, at("tasks done on the worker's word (no check, no review)").Tasks)
	assert.Equal(t, []string{"A-1 on T-1"}, at("decided items a role recorded on its own task").Items)
	assert.Equal(t, []string{"A-2 on T-1", "A-6 on T-4"}, at("asks a role answered or closed on its own").Items)
	assert.Equal(t, []string{"T-3"}, at("the dispatcher's own tasks (it sets their check; its close is not reviewed)").Tasks)
	assert.Equal(t, []string{"T-4"}, at("criteria set before zmina kept who set them").Tasks)

	reach := at("lessons that reach their filer's own seat")
	assert.Equal(t, []string{"LS-1 by dev"}, reach.Items)
	assert.NotEmpty(t, reach.Guarded)

	answered := at("asks a role answered or closed on its own")
	assert.Equal(t, "asks a role answered or closed on its own: 2 on 2 open tasks (A-2 on T-1, A-6 on T-4)", answered.Detail())
	assert.Equal(t, "criteria the task's own role wrote: 1 open task (T-1)", at("criteria the task's own role wrote").Detail())

	// A crew with nothing in it: every place is said, none stands in.
	var lines []string

	for _, p := range doctor.SelfJudged(c, nil, nil, nil) {
		lines = append(lines, p.Detail())
	}

	assert.Contains(t, lines, "tasks a role handed itself: none now")
	assert.NotContains(t, lines, "criteria set before zmina kept who set them: none now", "said only when some are")
}

// The section is said by the doctor, as warnings at most: it fails nothing.
func TestDoctorSaysTheSelfJudgedPlaces(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err := zm(t, file, "task", "new", "dev", "tidy up")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "")

	var lines []cli.DoctorCheck

	doctorCheck("selfjudged", mustCrew(t, file), func(name, level, format string, args ...any) {
		lines = append(lines, cli.DoctorCheck{Name: name, Level: level})
	})

	require.NotEmpty(t, lines)

	warned := 0

	for _, l := range lines {
		assert.Equal(t, "self-judged", l.Name)
		assert.NotEqual(t, "fail", l.Level)

		if l.Level == "warn" {
			warned++
		}
	}

	assert.Equal(t, 2, warned, "handed itself, and done on its word")
}

// A task file that does not read is in none of the counts: doctor says the counts are partial and names it. A ledger that reads
// whole has no such line.
func TestDoctorSaysTheSelfJudgedCountsArePartial(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "task", "new", "dev", "tidy up")
	require.NoError(t, err)

	partial := func() []string {
		var lines []string

		doctorCheck("selfjudged", mustCrew(t, file), func(name, level, format string, args ...any) {
			if detail := fmt.Sprintf(format, args...); strings.HasPrefix(detail, "counts partial") {
				lines = append(lines, level+" "+detail)
			}
		})

		return lines
	}

	assert.Empty(t, partial())

	damageTask(t, file, "T-5")

	assert.Equal(t, []string{"warn counts partial: 1 file did not read (task T-5.json)"}, partial())
}

// The check a closed task ran is shown with whoever had set it then: a check set, cleared or a role changed after the close says
// nothing of the check that ran. A closure written before zmina kept it reads it from the log, up to the close.
func TestTaskShowKeepsWhoSetTheCheckThatRan(t *testing.T) {
	file, _ := afterMergeCrew(t)

	_, _, err := zm(t, file, "task", "set", "T-1", "--role", "dispatcher")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dispatcher")

	_, _, err = zm(t, file, "task", "set", "T-1", "--check", "true")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "done", "T-1")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "")

	checked := func() string {
		t.Helper()

		shown, _, err := zm(t, file, "task", "show", "T-1")
		require.NoError(t, err)

		for _, line := range strings.Split(shown, "\n") {
			if strings.HasPrefix(line, "checked: ") {
				return line
			}
		}

		t.Fatalf("no checked line in:\n%s", shown)

		return ""
	}

	const self = " · set by the author (dispatcher): self-set"

	assert.True(t, strings.HasSuffix(checked(), self), checked())

	for _, change := range [][]string{{"--check", "false"}, {"--check", "-"}, {"--role", "dev"}} {
		_, _, err = zm(t, file, append([]string{"task", "set", "T-1"}, change...)...)
		require.NoError(t, err, change)
		assert.True(t, strings.HasSuffix(checked(), self), "after %v: %s", change, checked())
	}

	// As an older zmina wrote it: nothing kept on the closure or the task. The owner's checks after the close do not count.
	s := cli.TaskStore(mustCrew(t, file))
	tk, err := s.Get("T-1")
	require.NoError(t, err)

	tk.Role, tk.CheckBy, tk.Closed.CheckBy, tk.Closed.CheckRole = "dispatcher", "", "", ""
	require.NoError(t, s.Put(tk))

	assert.True(t, strings.HasSuffix(checked(), self+", from the log"), checked())

	kept, err := s.Get("T-1")
	require.NoError(t, err)
	assert.Empty(t, kept.Closed.CheckBy, "what the log says is not written back")
}

// A legacy task whose log line could be a note's words says nothing sure of who set its criteria: they are shown as not kept, and
// doctor counts them so, rather than putting them on whoever wrote the note.
func TestALegacyNoteLeavesTheCriteriaSetterUnknown(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err := zm(t, file, "task", "new", "dev", "--criteria", "mine", "old work")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "")

	s := cli.TaskStore(mustCrew(t, file))
	tk, err := s.Get("T-1")
	require.NoError(t, err)

	tk.CriteriaBy = ""
	require.NoError(t, s.Put(tk))

	shown, _, err := zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, shown, "criteria (set by the author (dev): self-set, from the log):\n", "made with them")

	_, _, err = zm(t, file, "task", "set", "T-1", "--note", "reviewed scope, criteria: 1")
	require.NoError(t, err)

	shown, _, err = zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, shown, "criteria (set by nobody known (not kept)):\n")

	c := mustCrew(t, file)
	tasks, _, err := cli.TaskStore(c).ScanFiles()
	require.NoError(t, err)
	taskproof.WithSetByFromLog(c, tasks)

	places := map[string][]string{}
	for _, p := range doctor.SelfJudged(c, tasks, nil, nil) {
		places[p.What] = p.Tasks
	}

	assert.Equal(t, []string{"T-1"}, places["criteria set before zmina kept who set them"])
	assert.Empty(t, places["criteria the task's own role wrote"])
}

// Closing a done task again, to say more, runs nothing: the check that ran is still the one the first close ran, set by whoever
// set it then and judged against the role it was on then, whatever the task's check and role became since. A closure an older
// zmina wrote, with no setter kept, is read from the log up to the close that ran the check, not the later one.
func TestReclosingKeepsWhoSetTheCheckThatRan(t *testing.T) {
	file, _ := afterMergeCrew(t)

	_, _, err := zm(t, file, "task", "set", "T-1", "--role", "dispatcher")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dispatcher")

	_, _, err = zm(t, file, "task", "set", "T-1", "--check", "true")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "done", "T-1")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "")

	checked := func() string {
		t.Helper()

		shown, _, err := zm(t, file, "task", "show", "T-1")
		require.NoError(t, err)

		for _, line := range strings.Split(shown, "\n") {
			if strings.HasPrefix(line, "checked: ") {
				return line
			}
		}

		t.Fatalf("no checked line in:\n%s", shown)

		return ""
	}

	const self = " · set by the author (dispatcher): self-set"

	_, _, err = zm(t, file, "task", "set", "T-1", "--check", "false")
	require.NoError(t, err)
	_, _, err = zm(t, file, "task", "set", "T-1", "--role", "dev")
	require.NoError(t, err)
	_, _, err = zm(t, file, "task", "done", "T-1", "--note", "review received")
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(checked(), self), checked())

	// As an older zmina wrote it, then closed again after the owner set the task's check.
	s := cli.TaskStore(mustCrew(t, file))
	tk, err := s.Get("T-1")
	require.NoError(t, err)

	tk.Role, tk.CheckBy, tk.Closed.CheckBy, tk.Closed.CheckRole = "dispatcher", "", "", ""
	require.NoError(t, s.Put(tk))

	_, _, err = zm(t, file, "task", "set", "T-1", "--check", "true")
	require.NoError(t, err)
	_, _, err = zm(t, file, "task", "done", "T-1", "--note", "said again")
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(checked(), self+", from the log"), checked())
}

// An "on" is free text, the owner's own words too: one that reads "the owner, criteria: 1" or "the owner, check: x" says nothing
// sure of the criteria or the check, and leaves their setter unknown.
func TestAnOnTextLeavesTheSetterUnknown(t *testing.T) {
	tk := task.Task{ID: "T-4", Role: "dev"}
	made := []events.Event{{Event: "task", Task: "T-4", By: "dev", Detail: "new: fix it"}}

	for what, detail := range map[string]string{"criteria": "waiting, on the owner, criteria: 1", "check": "waiting, on the owner, check: x"} {
		assert.Empty(t, taskproof.SetByFromLog(append(made, events.Event{Event: "task", Task: "T-4", By: "hand", Detail: detail}), tk, what,
			time.Time{}), detail)
	}

	file := testCrew(t, "  dev: {}\n")
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err := zm(t, file, "task", "new", "dev", "--criteria", "mine", "old work")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "")

	s := cli.TaskStore(mustCrew(t, file))
	tk, err = s.Get("T-1")
	require.NoError(t, err)

	tk.CriteriaBy = ""
	require.NoError(t, s.Put(tk))

	_, _, err = zm(t, file, "task", "set", "T-1", "waiting", "--on", "the owner, criteria: 1")
	require.NoError(t, err)

	shown, _, err := zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, shown, "criteria (set by nobody known (not kept)):\n")
}

// checkedLine is task show's "checked:" line of T-1.
func checkedLine(t *testing.T, file string) string {
	t.Helper()

	shown, _, err := zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)

	for _, line := range strings.Split(shown, "\n") {
		if strings.HasPrefix(line, "checked: ") {
			return line
		}
	}

	t.Fatalf("no checked line in:\n%s", shown)

	return ""
}

// asLegacy makes T-1 as an older zmina wrote it: no setter kept on the task or its closure.
func asLegacy(t *testing.T, file string, edit func(*task.Task)) {
	t.Helper()

	s := cli.TaskStore(mustCrew(t, file))
	tk, err := s.Get("T-1")
	require.NoError(t, err)

	tk.CheckBy, tk.Closed.CheckBy, tk.Closed.CheckRole = "", "", ""
	if edit != nil {
		edit(&tk)
	}

	require.NoError(t, s.Put(tk))
}

// A task an older zmina closed, that was opened again and closed again on a check its own role set: the setter read from the log is
// the one of the check the last close ran, not the first close's, though the last close's change is logged after its closure.
func TestClosingLegacyReopenUsesLatestRealClose(t *testing.T) {
	file, _ := afterMergeCrew(t)
	t.Setenv("ZMINA_ROLE", "")

	for _, args := range [][]string{{"--role", "dispatcher"}, {"--check", "true"}} {
		_, _, err := zm(t, file, append([]string{"task", "set", "T-1"}, args...)...)
		require.NoError(t, err)
	}

	_, _, err := zm(t, file, "task", "done", "T-1")
	require.NoError(t, err)
	_, _, err = zm(t, file, "task", "set", "T-1", "open")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dispatcher")

	_, _, err = zm(t, file, "task", "set", "T-1", "--check", "echo second")
	require.NoError(t, err)
	_, _, err = zm(t, file, "task", "done", "T-1")
	require.NoError(t, err)

	asLegacy(t, file, nil)

	line := checkedLine(t, file)
	assert.Contains(t, line, "echo second")
	assert.Contains(t, line, "set by the author (dispatcher): self-set, from the log")
}

// A task an older zmina closed once reads the setter of the check it ran from the log.
func TestALegacyTaskClosedOnceReadsItsSetterFromTheLog(t *testing.T) {
	file, _ := afterMergeCrew(t)
	t.Setenv("ZMINA_ROLE", "")

	for _, args := range [][]string{{"--role", "dispatcher"}, {"--check", "true"}} {
		_, _, err := zm(t, file, append([]string{"task", "set", "T-1"}, args...)...)
		require.NoError(t, err)
	}

	t.Setenv("ZMINA_ROLE", "dispatcher")

	_, _, err := zm(t, file, "task", "done", "T-1")
	require.NoError(t, err)

	asLegacy(t, file, nil)
	assert.True(t, strings.HasSuffix(checkedLine(t, file), " · set by the owner, from the log"), checkedLine(t, file))
}

// Where the log says nothing sure of who set the check a legacy close ran, the setter reads unknown, never a guess: a change after
// the setting that may have been one, or a run whose start was not kept.
func TestALegacyCloseWithAnAmbiguousLogReadsUnknown(t *testing.T) {
	const unknown = " · set by nobody known (not kept)"

	t.Run("a note that reads like a check", func(t *testing.T) {
		file, _ := afterMergeCrew(t)
		t.Setenv("ZMINA_ROLE", "")

		for _, args := range [][]string{{"--role", "dispatcher"}, {"--check", "true"}, {"--note", "x, check: y"}} {
			_, _, err := zm(t, file, append([]string{"task", "set", "T-1"}, args...)...)
			require.NoError(t, err)
		}

		t.Setenv("ZMINA_ROLE", "dispatcher")

		_, _, err := zm(t, file, "task", "done", "T-1")
		require.NoError(t, err)

		asLegacy(t, file, nil)
		assert.True(t, strings.HasSuffix(checkedLine(t, file), unknown), checkedLine(t, file))
	})

	t.Run("a run with no start kept", func(t *testing.T) {
		file, _ := afterMergeCrew(t)
		t.Setenv("ZMINA_ROLE", "")

		for _, args := range [][]string{{"--role", "dispatcher"}, {"--check", "true"}} {
			_, _, err := zm(t, file, append([]string{"task", "set", "T-1"}, args...)...)
			require.NoError(t, err)
		}

		t.Setenv("ZMINA_ROLE", "dispatcher")

		_, _, err := zm(t, file, "task", "done", "T-1")
		require.NoError(t, err)

		asLegacy(t, file, func(tk *task.Task) { tk.Closed.Check.At = time.Time{} })
		assert.True(t, strings.HasSuffix(checkedLine(t, file), unknown), checkedLine(t, file))
	})
}
