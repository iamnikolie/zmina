package cmd

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/events"
)

// A hook that must end quietly still recovers a panic, and now leaves it in the crew's log: the command, the value and
// the frame it began in, never the stack.
func TestSwallowedPanicIsRecorded(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ZMINA_ROLE", "dev")

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: filepath.Join(dir, "crew.yaml"), Verb: "_turn-end"}}

	func() {
		defer a.SwallowPanic()

		var none []int

		_ = none[len(a.Verb)] // out of range: the runtime panics here, through frames of its own
	}()

	evs, err := (&events.Log{Path: filepath.Join(dir, "events.jsonl")}).Read(events.Filter{})
	require.NoError(t, err)
	require.Len(t, evs, 1)

	e := evs[0]
	assert.Equal(t, cli.PanicEvent, e.Event)
	assert.Equal(t, "dev", e.Role)
	assert.Equal(t, "dev", e.By)
	assert.True(t, strings.HasPrefix(e.Detail, "_turn-end: runtime error: index out of range [9] with length 0 · at panic_test.go:"), e.Detail)
	assert.Contains(t, e.Detail, "TestSwallowedPanicIsRecorded")
	assert.NotContains(t, e.Detail, dir)
}

// The ticker's panic is the ticker's; a long value is clipped to one line.
func TestPanicOfTheTickIsTheTickers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ZMINA_ROLE", "")

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: filepath.Join(dir, "crew.yaml"), Verb: "tick"}}
	a.Panicked(strings.Repeat("x\n", 400))

	evs, err := (&events.Log{Path: filepath.Join(dir, "events.jsonl")}).Read(events.Filter{})
	require.NoError(t, err)
	require.Len(t, evs, 1)
	assert.Equal(t, "ticker", evs[0].By)
	assert.Empty(t, evs[0].Role)
	assert.NotContains(t, evs[0].Detail, "\n")
	assert.Less(t, len([]rune(evs[0].Detail)), cli.PanicDetailMax+20)
}

// No crew directory: nothing is recorded, and nothing fails.
func TestPanicWithoutACrewRecordsNothing(t *testing.T) {
	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: filepath.Join(t.TempDir(), "gone", "crew.yaml")}}
	assert.NotPanics(t, func() { a.Panicked("boom") })
}
