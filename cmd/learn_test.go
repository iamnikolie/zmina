package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/doc"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/usage"
)

// learnHome makes two crews under a fresh ~/.zmina, default and acme, with their event logs; body is added to the
// default crew's file. It returns the default crew's path.
func learnHome(t *testing.T, body string, evs map[string][]events.Event) string {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZMINA_CREW", "")
	t.Setenv("ZMINA_ROLE", "")

	paths := map[string]string{
		"default": filepath.Join(home, ".zmina", "crew.yaml"),
		"acme":    filepath.Join(home, ".zmina", "acme", "crew.yaml"),
	}

	for key, path := range paths {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))

		text := "name: " + key + "\ndir: " + t.TempDir() + "\ntimezone: Europe/Warsaw\nroles:\n  dispatcher:\n"
		if key == "default" {
			text += body
		}

		require.NoError(t, os.WriteFile(path, []byte(text), 0o600))

		log := events.Log{Path: filepath.Join(filepath.Dir(path), "events.jsonl")}
		for _, e := range evs[key] {
			require.NoError(t, log.Add(e))
		}
	}

	return paths["default"]
}

func TestLearnBeatCountsEveryCrewOnceADay(t *testing.T) {
	waw, err := time.LoadLocation("Europe/Warsaw")
	require.NoError(t, err)

	at := func(day, hour int) time.Time { return time.Date(2026, 11, day, hour, 0, 0, 0, waw) }

	path := learnHome(t, "learn: on\n", map[string][]events.Event{
		"default": {
			{TS: at(1, 12), Role: "dev", Event: "up"}, // the log's first day: not counted
			{TS: at(2, 9), Role: "dev", Event: "stuck"},
			{TS: at(3, 9), Role: "dev", Event: "task", Detail: "done"},
		},
		"acme": {
			{TS: at(1, 12), Role: "ops", Event: "up"},
			{TS: at(3, 23), Role: "ops", Event: "renoted"},
		},
	})

	a := &app{out: io.Discard, err: io.Discard, crew: path}
	dir := filepath.Dir(path)

	a.learnBeat(at(4, 0).Add(30 * time.Minute))

	rows, err := learn.Store{Path: filepath.Join(dir, "learn", "counts.jsonl")}.Load()
	require.NoError(t, err)
	require.Len(t, rows, 4, "two crews, 2 and 3 November each")

	byKey := map[string]learn.Row{}
	for _, r := range rows {
		byKey[r.Crew+" "+r.Day] = r
	}

	assert.Equal(t, 1, byKey["default 2026-11-02"].Total("stuck"))
	assert.Equal(t, 1, byKey["default 2026-11-03"].Den[learn.DenTasks])
	assert.Equal(t, 1, byKey["acme 2026-11-03"].Total("renoted"))
	assert.Equal(t, version, byKey["acme 2026-11-03"].Version, "yesterday carries the zmina that counted it")
	assert.Empty(t, byKey["acme 2026-11-02"].Version, "an earlier day counted from the log has none")

	// Again the same day: nothing more; the next day adds one day a crew.
	a.learnBeat(at(4, 9))
	a.learnBeat(at(5, 1))

	rows, err = learn.Store{Path: filepath.Join(dir, "learn", "counts.jsonl")}.Load()
	require.NoError(t, err)
	assert.Len(t, rows, 6)

	evs, err := (&events.Log{Path: filepath.Join(dir, "events.jsonl")}).Read(events.Filter{})
	require.NoError(t, err)

	counted := 0
	for _, e := range evs {
		if e.Event == "learn-counted" {
			counted++
		}
	}

	assert.Equal(t, 2, counted, "one event a day counted")
}

func TestLearnBeatIsOffByDefault(t *testing.T) {
	path := learnHome(t, "", map[string][]events.Event{
		"default": {{TS: time.Now().AddDate(0, 0, -3), Event: "stuck"}, {TS: time.Now().AddDate(0, 0, -2), Event: "stuck"}},
	})

	a := &app{out: io.Discard, err: io.Discard, crew: path}
	a.learnBeat(time.Now())

	_, err := os.Stat(filepath.Join(filepath.Dir(path), "learn"))
	assert.ErrorIs(t, err, os.ErrNotExist, "no learn key, nothing counted, nothing written")
}

func TestLearnCountsTable(t *testing.T) {
	now := time.Now()
	day := func(back int) time.Time { return now.AddDate(0, 0, -back) }

	evs := []events.Event{{TS: day(40), Event: "up"}}
	for back := 9; back >= 1; back-- {
		evs = append(evs, events.Event{TS: day(back), Role: "dispatcher", Event: "renoted"})
	}

	path := learnHome(t, "", map[string][]events.Event{
		"default": evs,
		"acme":    {{TS: day(30), Event: "up"}, {TS: day(2), Role: "ops", Event: "panic", Detail: "tick: boom"}},
	})

	var out bytes.Buffer

	root := NewRoot(&out, io.Discard)
	root.SetArgs([]string{"--crew", path, "learn", "counts", "--weeks", "2"})
	require.NoError(t, root.Execute())

	text := out.String()
	assert.Contains(t, text, "SIGNAL")
	assert.Regexp(t, `renoted\s+2\s+7\s+0\.5\s+3\s+ROSE`, text)
	assert.Regexp(t, `panic\s+0\s+1\s+-\s+1\s+ROSE`, text)
	assert.Contains(t, text, "crews counted: acme, default")
	assert.Contains(t, text, "rose: panic 1 in the last 7 days (need 1), in acme 1; roles ops 1")
	assert.NotContains(t, text, "boom", "a count says no detail")

	// What a peer answers: rows of numbers, no detail.
	out.Reset()

	root = NewRoot(&out, io.Discard)
	root.SetArgs([]string{"--crew", path, "learn", "counts", "--cells", "--weeks", "1"})
	require.NoError(t, root.Execute())

	var cells learn.Cells
	require.NoError(t, json.Unmarshal(out.Bytes(), &cells))
	assert.NotEmpty(t, cells.Rows)
	assert.False(t, strings.Contains(out.String(), "boom"))
}

func TestLearnPassAsksAndAPickIsTold(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "start"}} {
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=alex", "-c", "user.email=alex@example.com"}, args...)...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
	}

	now := time.Now()
	evs := []events.Event{{TS: now.AddDate(0, 0, -40), Event: "up"}}

	for back := 6; back >= 1; back-- {
		evs = append(evs, events.Event{TS: now.AddDate(0, 0, -back), Role: "dev", Event: "stuck", Task: "T-1",
			Detail: "dev: busy for 91 min on T-1"})
	}

	evs = append(evs, events.Event{TS: now.AddDate(0, 0, -2), Role: "dev", Event: "stuck", Detail: "token ghp_" + strings.Repeat("a1B2", 9)})

	path := learnHome(t, "learn:\n  weekly: on\n  repo: "+repo+"\n", map[string][]events.Event{"default": evs})

	var prompt string

	learnSeat = func(string) lesson.Seat {
		return func(_ context.Context, dir, p, schema string, budget float64) ([]byte, error) {
			prompt = p
			assert.FileExists(t, filepath.Join(dir, ".git"), "the seat reads a worktree of the repo")
			assert.InDelta(t, 4.0, budget, 0.001)

			return []byte(`{"total_cost_usd":0.75,"structured_output":{"candidates":[` +
				`{"signal":"stuck","title":"Wake a busy role sooner","evidence":"7 in a week, acme","cause":"c",` +
				`"change":"internal/shift/tick.go: stuck","forecast":"at most 2 a week","risk":"r"},` +
				`{"signal":"panic","title":"not risen","evidence":"e","cause":"c","change":"x","forecast":"f","risk":"r"}]}}`), nil
		}
	}
	t.Cleanup(func() { learnSeat = nil })

	var out bytes.Buffer

	root := NewRoot(&out, io.Discard)
	root.SetArgs([]string{"--crew", path, "learn", "pass"})
	require.NoError(t, root.Execute())
	assert.Contains(t, out.String(), "1 rose, 1 candidates: zmina-learn revision 1, asked A-")

	assert.Contains(t, prompt, "busy for 91 min")
	assert.NotContains(t, prompt, "ghp_", "an example with a secret is dropped whole")

	c, err := crew.Load(path)
	require.NoError(t, err)

	rev, err := doc.Store{Dir: c.Layout().Docs()}.Head(learn.Doc)
	require.NoError(t, err)
	assert.Contains(t, rev.Body, "## C-1 · Wake a busy role sooner")
	assert.NotContains(t, rev.Body, "not risen", "a candidate of a signal that did not rise is dropped")

	st := learn.LoadState(c)
	require.NotNil(t, st.Open)
	assert.Equal(t, 7, st.Snoozed["stuck"], "the rise is reported: it sleeps until it gets worse")
	assert.Equal(t, learn.Monday(now, c.Location()), st.Passed)

	ask, err := askStore(c).Get(st.Open.Ask)
	require.NoError(t, err)
	assert.Equal(t, []string{"C-1: Wake a busy role sooner", "nothing"}, ask.Options)
	assert.Equal(t, "nothing", ask.Rec, "a question left to lapse starts nothing")
	assert.Equal(t, asks.Look, ask.Class)

	assert.InDelta(t, 0.75, learnSpent(t, c, now), 0.001)

	// The week's pass ran: the ticker starts no other this week.
	assert.False(t, learn.PassDue(c, st, now))

	// The owner picks C-1. No route gives project zmina a seat: the dispatcher is told the candidate.
	_, err = askStore(c).Close(st.Open.Ask, asks.Answered, "C-1", now)
	require.NoError(t, err)

	a := &app{out: io.Discard, err: io.Discard, crew: path}
	a.learnBeat(now)

	st = learn.LoadState(c)
	assert.Nil(t, st.Open)
	require.Len(t, st.Picks, 1)
	assert.Equal(t, "stuck", st.Picks[0].Signal)
	assert.Empty(t, st.Picks[0].Task)
	require.Len(t, st.Past, 1)
	assert.Equal(t, "picked", st.Past[0].Answered)

	logged, err := (&events.Log{Path: filepath.Join(filepath.Dir(path), "events.jsonl")}).Read(events.Filter{})
	require.NoError(t, err)
	assert.True(t, slices.ContainsFunc(logged, func(e events.Event) bool {
		return e.Event == "noted" && e.Role == "dispatcher" && strings.Contains(e.Detail, "learn: the owner picked C-1")
	}), "the dispatcher is told the pick")
	assert.True(t, slices.ContainsFunc(logged, func(e events.Event) bool {
		return e.Event == "learn-picked" && strings.HasSuffix(e.Detail, ": C-1, task not made, the dispatcher told")
	}))
}

func TestLearnPassDue(t *testing.T) {
	path := learnHome(t, "learn:\n  weekly: on\n  at: \"07:00\"\n", nil)
	c, err := crew.Load(path)
	require.NoError(t, err)

	loc := c.Location()
	monday := time.Date(2026, 11, 30, 6, 59, 0, 0, loc)

	assert.False(t, learn.PassDue(c, learn.State{}, monday), "before its time")
	assert.True(t, learn.PassDue(c, learn.State{}, monday.Add(time.Minute)))
	assert.True(t, learn.PassDue(c, learn.State{}, monday.AddDate(0, 0, 2)), "later in a week that had none")
	assert.False(t, learn.PassDue(c, learn.State{Passed: "2026-11-30"}, monday.AddDate(0, 0, 2)))
	assert.False(t, learn.PassDue(c, learn.State{Running: monday}, monday.Add(time.Minute)), "one is going")

	c.Learn.Weekly = false
	assert.False(t, learn.PassDue(c, learn.State{}, monday.Add(time.Hour)), "learn: on alone runs no model")
}

func TestUsageSaysLearnApartFromLessons(t *testing.T) {
	var out bytes.Buffer

	printLessons(&out, []usage.Lesson{{Crew: "default", Cost: 2}, {Crew: "default", Cost: 1.5, Kind: "learn"}})
	assert.Contains(t, out.String(), "Lessons triage $2.00: default $2.00 (once).")
	assert.Contains(t, out.String(), "zmina learn $1.50: default $1.50 (once).")
}

func TestLearnFollowGivesAPickItsVerdict(t *testing.T) {
	path := learnHome(t, "learn: on\n", nil)
	c, err := crew.Load(path)
	require.NoError(t, err)

	now := time.Now()
	last := learn.Yesterday(now, c.Location())
	from := learn.AddDays(last, -20)

	var rows []learn.Row
	for _, d := range learn.Days(from, last) {
		rows = append(rows, learn.Row{Day: d, Crew: "default"})
	}

	_, err = learn.StoreOf(c).Add(rows, learn.AddDays(last, 1))
	require.NoError(t, err)

	st := learn.State{Picks: []learn.Pick{
		{ID: "2026-11-01 C-1", Signal: "stuck", Base: 4, From: from},
		{ID: "2026-11-01 C-2", Signal: "renoted", Base: 0.5, From: from},
	}}

	a := &app{out: io.Discard, err: io.Discard, crew: path}
	a.learnFollow(c, &st, now)

	assert.Equal(t, learn.Helped, st.Picks[0].Verdict, "none in two weeks where eight were the rate")
	assert.Contains(t, st.Picks[0].Line, "2026-11-01 C-1 (stuck): helped")
	assert.Empty(t, st.Picks[1].Verdict, "a rare signal's window is eight weeks: not over")
	assert.Equal(t, []string{st.Picks[0].Line, "2026-11-01 C-2 (renoted): shipped " + from + ", its window is not over"}, learn.Checked(st))
}

// learnRepo makes a git repository with a first commit on main; git runs in it and says its output.
func learnRepo(t *testing.T) (string, func(args ...string) string) {
	t.Helper()

	repo := t.TempDir()
	git := func(args ...string) string {
		c := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=alex", "-c", "user.email=alex@example.com"}, args...)...)
		b, err := c.CombinedOutput()
		require.NoError(t, err, string(b))

		return strings.TrimSpace(string(b))
	}

	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "start")

	return repo, git
}

func TestLearnPassesDoNotOverlapAndHoldTheBudget(t *testing.T) {
	repo, _ := learnRepo(t)
	now := time.Now()
	path := learnHome(t, "learn:\n  weekly: on\n  repo: "+repo+"\n", map[string][]events.Event{"default": {
		{TS: now.AddDate(0, 0, -40), Event: "up"}, {TS: now.AddDate(0, 0, -1), Event: "panic"},
	}})
	a := &app{out: io.Discard, err: io.Discard, crew: path}
	c, err := crew.Load(path)
	require.NoError(t, err)

	calls := 0
	learnSeat = func(string) lesson.Seat {
		return func(_ context.Context, _, _, _ string, budget float64) ([]byte, error) {
			calls++
			assert.InDelta(t, 4.0, budget, 0.001)

			if calls == 1 {
				require.NoError(t, a.learnPass(context.Background(), false, true), "a scheduled pass while one runs is quiet")
				require.ErrorContains(t, a.learnPass(context.Background(), false, false), "a pass is going")
			}

			return []byte(`{"total_cost_usd":4,"structured_output":{"candidates":[]}}`), nil
		}
	}
	t.Cleanup(func() { learnSeat = nil })

	require.NoError(t, a.learnPass(context.Background(), false, true))
	assert.Equal(t, 1, calls, "no second model run while one is going")
	assert.InDelta(t, 4.0, learnSpent(t, c, now), 0.001)

	st := learn.LoadState(c)
	assert.True(t, st.Running.IsZero())
	assert.Zero(t, st.Reserved)
}

func TestLearnPassCountsOneThatNeverCameBackAtItsBudget(t *testing.T) {
	repo, _ := learnRepo(t)
	now := time.Now()
	path := learnHome(t, "learn:\n  weekly: on\n  repo: "+repo+"\n", map[string][]events.Event{"default": {
		{TS: now.AddDate(0, 0, -40), Event: "up"}, {TS: now.AddDate(0, 0, -1), Event: "panic"},
	}})
	a := &app{out: io.Discard, err: io.Discard, crew: path}
	c, err := crew.Load(path)
	require.NoError(t, err)

	require.NoError(t, learn.SaveState(c, learn.State{Running: now.Add(-2 * learn.RunStale), Reserved: 4}))

	learnSeat = func(string) lesson.Seat {
		return func(context.Context, string, string, string, float64) ([]byte, error) {
			t.Fatal("the week's budget went with the pass that never came back")

			return nil, nil
		}
	}
	t.Cleanup(func() { learnSeat = nil })

	require.NoError(t, a.learnPass(context.Background(), false, false))
	assert.InDelta(t, 4.0, learnSpent(t, c, now), 0.001)
	assert.Zero(t, learn.LoadState(c).Reserved)
}

func TestLearnPickCountsFromTheFirstZminaWithItsCommit(t *testing.T) {
	repo, git := learnRepo(t)
	fork := git("rev-parse", "HEAD")
	git("checkout", "-q", "-b", "zmina/t-1")
	git("commit", "-q", "--allow-empty", "-m", "the fix")
	fix := git("rev-parse", "HEAD")
	git("checkout", "-q", "main")

	path := learnHome(t, "learn: on\n", nil)
	c, err := crew.Load(path)
	require.NoError(t, err)

	now := time.Now()
	last := learn.Yesterday(now, c.Location())
	ship := learn.AddDays(last, -20)

	var rows []learn.Row
	for _, d := range learn.Days(learn.AddDays(last, -30), last) {
		r := learn.Row{Day: d, Crew: "default", Version: "v0.1.0-1-g" + fork[:7]}
		if d >= ship {
			r.Version = "v0.1.0-2-g" + fix[:9]
		}

		rows = append(rows, r)
	}

	_, err = learn.StoreOf(c).Add(rows, learn.AddDays(last, 1))
	require.NoError(t, err)

	tk, err := taskStore(c).Add(task.Task{Role: "dispatcher", State: task.Done, Repo: repo, Branch: "zmina/t-1", Base: "main",
		Fork: fork}, now.AddDate(0, 0, -25))
	require.NoError(t, err)

	st := learn.State{Picks: []learn.Pick{{ID: "2026-11-01 C-1", Signal: "stuck", Base: 4, Task: tk.ID, Crews: []string{"default"}}}}
	a := &app{out: io.Discard, err: io.Discard, crew: path}

	a.learnFollow(c, &st, now)
	assert.Empty(t, st.Picks[0].Commit, "done, but not in main")
	assert.Empty(t, st.Picks[0].From)
	assert.Contains(t, learn.Checked(st)[0], "not done and merged yet")

	git("merge", "-q", "--ff-only", "zmina/t-1")

	st.Checked = ""
	a.learnFollow(c, &st, now)
	assert.Equal(t, fix, st.Picks[0].Commit)
	assert.Equal(t, learn.AddDays(ship, 1), st.Picks[0].From, "the day after the first count by a zmina with the fix")
	assert.Equal(t, learn.Helped, st.Picks[0].Verdict)

	tk.State = task.Open
	require.NoError(t, taskStore(c).Put(tk))

	st.Picks[0].Verdict, st.Picks[0].Line = "", ""
	a.learnFollow(c, &st, now)
	assert.Empty(t, st.Picks[0].Commit, "a task opened again waits for its new head")
	assert.Empty(t, st.Picks[0].From)

	// A day counted by a zmina without the fix (rolled back) is a day not counted.
	has := learn.Versions{}
	p := learn.Pick{Repo: repo, Commit: fix, From: learn.AddDays(ship, 1)}
	rows[len(rows)-1].Version = "v0.1.0-1-g" + fork[:7]
	assert.Len(t, learn.Since(rows, &p, has), len(rows)-1)
	assert.Equal(t, learn.Unknown, has.Holds(repo, fix, "dev"))
}

func TestLearnCountsACrewBehindTheCarrierUpToItsOwnYesterday(t *testing.T) {
	path := learnHome(t, "learn: on\n", nil)
	other := filepath.Join(filepath.Dir(path), "acme", "crew.yaml")
	raw, err := os.ReadFile(other)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(other, bytes.ReplaceAll(raw, []byte("Europe/Warsaw"), []byte("America/Los_Angeles")), 0o600))

	now := time.Date(2026, 12, 1, 0, 30, 0, 0, time.FixedZone("Warsaw", 3600))
	log := events.Log{Path: filepath.Join(filepath.Dir(other), "events.jsonl")}
	require.NoError(t, log.Add(events.Event{TS: now.AddDate(0, 0, -10), Event: "up"}))

	a := &app{out: io.Discard, err: io.Discard, crew: path}
	a.learnBeat(now)
	require.NoError(t, log.Add(events.Event{TS: now.Add(2 * time.Hour), Event: "panic"})) // still Nov 30 in Los Angeles
	a.learnBeat(now.Add(24 * time.Hour))

	c, err := crew.Load(path)
	require.NoError(t, err)
	rows, err := learn.StoreOf(c).Load()
	require.NoError(t, err)

	total := 0
	for _, r := range rows {
		if r.Crew == "acme" {
			total += r.Total("panic")
		}
	}

	assert.Equal(t, 1, total, "a late Nov 30 event in Los Angeles is counted")
}

func TestLearnPickIsTriedAgainAndMadeOnce(t *testing.T) {
	path := learnHome(t, "learn: on\n", nil)
	c, err := crew.Load(path)
	require.NoError(t, err)

	now := time.Now()
	q, err := askStore(c).Add(asks.Ask{Kind: asks.Decision, Text: "Pick", Rec: "nothing"}, now)
	require.NoError(t, err)
	_, err = askStore(c).Close(q.ID, asks.Answered, "C-1", now)
	require.NoError(t, err)

	st := learn.State{Open: &learn.Open{Ask: q.ID, Day: "2026-11-30", Crews: []string{"default"},
		Candidates: []learn.Candidate{{ID: "C-1", Signal: "stuck", Title: "Fix"}}}}

	state := filepath.Join(filepath.Dir(path), "state.json")
	require.NoError(t, os.Mkdir(state, 0o700))

	a := &app{out: io.Discard, err: io.Discard, crew: path}
	a.learnAnswered(c, &st, now)
	require.NotNil(t, st.Open, "a pick whose task was not made stays to be tried again")
	assert.Empty(t, st.Picks)
	assert.Empty(t, st.Past)
	assert.NotEmpty(t, st.Open.Failed)
	require.NotNil(t, st.Open.After)

	// The last try made the task but did not come back with it: the next one finds it.
	require.NoError(t, os.Remove(state))

	made, err := taskStore(c).Add(task.Task{Role: "dispatcher", State: task.Open,
		Asked: "zmina learn C-1 (the owner picked it on " + q.ID + "): Fix."}, now)
	require.NoError(t, err)

	a.learnAnswered(c, &st, now)
	assert.Nil(t, st.Open)
	require.Len(t, st.Picks, 1)
	assert.Equal(t, made.ID, st.Picks[0].Task)
	assert.Equal(t, []string{"default"}, st.Picks[0].Crews)

	highest, err := taskStore(c).Highest()
	require.NoError(t, err)
	assert.Equal(t, made.ID, "T-"+strconv.Itoa(highest), "no second task")
}

func TestLearnPastCarriesTheMeasuredVerdict(t *testing.T) {
	path := learnHome(t, "learn: on\n", nil)
	c, err := crew.Load(path)
	require.NoError(t, err)

	now := time.Now()
	last := learn.Yesterday(now, c.Location())
	from := learn.AddDays(last, -13)

	var rows []learn.Row
	for i, d := range learn.Days(from, last) {
		r := learn.Row{Day: d, Crew: "default"}
		if i%7 < 4 {
			r.Counts = map[string]map[string]int{"stuck": {"dev": 1}}
		}

		rows = append(rows, r)
	}

	_, err = learn.StoreOf(c).Add(rows, learn.AddDays(last, 1))
	require.NoError(t, err)

	st := learn.State{
		Picks: []learn.Pick{{ID: "2026-11-01 C-1", Signal: "stuck", Base: 4, From: from}},
		Past:  []learn.Past{{ID: "2026-11-01 C-1", Signal: "stuck", Answered: "picked"}},
	}
	a := &app{out: io.Discard, err: io.Discard, crew: path}
	a.learnFollow(c, &st, now)
	require.Equal(t, learn.NotHelped, st.Picks[0].Verdict)

	prompt, err := learn.Prompt(learn.Input{Past: learn.PastOf(st)})
	require.NoError(t, err)
	assert.Contains(t, prompt, `"verdict":"did not help"`, "the next pass is told how it came out")
	assert.Equal(t, learn.NotHelped, st.Past[0].Verdict)
}
