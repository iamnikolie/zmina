package cmd

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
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

// helperTaskDone is set for this test binary run again as a separate zmina task done, which a test then kills.
const helperTaskDone = "ZMINA_TEST_HELPER_TASK_DONE"

func TestHelperTaskDoneProcess(t *testing.T) {
	crewFile := os.Getenv(helperTaskDone)
	if crewFile == "" {
		t.Skip("run by TestKillingTaskDoneFreesTheTurnItsCheckRunsIn")
	}

	root := NewRoot(os.Stdout, os.Stderr)
	root.SetArgs([]string{"--crew", crewFile, "task", "done", "1"})
	_ = root.Execute()

	os.Exit(0)
}

// The turn is the zmina's that took it, not the check's: a task done killed outright leaves its check running, and the
// turn is free at once. A rare overlap with the next run is the price; a turn kept by whatever the check left running
// would stall every run after it (TestADoneCheckLeavesNoTurnWithWhatItLeftRunning).
func TestKillingTaskDoneFreesTheTurnItsCheckRunsIn(t *testing.T) {
	prefix := machineTurn(t)
	dir := t.TempDir()
	marker := filepath.Join(dir, "check.pid")

	c := newCheckCrew(t, "done_check: {run: \"echo $$ > "+marker+"; sleep 30\", timeout: 1m, turn: true}\n")
	commit(t, c.task(t), "b")

	td := exec.Command(os.Args[0], "-test.run=^TestHelperTaskDoneProcess$")
	td.Env = append(os.Environ(), helperTaskDone+"="+c.file)
	require.NoError(t, td.Start())

	var check int

	require.Eventually(t, func() bool {
		b, _ := os.ReadFile(marker)
		check, _ = strconv.Atoi(strings.TrimSpace(string(b)))

		return check > 0
	}, 20*time.Second, 20*time.Millisecond)

	t.Cleanup(func() { _ = syscall.Kill(-check, syscall.SIGKILL) }) // the check runs in a process group of its own

	require.NoError(t, td.Process.Signal(syscall.SIGKILL))
	_ = td.Wait()

	require.NoError(t, syscall.Kill(check, 0), "the check outlives the zmina that ran it")
	assert.False(t, turn.Held(prefix+".1"), "and it does not hold the turn")

	tk, err := turn.Machine{Prefix: prefix, Slots: 1}.Take(context.Background(), turn.Who{}, 0, nil)
	require.NoError(t, err, "a second run gets the turn at once")
	require.NoError(t, tk.Release())
}

// helperDetached is set for this test binary run again by a check as a child that leaves the check's process group.
const helperDetached = "ZMINA_TEST_HELPER_DETACHED"

// TestHelperDetachedProcess moves into a session of its own (out of the reach of the kill of the check's group, as a
// test's tmux server does), writes its pid to the marker file named in helperDetached and waits to be killed.
func TestHelperDetachedProcess(t *testing.T) {
	marker := os.Getenv(helperDetached)
	if marker == "" {
		t.Skip("run by TestADoneCheckLeavesNoTurnWithWhatItLeftRunning")
	}

	said := strconv.Itoa(os.Getpid())
	if _, err := syscall.Setsid(); err != nil {
		said = "setsid: " + err.Error()
	}

	tmp := marker + ".tmp"
	if os.WriteFile(tmp, []byte(said), 0o600) == nil {
		_ = os.Rename(tmp, marker)
	}

	time.Sleep(time.Minute)
	os.Exit(0)
}

// zmina holds the check's turn itself and passes the check no descriptor of it: a process the check leaves running in a
// session of its own (a test's tmux server that outlived its test) does not keep the turn once the check has ended.
func TestADoneCheckLeavesNoTurnWithWhatItLeftRunning(t *testing.T) {
	prefix := machineTurn(t)
	marker := filepath.Join(t.TempDir(), "child.pid")

	t.Cleanup(func() {
		if b, err := os.ReadFile(marker); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})

	self, err := os.Executable()
	require.NoError(t, err)

	// The check starts the helper in the background and ends once the helper has left its group and said its pid, or
	// has died.
	run := helperDetached + "='" + marker + "' '" + self + "' -test.run='^TestHelperDetachedProcess$' " +
		"</dev/null >/dev/null 2>&1 & h=$!; while [ ! -s '" + marker + "' ] && kill -0 $h; do sleep 0.05; done"
	c := newCheckCrew(t, "done_check: {run: \""+run+"\", timeout: 1m, turn: true}\n")
	commit(t, c.task(t), "b")

	_, errOut, err := zm(t, c.file, "task", "done", "1")
	require.NoError(t, err, errOut)

	b, err := os.ReadFile(marker)
	require.NoError(t, err)

	child, err := strconv.Atoi(strings.TrimSpace(string(b)))
	require.NoError(t, err, "the helper says: %s", b)
	require.Positive(t, child)
	require.NoError(t, syscall.Kill(child, 0), "the check left its child running")

	tk, err := turn.Machine{Prefix: prefix, Slots: 1}.Take(context.Background(), turn.Who{}, 0, nil)
	require.NoError(t, err, "the turn is free once the check has ended, whatever it left running")
	require.NoError(t, tk.Release())
}
