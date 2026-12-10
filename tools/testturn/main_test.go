package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iamnikolie/zmina/internal/turn"
)

// bin is testturn for the tests, which run it as a process: this test binary again, which TestMain makes testturn when
// asMain is set. No go build runs in the fast tests: a build is a real program a loaded machine stretches, and the one
// code is tested either way.
var bin = func() string {
	if self, err := os.Executable(); err == nil {
		return self
	}

	return os.Args[0]
}()

// asMain, set, makes this test binary run testturn's main with the arguments it was given instead of the tests.
const asMain = "TESTTURN_AS_MAIN"

// runTests runs the tests; the slow file puts the tmux sandbox around them.
var runTests = func(m *testing.M) int { return m.Run() }

// TestMain runs this test binary as testturn (asMain) or as a guard (TESTTURN_GUARD names its file), else the tests.
func TestMain(m *testing.M) {
	if f := os.Getenv("TESTTURN_GUARD"); f != "" {
		os.Exit(guardFor(f))
	}

	if os.Getenv(asMain) != "" {
		turn.PollEvery = 50 * time.Millisecond // a handoff between runs is not what the tests wait two seconds for

		os.Exit(run(os.Args[1:]))
	}

	os.Exit(runTests(m))
}

// turn runs testturn with only the environment it is given, the slot files under lock.
func turnRun(t *testing.T, lock string, env []string, args ...string) *exec.Cmd {
	t.Helper()

	c := exec.Command(bin, args...)
	c.Env = append([]string{"PATH=" + os.Getenv("PATH"), asMain + "=1", turn.EnvLock + "=" + lock, envWait + "=1m"}, env...)

	return c
}

func status(err error) int {
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return ee.ExitCode()
	}

	if err != nil {
		return -1
	}

	return 0
}

// hold locks a slot file in this process, as another run (or the done check) would.
func hold(t *testing.T, path string) *os.File {
	t.Helper()

	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o666)
	if err != nil {
		t.Fatal(err)
	}

	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = f.Close() })

	return f
}

func TestRunsStartedTogetherRunOneAfterTheOther(t *testing.T) {
	dir := t.TempDir()
	lock, log := filepath.Join(dir, "turn"), filepath.Join(dir, "log")
	script := `echo "start $1" >>"$2"; sleep 0.5; echo "end $1" >>"$2"`

	var runs []*exec.Cmd

	for _, name := range []string{"a", "b", "c"} {
		c := turnRun(t, lock, nil, "sh", "-c", script, "sh", name, log)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}

		runs = append(runs, c)
	}

	for _, c := range runs {
		if err := c.Wait(); err != nil {
			t.Fatal(err)
		}
	}

	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}

	lines := strings.Fields(strings.ReplaceAll(string(b), "\n", " "))
	if len(lines) != 12 {
		t.Fatalf("log: %q", b)
	}

	// Each start is followed by its own end: no two ran at once.
	for i := 0; i < len(lines); i += 4 {
		if lines[i] != "start" || lines[i+2] != "end" || lines[i+1] != lines[i+3] {
			t.Fatalf("runs overlapped:\n%s", b)
		}
	}
}

func TestARunInsideTheTurnDoesNotWaitForItself(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "turn")

	// The outer run holds the turn; the inner one is told so by ZMINA_TEST_TURN and would otherwise wait 1s and give up.
	c := turnRun(t, lock, []string{envWait + "=1s"}, "sh", "-c", `"$0" sh -c 'echo inner $ZMINA_TEST_TURN'`, bin)

	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	if want := "inner " + lock + ".1\n"; string(out) != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

func TestATurnNotGotInTimeIsNotATestFailure(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "turn")
	hold(t, lock+".1")

	var stderr bytes.Buffer

	c := turnRun(t, lock, []string{envWait + "=100ms"}, "true")
	c.Stderr = &stderr
	err := c.Run()

	if got := status(err); got != exitNoTurn {
		t.Fatalf("status %d, want %d; %s", got, exitNoTurn, stderr.String())
	}

	if !strings.Contains(stderr.String(), "no turn in 100ms") || !strings.Contains(stderr.String(), "slot 1 held") {
		t.Fatalf("stderr: %s", stderr.String())
	}
}

// A command that leaves a process behind (a test's tmux server, a daemon) gives the turn back when it ends: what it
// left running never got the turn's descriptor.
func TestAProcessTheCommandLeavesBehindDoesNotKeepTheTurn(t *testing.T) {
	dir := t.TempDir()
	lock, pidFile := filepath.Join(dir, "turn"), filepath.Join(dir, "pid")

	c := turnRun(t, lock, nil, "sh", "-c", `sleep 30 >/dev/null 2>&1 & echo $! >"$0"`, pidFile)
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = unix.Kill(pid, unix.SIGKILL) })

	if unix.Kill(pid, 0) != nil {
		t.Fatalf("the child it left, pid %d, is not running: the test proves nothing", pid)
	}

	next := turnRun(t, lock, []string{envWait + "=0"}, "true")
	if out, err := next.CombinedOutput(); err != nil {
		t.Fatalf("the next run got no turn while pid %d, left by the last one, runs: %v: %s", pid, err, out)
	}
}

func TestTheCommandsStatusIsReturned(t *testing.T) {
	c := turnRun(t, filepath.Join(t.TempDir(), "turn"), nil, "sh", "-c", "exit 3")
	if got := status(c.Run()); got != 3 {
		t.Fatalf("status %d, want 3", got)
	}
}

func TestCIRunsWithoutATurn(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "turn")
	hold(t, lock+".1")

	c := turnRun(t, lock, []string{"CI=true", envWait + "=0"}, "sh", "-c", `echo "[$ZMINA_TEST_TURN]"`)

	out, err := c.CombinedOutput()
	if err != nil || string(out) != "[]\n" {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestMoreSlotsRunMoreAtOnce(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "turn")
	hold(t, lock+".1")

	c := turnRun(t, lock, []string{turn.EnvSlots + "=2", envWait + "=0"}, "sh", "-c", `echo "$ZMINA_TEST_TURN"`)

	out, err := c.CombinedOutput()
	if err != nil || string(out) != lock+".2\n" {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestAStalePassedDownTurnIsNotTrusted(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "turn")
	stalePath := lock + ".old"

	if err := os.WriteFile(stalePath, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	hold(t, lock+".1")

	var stderr bytes.Buffer

	c := turnRun(t, lock, []string{turn.EnvTurn + "=" + stalePath, envWait + "=0"}, "true")
	c.Stderr = &stderr

	if got := status(c.Run()); got != exitNoTurn {
		t.Fatalf("status %d, want %d (a stale turn must not skip the queue): %s", got, exitNoTurn, stderr.String())
	}

	if !strings.Contains(stderr.String(), "names a turn nobody holds") {
		t.Fatalf("stderr: %s", stderr.String())
	}
}

func TestBadSettingsAreUsageErrors(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "turn")

	for _, env := range []string{envWait + "=soon", turn.EnvSlots + "=0"} {
		if got := status(turnRun(t, lock, []string{env}, "true").Run()); got != exitUsage {
			t.Errorf("%s: status %d, want %d", env, got, exitUsage)
		}
	}
}

// The reviewer's runs: a pipe planted as the slot or as a ticket in the queue, with no wait. The run ends at once,
// refused or run, never blocked.
func TestAPipeInTheSharedNamesDoesNotHangTheRun(t *testing.T) {
	for _, tc := range []struct {
		name string
		pipe func(lock string) string
		want int
		out  string
	}{
		{"slot", func(lock string) string { return lock + ".1" }, exitNoTurn, ""},
		{"ticket", func(lock string) string {
			if err := os.Mkdir(lock+".queue", 0o777); err != nil {
				t.Fatal(err)
			}

			return filepath.Join(lock+".queue", "00000000000000000001-1.json")
		}, 0, "ran\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lock := filepath.Join(t.TempDir(), "turn")

			pipe := tc.pipe(lock)
			if err := unix.Mkfifo(pipe, 0o666); err != nil {
				t.Fatal(err)
			}

			var stdout, stderr bytes.Buffer

			c := turnRun(t, lock, []string{envWait + "=0"}, "sh", "-c", "echo ran")
			c.Stdout, c.Stderr = &stdout, &stderr

			if err := c.Start(); err != nil {
				t.Fatal(err)
			}

			hung := time.AfterFunc(30*time.Second, func() { _ = c.Process.Kill() })
			err := c.Wait()

			if !hung.Stop() {
				t.Fatalf("the run blocked on a pipe as the %s and was killed: %s", tc.name, stderr.String())
			}

			if got := status(err); got != tc.want || stdout.String() != tc.out {
				t.Fatalf("status %d, out %q; want %d, %q; stderr: %s", got, stdout.String(), tc.want, tc.out, stderr.String())
			}
		})
	}
}

// guardFor is this test binary run as a guard (TESTTURN_GUARD names its file): it holds the guards file as testshard's
// guard does, writes "held" to its file, holds it for a second and writes "done" just before it ends.
func guardFor(file string) int {
	f, err := turn.Guard()
	if err != nil || f == nil {
		_ = os.WriteFile(file, fmt.Appendf(nil, "no guard: %v\n", err), 0o600)
		return 1
	}

	_ = os.WriteFile(file, []byte("held\n"), 0o600)

	time.Sleep(time.Second)

	_ = os.WriteFile(file, []byte("done\n"), 0o600)

	return 0
}
