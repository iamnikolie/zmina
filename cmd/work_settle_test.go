package cmd

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

// linesWith counts the dispatcher's lines that hold s.
func linesWith(t *testing.T, file, s string) int {
	t.Helper()

	n := 0

	for _, l := range dispatcherLines(t, file) {
		if strings.Contains(l, s) {
			n++
		}
	}

	return n
}

// parkedStep makes W-1 with one step, T-1, parked as L-1.
func parkedStep(t *testing.T, file string) {
	t.Helper()

	newWork(t, file)

	_, _, err := zm(t, file, "task", "new", "dev", "--work", "W-1", "build the release")
	require.NoError(t, err)

	out, _, err := zm(t, file, "task", "park", "T-1")
	require.NoError(t, err)
	require.Contains(t, out, "parked L-1")

	workBeatRun(t, file, time.Now())

	w := getWork(t, file, "W-1")
	require.Equal(t, work.Waiting, w.State, "a parked step holds it")
}

// A parked item dropped lets the work its step held go on: the step is dropped by zmina, and the dispatcher hears which work
// and why, once, and not again from the close of the step.
func TestWorkGoesOnWhenItsParkedItemIsDropped(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	parkedStep(t, file)

	_, _, err := zm(t, file, "later", "drop", "L-1", "--note", "the release is off")
	require.NoError(t, err)

	workBeatRun(t, file, time.Now())

	rec := readTaskFile(t, file, "T-1")
	assert.Equal(t, string(task.Dropped), rec["state"])

	w := getWork(t, file, "W-1")
	assert.Equal(t, work.Going, w.State)

	assert.Equal(t, 1, linesWith(t, file, "W-1 waits on L-1 no more: it was dropped (the release is off); its parked step T-1 is "+
		"dropped. W-1 has no step at work now"))

	a := &app{App: &cli.App{CrewFile: file}}
	require.NoError(t, a.withState(func(s *shift.Shift) error {
		s.NotifyClosed()

		return nil
	}))

	workBeatRun(t, file, time.Now())

	assert.Equal(t, 1, linesWith(t, file, "L-1"), "told once: %v", dispatcherLines(t, file))
	assert.Zero(t, linesWith(t, file, "T-1 dropped"), "the close's own line would say it twice")
}

// A parked item done settles the step as dropped too; a work with another step at work is told to go on by it.
func TestWorkWithAnotherStepIsToldItGoesOn(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	parkedStep(t, file)

	_, _, err := zm(t, file, "task", "new", "reviewer", "--work", "W-1", "check the notes")
	require.NoError(t, err)

	_, _, err = zm(t, file, "later", "done", "L-1", "--note", "shipped by hand")
	require.NoError(t, err)

	workBeatRun(t, file, time.Now())

	assert.Equal(t, string(task.Dropped), readTaskFile(t, file, "T-1")["state"])
	assert.Equal(t, 1, linesWith(t, file, "W-1 waits on L-1 no more: it was done (shipped by hand); its parked step T-1 is "+
		"dropped; its other steps go on."))
}

// A parked item taken as a task carries the works of the parked step to it; the beat drops the parked step.
func TestLaterTakeCarriesTheParkedStepsWorks(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	parkedStep(t, file)

	out, _, err := zm(t, file, "later", "take", "L-1", "dev")
	require.NoError(t, err)
	require.Contains(t, out, "T-2 · dev")

	assert.Equal(t, []any{"W-1"}, readTaskFile(t, file, "T-2")["works"])

	workBeatRun(t, file, time.Now())

	assert.Equal(t, string(task.Dropped), readTaskFile(t, file, "T-1")["state"])
	assert.Equal(t, work.Going, getWork(t, file, "W-1").State)
	assert.Equal(t, 1, linesWith(t, file, "its parked step T-1 is dropped and T-2 is the step that goes on."))
}

// A parked step of no open work is left as it was: the beat settles only what holds a work.
func TestParkedStepOfAClosedWorkIsLeftAlone(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	parkedStep(t, file)

	_, _, err := zm(t, file, "work", "drop", "W-1")
	require.NoError(t, err)

	newWork(t, file) // an open work, so the beat runs

	_, _, err = zm(t, file, "later", "drop", "L-1")
	require.NoError(t, err)

	workBeatRun(t, file, time.Now())

	assert.Equal(t, string(task.Parked), readTaskFile(t, file, "T-1")["state"])
	assert.Zero(t, linesWith(t, file, "L-1"))
}

// A work that waits on another waits no more once that one is closed, and the dispatcher hears it.
func TestWorkWaitOnAClosedWorkClears(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	newWork(t, file)
	newWork(t, file)

	_, _, err := zm(t, file, "work", "wait", "W-2", "work", "--what", "W-1")
	require.NoError(t, err)

	workBeatRun(t, file, time.Now())
	assert.NotNil(t, getWork(t, file, "W-2").Wait, "W-1 is open")

	_, _, err = zm(t, file, "work", "drop", "W-1")
	require.NoError(t, err)

	workBeatRun(t, file, time.Now())
	workBeatRun(t, file, time.Now())

	w := getWork(t, file, "W-2")
	assert.Nil(t, w.Wait)
	assert.Equal(t, work.Going, w.State)
	assert.Equal(t, 1, linesWith(t, file, "W-2 waited on W-1, which is dropped: it waits no more"))
}

// A work idle past work_idle_after is told to the dispatcher once for the stretch, and again for a new stretch after a new
// step.
func TestIdleWorkIsToldOncePerStretch(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	newWork(t, file)

	now := time.Now()

	workBeatRun(t, file, now.Add(time.Hour))
	assert.Zero(t, linesWith(t, file, "has had no step at work"), "not idle long enough")

	workBeatRun(t, file, now.Add(3*time.Hour))
	workBeatRun(t, file, now.Add(4*time.Hour))
	assert.Equal(t, 1, linesWith(t, file, `W-1 "A new release of the tool is out" has had no step at work since`))

	_, _, err := zm(t, file, "task", "new", "dev", "--work", "W-1", "build the release")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "drop", "T-1", "--force")
	require.NoError(t, err)

	// The beat that told saved the work at now+4h: the new stretch counts from there.
	workBeatRun(t, file, now.Add(5*time.Hour))
	assert.Equal(t, 1, linesWith(t, file, "has had no step at work"), "the new stretch is young")

	workBeatRun(t, file, now.Add(7*time.Hour))
	assert.Equal(t, 2, linesWith(t, file, "has had no step at work"))
}

// work_idle_after: off tells of no idle work; a value that is no span fails the crew file.
func TestWorkIdleAfterOffAndBad(t *testing.T) {
	file := testCrew(t, workCrewRoles)
	appendCrew(t, file, "work_idle_after: off\n")
	newWork(t, file)

	workBeatRun(t, file, time.Now().Add(5*time.Hour))
	assert.Zero(t, linesWith(t, file, "has had no step at work"))

	bad := testCrew(t, workCrewRoles)
	appendCrew(t, bad, "work_idle_after: soon\n")

	_, _, err := zm(t, bad, "work", "ls")
	require.ErrorContains(t, err, "work_idle_after")
}

func appendCrew(t *testing.T, file, text string) {
	t.Helper()

	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	require.NoError(t, err)

	_, err = f.WriteString(text)
	require.NoError(t, err)
	require.NoError(t, f.Close())
}

// doneThenParked makes W-1 with a step done, T-1, and a step parked as L-1, T-2.
func doneThenParked(t *testing.T, file string) {
	t.Helper()

	newWork(t, file)

	_, _, err := zm(t, file, "task", "new", "dev", "--work", "W-1", "first part")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "done", "T-1")
	require.NoError(t, err)

	_, _, err = zm(t, file, "task", "new", "dev", "--work", "W-1", "build the release")
	require.NoError(t, err)

	out, _, err := zm(t, file, "task", "park", "T-2")
	require.NoError(t, err)
	require.Contains(t, out, "parked L-1")

	workBeatRun(t, file, time.Now())
	require.Equal(t, work.Waiting, getWork(t, file, "W-1").State)
}

// A work with a step done whose parked step's item is closed closes as done by its steps in the same beat, and the line says
// so: never "give it a step" for a work that is closed.
func TestSettledWorkWithADoneStepIsSaidToClose(t *testing.T) {
	for _, verb := range []string{"drop", "done"} {
		t.Run(verb, func(t *testing.T) {
			file := testCrew(t, workCrewRoles)
			doneThenParked(t, file)

			_, _, err := zm(t, file, "later", verb, "L-1", "--note", "the release is off")
			require.NoError(t, err)

			workBeatRun(t, file, time.Now())

			assert.Equal(t, string(task.Dropped), readTaskFile(t, file, "T-2")["state"])
			assert.Equal(t, work.Done, getWork(t, file, "W-1").State)
			assert.Equal(t, 1, linesWith(t, file, "its parked step T-2 is dropped. W-1 has every other step done and closes as done "+
				"by them now (the owner gets its done check); if what L-1 held was needed for it, reopen it (zmina work reopen W-1)"))
			assert.Zero(t, linesWith(t, file, "no step at work now"))
		})
	}

	t.Run("take", func(t *testing.T) {
		file := testCrew(t, workCrewRoles)
		doneThenParked(t, file)

		_, _, err := zm(t, file, "later", "take", "L-1", "dev")
		require.NoError(t, err)

		workBeatRun(t, file, time.Now())

		assert.Equal(t, string(task.Dropped), readTaskFile(t, file, "T-2")["state"])
		assert.Equal(t, work.Going, getWork(t, file, "W-1").State, "T-3 goes on with it")
		assert.Equal(t, 1, linesWith(t, file, "its parked step T-2 is dropped and T-3 is the step that goes on."))
	})
}

// A work with every step done that a wait of its own holds open — on a work of another crew, or on one here that stays open —
// is told to the dispatcher once the stretch is past work_idle_after, once.
func TestWorkHeldOpenByItsWaitIsTold(t *testing.T) {
	for name, on := range map[string]string{"remote": "beta/acme/W-5", "local": "W-2"} {
		t.Run(name, func(t *testing.T) {
			file := testCrew(t, workCrewRoles)
			newWork(t, file)
			newWork(t, file)

			_, _, err := zm(t, file, "task", "new", "dev", "--work", "W-1", "build the release")
			require.NoError(t, err)

			_, _, err = zm(t, file, "work", "wait", "W-1", "work", "--what", on)
			require.NoError(t, err)

			_, _, err = zm(t, file, "task", "done", "T-1")
			require.NoError(t, err)

			now := time.Now()

			workBeatRun(t, file, now.Add(time.Hour))
			assert.Zero(t, linesWith(t, file, "stays open only because"))

			workBeatRun(t, file, now.Add(3*time.Hour))
			workBeatRun(t, file, now.Add(9*time.Hour))

			w := getWork(t, file, "W-1")
			assert.Equal(t, work.Waiting, w.State)
			assert.Equal(t, 1, linesWith(t, file, `W-1 "A new release of the tool is out" has every step done and stays open only `+
				"because it waits on work "+on+", since"), dispatcherLines(t, file))
		})
	}
}
