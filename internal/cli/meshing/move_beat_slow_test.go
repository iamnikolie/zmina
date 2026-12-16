//go:build slow

// The ticker's beat with its real time: a move's step that the beat's budget (moveBeatBudget, a context deadline of the wall clock)
// stops is counted and told, and the next beat goes on; the steps are a push held by a hook script that sleeps. A loaded machine moves
// the seconds the budget is cut from, so this runs in make test and make test-slow, not in the fast gate (see AGENTS.md, the slow tag);
// TestADriveStepStoppedOnTimeLeftOverIsNotCounted keeps the same counting in the fast gate, with the beat's time ended by the step itself.

package meshing_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/move"
)

// The owner's record of a move it drives counts the same: the take that a beat stops for want of time, beat after beat, is told once at
// the third, naming the step, and the count is the record's own.
func TestMoveBeatTellsOnceThatTheTakeNeverFitsTheBeat(t *testing.T) {
	w := newMoveWorld(t, "alpha")
	_, _, branch := w.work(false)

	id, _ := w.readyBundle()

	keep := (*meshing.MoveBeatBudget)
	(*meshing.MoveBeatBudget) = 1500 * time.Millisecond

	t.Cleanup(func() { (*meshing.MoveBeatBudget) = keep })

	slow := true

	var lines bytes.Buffer

	beat := func() {
		w.as("alpha", func() {
			a := w.ownerApp(&lines, io.Discard)
			a.CrewFile = w.file("alpha")

			// The owner is slow before it asks beta to take the work: the beat's time is gone by then, and the take is stopped.
			a.SetMoveFault(func(phase string) error {
				if phase == "owner-before-take" && slow {
					time.Sleep(1800 * time.Millisecond)
				}

				return w.hook(phase)
			})

			a.MoveBeat()
		})
	}

	drive := func() (d move.Drive) {
		w.as("alpha", func() {
			var derr error

			d, _, derr = move.OpenDrive(w.layout("alpha"), "dev")
			require.NoError(t, derr)
		})

		return d
	}

	told := func() int { return strings.Count(lines.String(), "takes longer than the ticker's beat gives a step") }

	for i := 1; i <= 2; i++ {
		beat()
		assert.Equal(t, i, drive().Cut, "beat %d stopped the take", i)
		assert.Zero(t, told())
	}

	beat()
	assert.Equal(t, 1, told())
	assert.Equal(t, "take", drive().CutTold)
	assert.Contains(t, lines.String(), "move "+id+" of dev: the take on beta takes longer than the ticker's beat gives a step")
	assert.Contains(t, lines.String(), "zmina seat move dev beta --resume "+id+" on the owner's node finishes it")

	beat()
	assert.Equal(t, 1, told(), "once for the step, not every beat")

	// The take fits: the move ends.
	slow = false
	(*meshing.MoveBeatBudget) = 20 * time.Second

	beat()
	w.assertMoved(branch)
}

// The ticker's beat has a time of its own for the moves of a crew: a push that is slower than it stops there, the beat returns, and the
// next beat goes on. A step another beat is in is not run twice.
func TestMoveBeatStopsAtItsTimeAndTheNextBeatGoesOn(t *testing.T) {
	w := newMoveWorld(t, "alpha")
	_, _, branch := w.work(false)

	w.crash("released")

	_, _, err := w.move("dev", "beta")
	require.ErrorContains(t, err, "the process died here")

	// The remote takes eight seconds to accept a push.
	hook := filepath.Join(w.remote, "hooks", "pre-receive")
	require.NoError(t, os.MkdirAll(filepath.Dir(hook), 0o700))
	require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\nsleep 8\nexit 0\n"), 0o700))

	keep := (*meshing.MoveBeatBudget)
	(*meshing.MoveBeatBudget) = 600 * time.Millisecond

	t.Cleanup(func() { (*meshing.MoveBeatBudget) = keep })

	var lines bytes.Buffer

	beat := func() time.Duration {
		start := time.Now()

		w.as("alpha", func() {
			a := w.ownerApp(&lines, io.Discard)
			a.CrewFile = w.file("alpha")
			a.MoveBeat()
		})

		return time.Since(start)
	}

	took := beat()
	assert.Less(t, took, 5*time.Second, "the beat did not wait out the push (its time, and the moment git needs to be stopped)")
	assert.True(t, w.journal("alpha", "dev"), "the move is still open")

	var j move.Journal

	w.as("alpha", func() {
		var jerr error

		j, _, jerr = move.Open(w.layout("alpha"), "dev")
		require.NoError(t, jerr)
	})

	assert.Equal(t, move.PhaseReleased, j.Phase, "not ready: the push was stopped")
	assert.NotContains(t, lines.String(), "deadline", "a step cut by the beat's time is no error of the move")

	// A beat while another step holds the lock does nothing at all.
	release, err := move.Lock(w.layout("alpha"), "dev", 0)
	require.NoError(t, err)

	(*meshing.MoveBeatBudget) = 20 * time.Second
	took = beat()
	release()

	assert.Less(t, took, 2*time.Second, "the step that runs is not run twice, nor waited for")

	// The hook is quick again: the next beat hands the work over, takes it and ends the move.
	require.NoError(t, os.Remove(hook))

	beat()

	w.assertMoved(branch)
}

// A step that is longer than the beat gives it is started again from the beginning at every beat, so it never ends that way: the beat
// counts, in the journal, how many beats in a row stopped it, and says once, at the third, that it takes longer than the beat gives it
// and that zmina move --resume, which has no such limit, finishes it. It does not say it again for the phase, and a step that fits is no
// longer counted.
func TestMoveBeatTellsOnceThatAStepNeverFitsTheBeat(t *testing.T) {
	w := newMoveWorld(t, "alpha")
	_, _, branch := w.work(false)

	w.crash("released")

	out, _, err := w.move("dev", "beta")
	require.ErrorContains(t, err, "the process died here")

	id := w.idOf(out)

	// The remote takes a second to refuse a push, and the beat gives a step less: the push is stopped, again and again, and never
	// lands (one that was let through at last would end the step, and the count with it). The hook starts after the beat does, so it
	// always outlasts the beat's 600ms; no longer, as each stopped beat waits for the hook to let go of the push's pipes.
	hook := filepath.Join(w.remote, "hooks", "pre-receive")
	require.NoError(t, os.MkdirAll(filepath.Dir(hook), 0o700))
	require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\nsleep 1\nexit 1\n"), 0o700))

	keep := (*meshing.MoveBeatBudget)
	(*meshing.MoveBeatBudget) = 600 * time.Millisecond

	t.Cleanup(func() { (*meshing.MoveBeatBudget) = keep })

	var lines bytes.Buffer

	beat := func() {
		w.as("alpha", func() {
			a := w.ownerApp(&lines, io.Discard)
			a.CrewFile = w.file("alpha")
			a.MoveBeat()
		})
	}

	journal := func() (j move.Journal) {
		w.as("alpha", func() {
			var jerr error

			j, _, jerr = move.Open(w.layout("alpha"), "dev")
			require.NoError(t, jerr)
		})

		return j
	}

	told := func() int { return strings.Count(lines.String(), "takes longer than the ticker's beat gives a step") }

	for i := 1; i <= 2; i++ {
		beat()
		assert.Equal(t, i, journal().Cut, "beat %d stopped the push", i)
		assert.Zero(t, told(), "not yet: it may be a slow beat")
	}

	beat()
	assert.Equal(t, 1, told(), "the third beat in a row says so")
	assert.Equal(t, move.PhaseReleased, journal().CutTold)

	said := lines.String()
	assert.Contains(t, said, "move "+id+" of dev: handing the work over to origin takes longer than the ticker's beat gives a step (600ms")
	assert.Contains(t, said, "zmina seat move dev beta --resume "+id+" on the owner's node finishes it (it has no such limit)")

	for range 1 {
		beat()
	}

	assert.Equal(t, 1, told(), "once for the phase, not every beat")
	assert.GreaterOrEqual(t, journal().Cut, 3)

	// A step that fits ends the move, and the journal with it.
	require.NoError(t, os.Remove(hook))
	(*meshing.MoveBeatBudget) = 20 * time.Second

	beat()
	w.assertMoved(branch)
	assert.Equal(t, 1, told())
}
