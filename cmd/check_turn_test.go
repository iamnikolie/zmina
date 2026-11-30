package cmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/iamnikolie/zmina/internal/turn"
)

// machineTurn points the machine's test turn at a directory of the test's own and returns its slot files' prefix.
func machineTurn(t *testing.T) string {
	t.Helper()

	prefix := filepath.Join(t.TempDir(), "turn")
	t.Setenv(turn.EnvLock, prefix)
	t.Setenv(turn.EnvSlots, "")
	t.Setenv(turn.EnvTurn, "")

	old := turn.PollEvery
	turn.PollEvery = 20 * time.Millisecond

	t.Cleanup(func() { turn.PollEvery = old })

	return prefix
}

// holdSlot locks a slot file as flock(1) or lockf(1) would, and returns its release.
func holdSlot(t *testing.T, path string) func() {
	t.Helper()

	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o666)
	require.NoError(t, err)
	require.NoError(t, unix.Flock(int(f.Fd()), unix.LOCK_EX))

	t.Cleanup(func() { _ = f.Close() })

	return func() { _ = f.Close() }
}

// A check that takes the machine's turn runs in it, with the turn passed down, so a make verify inside does not wait
// for itself; its timeout starts when the turn is got, not when the wait began.
func TestTaskDoneTakesTheMachinesTurnBeforeItsCheck(t *testing.T) {
	prefix := machineTurn(t)
	c := newCheckCrew(t, "done_check: {run: \"sleep 1; echo turn=$ZMINA_TEST_TURN\", timeout: 2s, turn: true, wait: 30s}\n")
	wt := c.task(t)
	commit(t, wt, "b")

	shown, _, err := zm(t, c.file, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, shown, "(2s, after the machine's test turn (30s at most))")

	// The slot is held for longer than the check's timeout: a timeout counted from the wait would kill it.
	release := holdSlot(t, prefix+".1")
	go func() { time.Sleep(1500 * time.Millisecond); release() }()

	_, errOut, err := zm(t, c.file, "task", "done", "1")
	require.NoError(t, err, errOut)
	assert.Contains(t, errOut, "T-1: waiting for the machine's test turn, 1 ahead")
	assert.Contains(t, errOut, "slot 1 held by a run that does not say which")
	assert.Contains(t, errOut, "T-1: got the machine's test turn after")

	chk, _ := closedOf(t, c.file, "T-1")["check"].(map[string]any)
	require.NotNil(t, chk)
	assert.Contains(t, chk["output"], "turn="+prefix+".1")

	assert.Empty(t, turn.Machine{Prefix: prefix, Slots: 1}.Look().Held, "the turn is given back")
}

// A wait for the turn that runs out is an environment fault: nothing ran, no failed check, the task stays open.
func TestTaskDoneThatGetsNoTurnIsNotAFailedCheck(t *testing.T) {
	prefix := machineTurn(t)
	c := newCheckCrew(t, "done_check: {run: \"touch ran\", turn: true, wait: 1s}\n")
	wt := c.task(t)
	commit(t, wt, "b")
	holdSlot(t, prefix+".1")

	_, _, err := zm(t, c.file, "task", "done", "1")
	require.Error(t, err)
	assert.Equal(t, exitCheckEnv, exitCodeOf(t, err))
	assert.ErrorContains(t, err, "no turn on the machine in 1s of waiting for it, so it did not run")
	assert.ErrorContains(t, err, "the task stays open and no failed check is recorded")
	assert.NoFileExists(t, filepath.Join(wt, "ran"))

	task := readTaskFile(t, c.file, "T-1")
	assert.NotEqual(t, "done", task["state"])

	env, _ := task["check_env"].(map[string]any)
	require.NotNil(t, env)
	assert.Equal(t, "environment", env["kind"])

	shown, _, err := zm(t, c.file, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, shown, "the machine was busy with other checks and test runs, the work was not judged")
}

// task show and doctor say a check that waits for the turn, and how many are ahead of it.
func TestTaskShowSaysACheckWaitsForTheTurn(t *testing.T) {
	prefix := machineTurn(t)
	c := newCheckCrew(t, "done_check: {run: \"true\", turn: true}\n")
	c.task(t)
	holdSlot(t, prefix+".1")

	m := turn.Machine{Prefix: prefix, Slots: 1}
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})

	go func() {
		defer close(done)

		_, _ = m.Take(ctx, turn.Who{Crew: c.file, Task: "T-1"}, time.Minute, nil)
	}()

	t.Cleanup(func() { cancel(); <-done })
	require.Eventually(t, func() bool { return len(m.Look().Waiting) == 1 }, 5*time.Second, 10*time.Millisecond)

	shown, _, err := zm(t, c.file, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, shown, "check: waiting for the machine's test turn since ")
	assert.Contains(t, shown, ", 1 ahead: slot 1 held")

	doc, _, _ := zm(t, c.file, "doctor")
	assert.Contains(t, doc, "1 of this crew's checks waiting, each for 1h at most")
}

func TestCrewCheckWaitNeedsTheTurn(t *testing.T) {
	c := newCheckCrew(t, "done_check: {run: \"true\", wait: 10m}\n")

	_, _, err := zm(t, c.file, "task", "show", "1")
	require.ErrorContains(t, err, "a wait for the machine's turn needs turn: true")
}
