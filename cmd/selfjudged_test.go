package cmd

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/task"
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

	evs, err := eventLog(mustCrew(t, file)).Read(events.Filter{Task: "T-1"})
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
	s := taskStore(mustCrew(t, file))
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

	made := []events.Event{ev("lead", "new: fix it")}
	assert.Equal(t, "lead", setByFromLog(made, tk, "criteria"), "made with them")
	assert.Equal(t, "lead", setByFromLog(made, tk, "check"))

	later := append(made, ev("dev", "note: half way, criteria: 2"), ev("hand", "check: make test"),
		ev("dev", "note: on the check: it is slow"), events.Event{Event: "task", Task: "T-5", By: "qa", Detail: "criteria: 1"})
	assert.Equal(t, "dev", setByFromLog(later, tk, "criteria"))
	assert.Equal(t, "hand", setByFromLog(later, tk, "check"), "a note that names a check is no change of it")

	assert.Empty(t, setByFromLog(nil, tk, "criteria"))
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

	got := map[string]selfJudgedPlace{}
	for _, p := range selfJudged(c, tasks, items, lessons) {
		got[p.what] = p
	}

	at := func(what string) selfJudgedPlace {
		p, ok := got[what]
		require.True(t, ok, "no place %q", what)

		return p
	}

	assert.Equal(t, []string{"T-2"}, at("check after merge the task's own role set (still runs; a pass shows self-set)").tasks)
	assert.Equal(t, []string{"T-1"}, at("criteria the task's own role wrote").tasks)
	assert.Equal(t, []string{"T-1"}, at("tasks a role handed itself").tasks)
	assert.Equal(t, []string{"T-1"}, at("tasks done on the worker's word (no check, no review)").tasks)
	assert.Equal(t, []string{"A-1 on T-1"}, at("decided items a role recorded on its own task").items)
	assert.Equal(t, []string{"A-2 on T-1", "A-6 on T-4"}, at("asks a role answered or closed on its own").items)
	assert.Equal(t, []string{"T-3"}, at("the dispatcher's own tasks (it sets their check; its close is not reviewed)").tasks)
	assert.Equal(t, []string{"T-4"}, at("criteria set before zmina kept who set them").tasks)

	reach := at("lessons that reach their filer's own seat")
	assert.Equal(t, []string{"LS-1 by dev"}, reach.items)
	assert.NotEmpty(t, reach.guarded)

	answered := at("asks a role answered or closed on its own")
	assert.Equal(t, "asks a role answered or closed on its own: 2 on 2 open tasks (A-2 on T-1, A-6 on T-4)", answered.detail())
	assert.Equal(t, "criteria the task's own role wrote: 1 open task (T-1)", at("criteria the task's own role wrote").detail())

	// A crew with nothing in it: every place is said, none stands in.
	var lines []string

	for _, p := range selfJudged(c, nil, nil, nil) {
		lines = append(lines, p.detail())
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

	var lines []check

	checkSelfJudged(mustCrew(t, file), func(name, level, format string, args ...any) {
		lines = append(lines, check{Name: name, Level: level})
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
