package main

import (
	"bytes"
	"errors"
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

// bin is testturn built once for the tests, which run it as a process: it execs its command.
var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "testturn-")
	if err != nil {
		panic(err)
	}

	bin = filepath.Join(dir, "testturn")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		panic(string(out))
	}

	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// turn runs testturn with only the environment it is given, the slot files under lock.
func turnRun(t *testing.T, lock string, env []string, args ...string) *exec.Cmd {
	t.Helper()

	c := exec.Command(bin, args...)
	c.Env = append([]string{"PATH=" + os.Getenv("PATH"), turn.EnvLock + "=" + lock, envWait + "=10s"}, env...)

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

	c := turnRun(t, lock, []string{envWait + "=1s"}, "true")
	c.Stderr = &stderr
	err := c.Run()

	if got := status(err); got != exitNoTurn {
		t.Fatalf("status %d, want %d; %s", got, exitNoTurn, stderr.String())
	}

	if !strings.Contains(stderr.String(), "no turn in 1s") || !strings.Contains(stderr.String(), "slot 1 held") {
		t.Fatalf("stderr: %s", stderr.String())
	}
}

func TestAWaitingRunSaysWhoHoldsTheTurn(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, "turn")

	holder := turnRun(t, lock, nil, "sleep", "30")
	holder.Dir = dir
	holder.SysProcAttr = &unix.SysProcAttr{Setpgid: true} // its sleep, too, is stopped at the end

	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = unix.Kill(-holder.Process.Pid, unix.SIGKILL); _ = holder.Wait() })
	waitFor(t, func() bool { b, _ := os.ReadFile(lock + ".1"); return len(b) > 0 })

	var stderr bytes.Buffer

	c := turnRun(t, lock, []string{envWait + "=1s"}, "true")
	c.Stderr = &stderr
	_ = c.Run()

	for _, want := range []string{"waiting for the machine's test turn", "slot 1 held by pid", "(sleep 30 in "} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr lacks %q: %s", want, stderr.String())
		}
	}
}

func TestATurnIsFreedWhenItsHolderDies(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "turn")

	holder := turnRun(t, lock, nil, "sleep", "30")
	holder.SysProcAttr = &unix.SysProcAttr{Setpgid: true}

	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = unix.Kill(-holder.Process.Pid, unix.SIGKILL) }) // the sleep it ran

	waitFor(t, func() bool { b, _ := os.ReadFile(lock + ".1"); return len(b) > 0 })

	_ = holder.Process.Signal(os.Kill)
	_ = holder.Wait()

	c := turnRun(t, lock, []string{envWait + "=0"}, "true")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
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

// A command a signal ended says so in the status, as a shell would; SIGTERM sent to testturn alone reaches it.
func TestASignalReachesTheCommandAndItsStatusSaysSo(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "turn")

	if got := status(turnRun(t, lock, nil, "sh", "-c", "kill -TERM $$").Run()); got != 128+int(unix.SIGTERM) {
		t.Fatalf("status %d, want %d", got, 128+int(unix.SIGTERM))
	}

	started := filepath.Join(t.TempDir(), "started")
	c := turnRun(t, lock, nil, "sh", "-c", `: >"$0"; exec sleep 30`, started)
	c.SysProcAttr = &unix.SysProcAttr{Setpgid: true}

	if err := c.Start(); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = unix.Kill(-c.Process.Pid, unix.SIGKILL) })
	waitFor(t, func() bool { _, err := os.Stat(started); return err == nil }) // the command runs: testturn listens

	_ = c.Process.Signal(unix.SIGTERM)

	ended := time.AfterFunc(10*time.Second, func() { _ = unix.Kill(-c.Process.Pid, unix.SIGKILL) })
	err := c.Wait()

	if !ended.Stop() || status(err) != 128+int(unix.SIGTERM) {
		t.Fatalf("SIGTERM did not end the command: %v", err)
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

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()

	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}

	t.Fatal("timed out")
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

			hung := time.AfterFunc(5*time.Second, func() { _ = c.Process.Kill() })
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
