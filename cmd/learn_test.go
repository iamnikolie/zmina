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

	var cells learnCells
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

	st := loadLearnState(c)
	require.NotNil(t, st.Open)
	assert.Equal(t, 7, st.Snoozed["stuck"], "the rise is reported: it sleeps until it gets worse")
	assert.Equal(t, learnMonday(now, c.Location()), st.Passed)

	ask, err := askStore(c).Get(st.Open.Ask)
	require.NoError(t, err)
	assert.Equal(t, []string{"C-1: Wake a busy role sooner", "nothing"}, ask.Options)
	assert.Equal(t, "nothing", ask.Rec, "a question left to lapse starts nothing")
	assert.Equal(t, asks.Look, ask.Class)

	assert.InDelta(t, 0.75, learnWeekSpend(c, now), 0.001)

	// The week's pass ran: the ticker starts no other this week.
	assert.False(t, learnPassDue(c, st, now))

	// The owner picks C-1. No route gives project zmina a seat: the dispatcher is told the candidate.
	_, err = askStore(c).Close(st.Open.Ask, asks.Answered, "C-1", now)
	require.NoError(t, err)

	a := &app{out: io.Discard, err: io.Discard, crew: path}
	a.learnBeat(now)

	st = loadLearnState(c)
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
		return e.Event == "learn-picked" && strings.HasSuffix(e.Detail, ": C-1, task not made")
	}))
}

func TestLearnPassDue(t *testing.T) {
	path := learnHome(t, "learn:\n  weekly: on\n  at: \"07:00\"\n", nil)
	c, err := crew.Load(path)
	require.NoError(t, err)

	loc := c.Location()
	monday := time.Date(2026, 11, 30, 6, 59, 0, 0, loc)

	assert.False(t, learnPassDue(c, learnState{}, monday), "before its time")
	assert.True(t, learnPassDue(c, learnState{}, monday.Add(time.Minute)))
	assert.True(t, learnPassDue(c, learnState{}, monday.AddDate(0, 0, 2)), "later in a week that had none")
	assert.False(t, learnPassDue(c, learnState{Passed: "2026-11-30"}, monday.AddDate(0, 0, 2)))
	assert.False(t, learnPassDue(c, learnState{Running: monday}, monday.Add(time.Minute)), "one is going")

	c.Learn.Weekly = false
	assert.False(t, learnPassDue(c, learnState{}, monday.Add(time.Hour)), "learn: on alone runs no model")
}

func TestUsageSaysLearnApartFromLessons(t *testing.T) {
	var out bytes.Buffer

	printLessons(&out, []usageLesson{{Crew: "default", Cost: 2}, {Crew: "default", Cost: 1.5, Kind: "learn"}})
	assert.Contains(t, out.String(), "Lessons triage $2.00: default $2.00 (once).")
	assert.Contains(t, out.String(), "zmina learn $1.50: default $1.50 (once).")
}

func TestLearnFollowGivesAPickItsVerdict(t *testing.T) {
	path := learnHome(t, "learn: on\n", nil)
	c, err := crew.Load(path)
	require.NoError(t, err)

	now := time.Now()
	last := learnYesterday(now, c.Location())
	from := learn.AddDays(last, -20)

	var rows []learn.Row
	for _, d := range learn.Days(from, last) {
		rows = append(rows, learn.Row{Day: d, Crew: "default"})
	}

	_, err = learnStore(c).Add(rows, learn.AddDays(last, 1))
	require.NoError(t, err)

	st := learnState{Picks: []learnPick{
		{ID: "2026-11-01 C-1", Signal: "stuck", Base: 4, From: from},
		{ID: "2026-11-01 C-2", Signal: "renoted", Base: 0.5, From: from},
	}}

	a := &app{out: io.Discard, err: io.Discard, crew: path}
	a.learnFollow(c, &st, now)

	assert.Equal(t, learn.Helped, st.Picks[0].Verdict, "none in two weeks where eight were the rate")
	assert.Contains(t, st.Picks[0].Line, "2026-11-01 C-1 (stuck): helped")
	assert.Empty(t, st.Picks[1].Verdict, "a rare signal's window is eight weeks: not over")
	assert.Equal(t, []string{st.Picks[0].Line, "2026-11-01 C-2 (renoted): shipped " + from + ", its window is not over"}, learnChecked(st))
}
