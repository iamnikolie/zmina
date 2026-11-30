package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/learn"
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
