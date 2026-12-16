package meshing_test

import (
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/twin"
)

// A twin's entries for a node alpha has no address of are not pushed at it (no route, and no failure): they wait, and beta's call-in
// carries them from beta's cursor, each once; doctor says they wait for beta to call in, not that beta is away.
func TestTwinEntriesForANodeWithNoAddressGoOnItsCallIn(t *testing.T) {
	w := twinWorld(t)
	w.noAddress(true)

	la := crew.Layout{Dir: filepath.Dir(w.file("alpha"))}
	entry := func(id, answer string, at time.Time) {
		_, _, err := twin.Append(la, "analyst", twin.Entry{ID: id, Kind: twin.KindTurn, Node: "alpha", Role: "analyst", Session: "s-a",
			At: at, Asked: "the weekly report", Answered: answer})
		require.NoError(t, err)
	}

	entry("s-a-u1", "The weekly report is written.", time.Now().Add(-time.Hour))

	// The push after a turn, and the beat, try nothing at beta.
	require.NoError(t, w.twinPushFrom("alpha"), "no route to a node that calls in is no failure")

	w.as("alpha", func() {
		a := w.ownerApp(io.Discard, io.Discard)
		a.CrewFile = w.file("alpha")
		a.Spawn = func(args []string) error { t.Fatalf("a push started for a node that calls in: %v", args); return nil }
		a.TwinBeat()
	})

	n, _, err := twin.Waiting(la, "analyst", "beta")
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	doctor, _ := w.on("alpha", "doctor")
	assert.Contains(t, doctor, "1 entry of analyst's stream wait for beta to call in since")
	assert.NotContains(t, doctor, "it is away")

	w.callIn()

	require.Len(t, w.twinStream("beta", "alpha"), 1)

	n, _, err = twin.Waiting(la, "analyst", "beta")
	require.NoError(t, err)
	assert.Zero(t, n, "the cursor moved on")

	// Nothing waits, so the next call-in carries nothing at all.
	w.as("alpha", func() { assert.Nil(t, (over(&cli.App{Out: io.Discard, Err: io.Discard})).CallsFor("beta")) })

	// The next call-in sends only what came since.
	entry("s-a-u2", "The totals are added.", time.Now())
	w.callIn()
	w.callIn()

	got := w.twinStream("beta", "alpha")
	require.Len(t, got, 2, "each once")
	assert.Equal(t, "s-a-u2", got[1].ID)

	n, _, err = twin.Waiting(la, "analyst", "beta")
	require.NoError(t, err)
	assert.Zero(t, n)
}
