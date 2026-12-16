package learning_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/learning"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/task"
)

// The round-2 review of zmina learn and its closing check: each TestReview test is one of their reproductions.

func TestReview564LogFailureKeepsSpentBudget(t *testing.T) {
	repo, _ := learnRepo(t)
	now := time.Now()
	path := learnHome(t, "learn:\n  weekly: on\n  repo: "+repo+"\n", map[string][]events.Event{"default": {
		{TS: now.AddDate(0, 0, -40), Event: "up"}, {TS: now.AddDate(0, 0, -1), Event: "panic"},
	}})
	a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: path})
	c, err := crew.Load(path)
	require.NoError(t, err)
	_, err = a.LearnCount(c, learn.Yesterday(now, c.Location()), now)
	require.NoError(t, err)
	eventPath := c.Layout().Events()
	calls := 0
	*learning.LearnSeat = func(string) lesson.Seat {
		return func(_ context.Context, _, _, _ string, budget float64) ([]byte, error) {
			calls++
			t.Logf("model invocation %d budget %.2f", calls, budget)
			if calls == 1 {
				require.NoError(t, os.Remove(eventPath))
				require.NoError(t, os.Mkdir(eventPath, 0700))
			}
			return []byte(`{"total_cost_usd":4,"is_error":true,"result":"failed after spending its budget"}`), nil
		}
	}
	t.Cleanup(func() { *learning.LearnSeat = nil })
	require.Error(t, a.LearnPass(context.Background(), false, false))
	assert.InDelta(t, 4.0, learn.LoadState(c).Reserved, 0.001, "the cost the log did not take is held")
	_ = a.LearnPass(context.Background(), false, false)
	assert.Equal(t, 1, calls, "failure to persist cost must not allow a second full-budget model call")

	// The log is writable again: the next pass writes the held cost first, and the week has nothing left to give.
	require.NoError(t, os.Remove(eventPath))
	_ = a.LearnPass(context.Background(), false, false)
	assert.Equal(t, 1, calls)
	assert.InDelta(t, 4.0, learnSpent(t, c, now), 0.001)
	assert.Zero(t, learn.LoadState(c).Reserved)
}

// learnSpent is the week's spend, read without an error.
func learnSpent(t *testing.T, c *crew.Crew, now time.Time) float64 {
	t.Helper()

	spent, err := learn.WeekSpend(c, now)
	require.NoError(t, err)

	return spent
}

func TestReview564PickRestartDoesNotDuplicate(t *testing.T) {
	path := learnHome(t, "learn: on\nroutes:\n  - project: {zmina: dispatcher}\n", nil)
	c, err := crew.Load(path)
	require.NoError(t, err)
	now := time.Now()
	q, err := cli.AskStore(c).Add(asks.Ask{Kind: asks.Decision, Text: "Pick", Rec: "nothing"}, now)
	require.NoError(t, err)
	_, err = cli.AskStore(c).Close(q.ID, asks.Answered, "C-1", now)
	require.NoError(t, err)
	st := learn.State{Open: &learn.Open{Ask: q.ID, Day: "2026-11-30", Candidates: []learn.Candidate{{ID: "C-1", Signal: "stuck", Title: "Fix"}}}}
	require.NoError(t, learn.SaveState(c, st))
	a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: path})
	a.LearnAnswered(c, &st, now)
	require.Nil(t, st.Open, "first try creates task")
	first, err := cli.TaskStore(c).Highest()
	require.NoError(t, err)
	require.Equal(t, 1, first)
	// A process dies or its learn state save fails after task creation, before Open.After/Open completion is saved.
	restarted := learn.LoadState(c)
	require.NotNil(t, restarted.Open)
	a.LearnAnswered(c, &restarted, now.Add(time.Minute))
	highest, err := cli.TaskStore(c).Highest()
	require.NoError(t, err)
	assert.Equal(t, first, highest, "the same answered owner pick must not create another task after restart")
}

func TestReview564UnknownVersionsAreNotVerifiedCoverage(t *testing.T) {
	repo, git := learnRepo(t)
	fork := git("rev-parse", "HEAD")
	git("checkout", "-q", "-b", "zmina/t-1")
	git("commit", "-q", "--allow-empty", "-m", "the fix")
	fix := git("rev-parse", "HEAD")
	git("checkout", "-q", "main")
	git("merge", "-q", "--ff-only", "zmina/t-1")
	path := learnHome(t, "learn: on\n", nil)
	c, err := crew.Load(path)
	require.NoError(t, err)
	now := time.Now()
	last := learn.Yesterday(now, c.Location())
	ship := learn.AddDays(last, -20)
	rows := []learn.Row{{Day: ship, Crew: "default", Version: "v0.1.0-1-g" + fix[:9]}}
	for _, d := range learn.Days(learn.AddDays(ship, 1), last) {
		// A catch-up row keeps no version: the program that ran its events is explicitly unknown.
		rows = append(rows, learn.Row{Day: d, Crew: "default"})
	}
	_, err = learn.StoreOf(c).Add(rows, learn.AddDays(last, 1))
	require.NoError(t, err)
	tk, err := cli.TaskStore(c).Add(task.Task{Role: "dispatcher", State: task.Done, Repo: repo, Branch: "zmina/t-1", Base: "main", Fork: fork}, now)
	require.NoError(t, err)
	st := learn.State{Picks: []learn.Pick{{ID: "2026-11-01 C-1", Signal: "stuck", Base: 4, Task: tk.ID, Crews: []string{"default"}}}}
	a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: path})
	a.LearnFollow(c, &st, now)
	require.Equal(t, fix, st.Picks[0].Commit)
	require.Equal(t, learn.AddDays(ship, 1), st.Picks[0].From)
	assert.NotEqual(t, learn.Helped, st.Picks[0].Verdict, "a window with no known deployed version on any day cannot establish helped")
}

func TestReview564NewPassDoesNotAbandonOpenChoice(t *testing.T) {
	repo, _ := learnRepo(t)
	now := time.Now()
	path := learnHome(t, "learn:\n  weekly: on\n  repo: "+repo+"\n", map[string][]events.Event{"default": {
		{TS: now.AddDate(0, 0, -40), Event: "up"}, {TS: now.AddDate(0, 0, -1), Event: "panic"},
	}})
	c, err := crew.Load(path)
	require.NoError(t, err)
	q, err := cli.AskStore(c).Add(asks.Ask{Kind: asks.Decision, Text: "Pick the earlier candidate", Rec: "nothing"}, now.Add(-3*24*time.Hour))
	require.NoError(t, err)
	st := learn.State{Passed: learn.Monday(now.AddDate(0, 0, -7), c.Location()), Open: &learn.Open{Ask: q.ID, Day: learn.AddDays(learn.Yesterday(now, c.Location()), -3),
		Candidates: []learn.Candidate{{ID: "C-1", Signal: "stuck", Title: "Earlier fix"}}, Base: map[string]float64{"stuck": 4}, Crews: []string{"default"}}}
	require.NoError(t, learn.SaveState(c, st))
	*learning.LearnSeat = func(string) lesson.Seat {
		return func(context.Context, string, string, string, float64) ([]byte, error) {
			return []byte(`{"total_cost_usd":1,"structured_output":{"candidates":[{"signal":"panic","title":"New fix","evidence":"e","cause":"c","change":"x","forecast":"f","risk":"r"}]}}`), nil
		}
	}
	t.Cleanup(func() { *learning.LearnSeat = nil })
	a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: path})
	_ = a.LearnPass(context.Background(), false, true)
	st = learn.LoadState(c)
	old, err := cli.AskStore(c).Get(q.ID)
	require.NoError(t, err)
	tracked := st.Open != nil && st.Open.Ask == q.ID
	assert.True(t, tracked || !old.Open(), "a still-open question must remain tracked or be explicitly superseded")
	if old.Open() {
		_, err = cli.AskStore(c).Close(q.ID, asks.Answered, "C-1", now)
		require.NoError(t, err)
		a.LearnAnswered(c, &st, now)
		assert.Len(t, st.Picks, 1, "the owner's answer to the earlier still-open question must not be silently ignored")
	}
}

func TestReview564OwnTaskCanReachObservation(t *testing.T) {
	repo, git := learnRepo(t)
	path := learnHome(t, "learn:\n  repo: "+repo+"\nroutes:\n  - project: {zmina: dispatcher}\n", nil)
	c, err := crew.Load(path)
	require.NoError(t, err)
	now := time.Now()
	q, err := cli.AskStore(c).Add(asks.Ask{Kind: asks.Decision, Text: "Pick", Rec: "nothing"}, now)
	require.NoError(t, err)
	_, err = cli.AskStore(c).Close(q.ID, asks.Answered, "C-1", now)
	require.NoError(t, err)
	st := learn.State{Open: &learn.Open{Ask: q.ID, Day: learn.AddDays(learn.Yesterday(now, c.Location()), -30),
		Candidates: []learn.Candidate{{ID: "C-1", Signal: "stuck", Title: "Fix"}}, Base: map[string]float64{"stuck": 4}, Crews: []string{"default"}}}
	a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: path})
	a.LearnAnswered(c, &st, now.AddDate(0, 0, -25))
	require.Len(t, st.Picks, 1)
	tk, err := cli.TaskStore(c).Get(st.Picks[0].Task)
	require.NoError(t, err)
	t.Logf("generated task: id=%s repo=%q branch=%q worktree=%q", tk.ID, tk.Repo, tk.Branch, tk.Worktree)
	branch := tk.Branch
	if branch == "" {
		branch = "zmina/t-1"
		git("checkout", "-q", "-b", branch)
	}
	workdir := repo
	if tk.Worktree != "" {
		workdir = tk.Worktree
	}
	git("-C", workdir, "commit", "-q", "--allow-empty", "-m", "the candidate fix")
	fix := git("-C", workdir, "rev-parse", "HEAD")
	git("checkout", "-q", "main")
	git("merge", "-q", "--ff-only", branch)
	tk.State = task.Done
	tk.Updated = now.AddDate(0, 0, -25)
	require.NoError(t, cli.TaskStore(c).Put(tk))
	last := learn.Yesterday(now, c.Location())
	ship := learn.AddDays(last, -20)
	var rows []learn.Row
	for _, day := range learn.Days(ship, last) {
		rows = append(rows, learn.Row{Day: day, Crew: "default", Version: "v0.1.0-1-g" + fix[:9]})
	}
	_, err = learn.StoreOf(c).Add(rows, learn.AddDays(last, 1))
	require.NoError(t, err)
	a.LearnFollow(c, &st, now)
	assert.NotEmpty(t, st.Picks[0].From, "the loop's own task is done, its fix is merged and counted, but observation must start")
	assert.NotEmpty(t, st.Picks[0].Commit, "the loop must bind the deployed candidate it created")
}

func TestReview575BudgetSurvivesHistoryLoss(t *testing.T) {
	for _, mode := range []string{"rotation", "rotation-default", "truncation"} {
		t.Run(mode, func(t *testing.T) {
			repo, _ := learnRepo(t)
			now := time.Now()
			path := learnHome(t, "learn:\n  weekly: on\n  repo: "+repo+"\n", map[string][]events.Event{"default": {
				{TS: now.AddDate(0, 0, -40), Event: "up"}, {TS: now.AddDate(0, 0, -1), Event: "panic"},
			}})
			c, err := crew.Load(path)
			require.NoError(t, err)
			a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: path})
			_, err = a.LearnCount(c, learn.Yesterday(now, c.Location()), now)
			require.NoError(t, err)
			calls := 0
			*learning.LearnSeat = func(string) lesson.Seat {
				return func(_ context.Context, _, _, _ string, budget float64) ([]byte, error) {
					calls++
					t.Logf("model invocation %d budget %.2f", calls, budget)
					return []byte(`{"total_cost_usd":4,"is_error":true,"result":"failed after full budget"}`), nil
				}
			}
			t.Cleanup(func() { *learning.LearnSeat = nil })
			require.Error(t, a.LearnPass(context.Background(), false, false))
			require.Equal(t, 1, calls)
			require.InDelta(t, 4.0, learnSpent(t, c, now), 0.001)
			if mode == "truncation" {
				require.NoError(t, os.WriteFile(c.Layout().Events(), nil, 0600))
			} else {
				oldSize, oldGenerations := events.MaxSize, events.Generations
				if mode != "rotation-default" {
					events.MaxSize, events.Generations = 256, 1
				}
				t.Cleanup(func() { events.MaxSize, events.Generations = oldSize, oldGenerations })
				log := events.Log{Path: c.Layout().Events()}
				n, size := 8, 600
				if mode == "rotation-default" {
					n, size = 280, 256<<10
				}
				for i := 0; i < n; i++ {
					require.NoError(t, log.Add(events.Event{Event: "up", Detail: strings.Repeat("x", size)}))
				}
				t.Logf("rotation constants MaxSize=%d Generations=%d", events.MaxSize, events.Generations)
			}
			t.Logf("spend after %s %.2f, state reserved %.2f", mode, learnSpent(t, c, now), learn.LoadState(c).Reserved)
			_ = a.LearnPass(context.Background(), false, false)
			assert.Equal(t, 1, calls, "weekly cap must survive normal history rotation or truncation")
		})
	}
}

func TestReview575WorktreeFailureIsRetried(t *testing.T) {
	repo, _ := learnRepo(t)
	blocked := filepath.Join(repo, ".git", "worktrees")
	require.NoError(t, os.WriteFile(blocked, []byte("temporary IO obstruction"), 0600))
	path := learnHome(t, "learn:\n  repo: "+repo+"\nroutes:\n  - project: {zmina: dispatcher}\n", nil)
	c, err := crew.Load(path)
	require.NoError(t, err)
	now := time.Now()
	q, err := cli.AskStore(c).Add(asks.Ask{Kind: asks.Decision, Text: "Pick", Rec: "nothing"}, now)
	require.NoError(t, err)
	_, err = cli.AskStore(c).Close(q.ID, asks.Answered, "C-1", now)
	require.NoError(t, err)
	st := learn.State{Open: &learn.Open{Ask: q.ID, Day: "2026-11-30", Candidates: []learn.Candidate{{ID: "C-1", Signal: "stuck", Title: "Fix"}}}}
	require.NoError(t, learn.SaveState(c, st))
	a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: path})
	a.LearnAnswered(c, &st, now)
	require.NotNil(t, st.Open, "failed worktree keeps question for retry")
	tk, err := cli.TaskStore(c).Get("T-1")
	require.NoError(t, err)
	require.Equal(t, task.Dropped, tk.State)
	t.Logf("first task %s %s: %s", tk.ID, tk.State, tk.Note)
	require.NoError(t, os.Remove(blocked))
	restarted := learn.LoadState(c)
	require.NotNil(t, restarted.Open)
	require.NotNil(t, restarted.Open.After)
	a.LearnAnswered(c, &restarted, now.Add(time.Minute))
	if assert.Len(t, restarted.Picks, 1) {
		picked, err := cli.TaskStore(c).Get(restarted.Picks[0].Task)
		require.NoError(t, err)
		t.Logf("recovered pick task %s %s worktree %s", picked.ID, picked.State, picked.Worktree)
		assert.NotEqual(t, task.Dropped, picked.State, "retry must recover a usable task rather than certify failed worktree creation")
		_, err = os.Stat(picked.Worktree)
		assert.NoError(t, err, "picked task must have its worktree")
	}
}

// A pick whose task keeps being dropped is tried again once at once, then a day after the last try: never a dropped
// task each beat.
func TestLearnDroppedTaskIsRetriedADayLater(t *testing.T) {
	repo, _ := learnRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".git", "worktrees"), []byte("in the way"), 0o600))
	path := learnHome(t, "learn:\n  repo: "+repo+"\nroutes:\n  - project: {zmina: dispatcher}\n", nil)
	c, err := crew.Load(path)
	require.NoError(t, err)

	now := time.Now()
	q, err := cli.AskStore(c).Add(asks.Ask{Kind: asks.Decision, Text: "Pick", Rec: "nothing"}, now)
	require.NoError(t, err)
	_, err = cli.AskStore(c).Close(q.ID, asks.Answered, "C-1", now)
	require.NoError(t, err)

	st := learn.State{Open: &learn.Open{Ask: q.ID, Day: "2026-11-30", Candidates: []learn.Candidate{{ID: "C-1", Signal: "stuck", Title: "Fix"}}}}
	a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: path})

	for range 3 {
		require.NotNil(t, st.Open, "a dropped task is not the pick's")
		a.LearnAnswered(c, &st, now)
	}

	highest, err := cli.TaskStore(c).Highest()
	require.NoError(t, err)
	assert.Equal(t, 2, highest, "the second dropped try waits a day")
	require.NotNil(t, st.Open)
	assert.Contains(t, st.Open.Failed, "T-2 was dropped")

	a.LearnAnswered(c, &st, now.Add(learn.TaskRetry+time.Minute))

	highest, err = cli.TaskStore(c).Highest()
	require.NoError(t, err)
	assert.Equal(t, 3, highest)
	assert.NotNil(t, st.Open, "still dropped: the pick is not consumed")
}

// A learn state that does not read starts no pass, and the beat does not write an empty one over it: it holds the
// week's spend.
func TestLearnStateThatDoesNotReadStartsNoPass(t *testing.T) {
	repo, _ := learnRepo(t)
	now := time.Now()
	path := learnHome(t, "learn:\n  weekly: on\n  repo: "+repo+"\n", map[string][]events.Event{"default": {
		{TS: now.AddDate(0, 0, -40), Event: "up"}, {TS: now.AddDate(0, 0, -1), Event: "panic"},
	}})
	c, err := crew.Load(path)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(learn.Dir(c), 0o700))

	state := filepath.Join(learn.Dir(c), "state.json")
	require.NoError(t, os.WriteFile(state, []byte(`{"week": "`), 0o600))

	calls := 0
	*learning.LearnSeat = func(string) lesson.Seat {
		return func(context.Context, string, string, string, float64) ([]byte, error) {
			calls++

			return []byte(`{"total_cost_usd":1}`), nil
		}
	}
	t.Cleanup(func() { *learning.LearnSeat = nil })

	a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: path})
	require.ErrorContains(t, a.LearnPass(context.Background(), false, false), "does not read")
	a.LearnBeat(now)

	assert.Zero(t, calls)
	raw, err := os.ReadFile(state)
	require.NoError(t, err)
	assert.Equal(t, `{"week": "`, string(raw), "the beat left it as it was")
	assert.True(t, strings.Contains(learnDoctorText(c), "state.json"), "doctor names it")
}

func learnDoctorText(c *crew.Crew) string {
	var out []string
	for _, row := range learn.Doctor(c) {
		out = append(out, row[0]+" "+row[1])
	}

	return strings.Join(out, "\n")
}
