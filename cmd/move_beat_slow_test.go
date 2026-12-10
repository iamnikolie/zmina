//go:build slow

// The ticker's beat with its real time: a move's take that the beat's budget (moveBeatBudget, a context deadline of the wall clock)
// stops is counted and told. A loaded machine moves the seconds the budget is cut from, so this runs in make test and make test-slow,
// not in the fast gate (see AGENTS.md, the slow tag); TestADriveStepStoppedOnTimeLeftOverIsNotCounted keeps the same counting in the
// fast gate, with the beat's time ended by the step itself.

package cmd

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/move"
)

// The owner's record of a move it drives counts the same: the take that a beat stops for want of time, beat after beat, is told once at
// the third, naming the step, and the count is the record's own.
func TestMoveBeatTellsOnceThatTheTakeNeverFitsTheBeat(t *testing.T) {
	w := newMoveWorld(t, "alpha")
	_, _, branch := w.work(false)

	id, _ := w.readyBundle()

	keep := moveBeatBudget
	moveBeatBudget = 1500 * time.Millisecond

	t.Cleanup(func() { moveBeatBudget = keep })

	slow := true

	var lines bytes.Buffer

	beat := func() {
		w.as("alpha", func() {
			a := w.ownerApp(&lines, io.Discard)
			a.crew = w.file("alpha")

			// The owner is slow before it asks beta to take the work: the beat's time is gone by then, and the take is stopped.
			a.moveFault = func(phase string) error {
				if phase == "owner-before-take" && slow {
					time.Sleep(1800 * time.Millisecond)
				}

				return w.hook(phase)
			}

			a.moveBeat()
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
	moveBeatBudget = 20 * time.Second

	beat()
	w.assertMoved(branch)
}
