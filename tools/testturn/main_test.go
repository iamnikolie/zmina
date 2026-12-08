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

	"github.com/iamnikolie/zmina/internal/testtmux"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/turn"
)

// bin is testturn built once for the tests, which run it as a process: it execs its command.
var bin string

// TestMain builds testturn once and keeps the tests' tmux sockets in testtmux's sandbox, which no server of the run
// outlives.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "testturn-")
	if err != nil {
		panic(err)
	}

	bin = filepath.Join(dir, "testturn")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		panic(string(out))
	}

	code := testtmux.Main(m)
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

// goEnv is this process's environment for a run that builds Go (HOME, the caches), with the slot files under lock and
// no turn passed down: the turn this suite runs under is not the run's.
func goEnv(lock string, env ...string) []string {
	var out []string

	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(name, "ZMINA_TEST_") && name != "CI" && name != "GOFLAGS" && name != "GOWORK" {
			out = append(out, kv)
		}
	}

	return append(out, append([]string{turn.EnvLock + "=" + lock, envWait + "=10s", "GOTOOLCHAIN=local",
		"GOWORK=off"}, env...)...)
}

// pids reads the pids a command wrote to path, waiting up to wait for it.
func pids(t *testing.T, path string, n int, wait time.Duration) []int {
	t.Helper()

	for deadline := time.Now().Add(wait); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		b, _ := os.ReadFile(path)
		if f := strings.Fields(string(b)); len(f) == n && strings.HasSuffix(string(b), "\n") {
			var out []int

			for _, s := range f {
				p, err := strconv.Atoi(s)
				if err != nil {
					t.Fatalf("%s: %q", path, b)
				}

				out = append(out, p)
			}

			return out
		}
	}

	t.Fatalf("no %d pids in %s within %s", n, path, wait)

	return nil
}

// killAtEnd stops each of pids at the end of the test, by its pid.
func killAtEnd(t *testing.T, pids ...int) {
	t.Cleanup(func() {
		for _, p := range pids {
			_ = unix.Kill(p, unix.SIGCONT)
			_ = unix.Kill(p, unix.SIGKILL)
		}
	})
}

func gone(pid int) bool { return errors.Is(unix.Kill(pid, 0), unix.ESRCH) }

// turnFree says whether a run can take the turn at once.
func turnFree(t *testing.T, lock string) bool {
	t.Helper()

	return turnRun(t, lock, []string{envWait + "=0"}, "true").Run() == nil
}

// probeModule writes a Go module whose TestWait writes its pid and its parent's (the go command) to $PROBE_PID and
// sleeps, as a long test does.
func probeModule(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module probe\n\ngo 1.21\n",
		"probe_test.go": `package probe

import (
	"fmt"
	"os"
	"testing"
	"time"
)

func TestWait(t *testing.T) {
	_ = os.WriteFile(os.Getenv("PROBE_PID"), fmt.Appendf(nil, "%d %d\n", os.Getpid(), os.Getppid()), 0o600)
	time.Sleep(2 * time.Minute)
}
`,
	}

	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

// SIGINT and SIGQUIT sent to testturn alone, not by a terminal to its whole group, end its command and give the turn
// back, as they did when testturn exec'd it.
func TestAnInterruptSentToTheRunAloneEndsItsCommand(t *testing.T) {
	for _, sig := range []unix.Signal{unix.SIGINT, unix.SIGQUIT} {
		t.Run(unix.SignalName(sig), func(t *testing.T) {
			dir := t.TempDir()
			lock, pidFile := filepath.Join(dir, "turn"), filepath.Join(dir, "pid")

			c := turnRun(t, lock, nil, "sh", "-c", `echo $$ >"$0"; exec sleep 30`, pidFile)
			c.SysProcAttr = &unix.SysProcAttr{Setpgid: true}

			if err := c.Start(); err != nil {
				t.Fatal(err)
			}

			killAtEnd(t, c.Process.Pid)

			cmd := pids(t, pidFile, 1, 10*time.Second)[0]
			killAtEnd(t, cmd)

			_ = c.Process.Signal(sig)

			hung := time.AfterFunc(10*time.Second, func() { _ = c.Process.Kill() })
			err := c.Wait()

			if !hung.Stop() {
				t.Fatalf("%v sent to testturn alone did not end it in 10s; its command, pid %d, gone: %v", sig, cmd, gone(cmd))
			}

			if got := status(err); got != 128+int(sig) || !gone(cmd) || !turnFree(t, lock) {
				t.Fatalf("status %d (want %d), command gone %v, turn free %v", got, 128+int(sig), gone(cmd), turnFree(t, lock))
			}
		})
	}
}

// go tool passes a SIGINT sent to it alone on to testturn alone: testturn passes it on to its command.
func TestAnInterruptSentToGoToolEndsTheCommand(t *testing.T) {
	dir := t.TempDir()
	lock, pidFile := filepath.Join(dir, "turn"), filepath.Join(dir, "pid")

	c := exec.Command("go", "tool", "testturn", "sh", "-c", `echo $$ $PPID >"$0"; exec sleep 30`, pidFile)
	c.Env = goEnv(lock)
	c.SysProcAttr = &unix.SysProcAttr{Setpgid: true}

	if err := c.Start(); err != nil {
		t.Fatal(err)
	}

	killAtEnd(t, c.Process.Pid)

	p := pids(t, pidFile, 2, 2*time.Minute) // go tool may build testturn first
	cmd, wrapper := p[0], p[1]
	killAtEnd(t, cmd, wrapper)

	_ = c.Process.Signal(unix.SIGINT)

	hung := time.AfterFunc(10*time.Second, func() { _ = c.Process.Kill() })
	_ = c.Wait()

	if !hung.Stop() {
		t.Fatalf("SIGINT sent to go tool did not end it in 10s; command gone %v, testturn gone %v", gone(cmd), gone(wrapper))
	}

	waitFor(t, func() bool { return gone(wrapper) })

	if !gone(cmd) || !turnFree(t, lock) {
		t.Fatalf("command gone %v, turn free %v", gone(cmd), turnFree(t, lock))
	}
}

// SIGTERM sent to testturn running go test ends the test binary the go command started too, before the turn is given
// back: the next run never runs beside it.
func TestATerminatedRunEndsItsTestsBeforeGivingTheTurnBack(t *testing.T) {
	dir := t.TempDir()
	lock, pidFile := filepath.Join(dir, "turn"), filepath.Join(dir, "pid")

	c := exec.Command(bin, "go", "test", "-count=1", "-run", "^TestWait$", ".")
	c.Dir, c.Env = probeModule(t), goEnv(lock, "PROBE_PID="+pidFile)
	c.SysProcAttr = &unix.SysProcAttr{Setpgid: true}

	if err := c.Start(); err != nil {
		t.Fatal(err)
	}

	killAtEnd(t, c.Process.Pid)

	p := pids(t, pidFile, 2, 2*time.Minute)
	test, gocmd := p[0], p[1]
	killAtEnd(t, test, gocmd)

	_ = c.Process.Signal(unix.SIGTERM)

	hung := time.AfterFunc(20*time.Second, func() { _ = c.Process.Kill() })
	err := c.Wait()

	if !hung.Stop() {
		t.Fatal("SIGTERM did not end testturn in 20s")
	}

	if !gone(test) {
		t.Fatalf("testturn ended (status %d) and gave the turn back while the test binary, pid %d, still runs",
			status(err), test)
	}

	if got := status(err); got != 128+int(unix.SIGTERM) || !gone(gocmd) || !turnFree(t, lock) {
		t.Fatalf("status %d, go command gone %v, turn free %v", got, gone(gocmd), turnFree(t, lock))
	}
}

// At a terminal: Ctrl-Z stops a go test with the turn held, bg and fg resume it, and Ctrl-C then ends it and gives the
// turn back. The terminal is a tmux pane on a server of the test's own, running an interactive sh.
func TestATerminalStopsResumesAndInterruptsARun(t *testing.T) {
	c, err := tmux.New("testturn-" + strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Skip(err)
	}

	t.Cleanup(func() { tmux.KillServer(c.Socket) })

	dir := t.TempDir()
	lock, pidFile := filepath.Join(dir, "turn"), filepath.Join(dir, "pid")
	env := []string{turn.EnvTurn + "=", "CI=", turn.EnvSlots + "=", turn.EnvLock + "=" + lock, envWait + "=10s",
		"GOTOOLCHAIN=local", "GOWORK=off", "GOFLAGS=", "PROBE_PID=" + pidFile, "PS1=$ "}

	if err := c.Start("t", probeModule(t), env, []string{"sh", "-i"}); err != nil {
		t.Fatal(err)
	}

	foreground := func() string {
		out, _ := exec.Command(c.Bin, "-L", c.Socket, "display-message", "-p", "-t", "=t:",
			"#{pane_current_command}").Output()

		return strings.TrimSpace(string(out))
	}
	stopped := func(pid int) bool {
		out, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		return strings.HasPrefix(strings.TrimSpace(string(out)), "T")
	}
	held := func() bool { return !turnFree(t, lock) }
	within := func(what string, ok func() bool) {
		t.Helper()

		for deadline := time.Now().Add(time.Minute); !ok(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				screen, _ := c.Capture("t", 30)
				t.Fatalf("%s: not within a minute; foreground %q, screen:\n%s", what, foreground(), screen)
			}
		}
	}

	within("the shell starts", func() bool { s, _ := c.Capture("t", 5); return strings.Contains(s, "$") })

	shell := foreground() // sh is bash on macOS

	if err := c.Type("t", bin+" go test -count=1 -v -run '^TestWait$' ."); err != nil {
		t.Fatal(err)
	}

	p := pids(t, pidFile, 2, 2*time.Minute)
	test, gocmd := p[0], p[1]
	killAtEnd(t, test, gocmd)

	out, _ := exec.Command("ps", "-o", "ppid=", "-p", strconv.Itoa(gocmd)).Output()
	if wrapper, err := strconv.Atoi(strings.TrimSpace(string(out))); err == nil {
		killAtEnd(t, wrapper)
	}

	within("the run is in the foreground", func() bool { return foreground() == "testturn" })

	_ = c.Keys("t", "C-z")
	within("Ctrl-Z stops the test with the turn held", func() bool { return stopped(test) && foreground() == shell && held() })

	_ = c.Type("t", "bg")
	within("bg resumes the test with the turn held", func() bool { return !stopped(test) && held() })

	_ = c.Type("t", "fg")
	within("fg brings the run back to the foreground", func() bool { return foreground() == "testturn" && !stopped(test) })

	_ = c.Keys("t", "C-c")
	within("Ctrl-C ends the test and gives the turn back", func() bool { return gone(test) && gone(gocmd) && !held() })
}

// A process group the command noted in the groups file and left running (testshard killed before it could end its go
// commands) is killed before the turn is given back, while its number still names it: a group noted with another start
// time than its leader's is a later one under the same number, and is left alone.
func TestAGroupTheCommandLeftIsKilledBeforeTheTurnIsGivenBack(t *testing.T) {
	// The groups' leaders are this test's children, reaped as they end, so a killed group is gone as soon as it ends.
	start := func() (*exec.Cmd, <-chan struct{}) {
		c := exec.Command("sleep", "60")
		c.SysProcAttr = &unix.SysProcAttr{Setpgid: true}

		if err := c.Start(); err != nil {
			t.Fatal(err)
		}

		ended := make(chan struct{})

		go func() { _ = c.Wait(); close(ended) }()

		t.Cleanup(func() { _ = c.Process.Kill(); <-ended })

		return c, ended
	}

	left, leftEnded := start()
	later, laterEnded := start()

	g, err := turn.GroupOf(left.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}

	l, err := turn.GroupOf(later.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}

	l.Start++

	lock := filepath.Join(t.TempDir(), "turn")
	note := fmt.Sprintf(`printf '+%d %d\n+%d %d\n' >>"$%s"`, g.ID, g.Start, l.ID, l.Start, turn.EnvGroups)

	var out bytes.Buffer

	c := turnRun(t, lock, nil, "sh", "-c", note)
	c.Stderr = &out

	if err := c.Run(); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}

	// testturn saw the group gone once this test reaped its leader: the goroutine that did says so a moment later.
	select {
	case <-leftEnded:
	case <-time.After(2 * time.Second):
		t.Fatalf("testturn gave the turn back while the group it was left, %d, still runs: %s", g.ID, out.String())
	}

	select {
	case <-laterEnded:
		t.Fatalf("testturn killed group %d, noted with another start time than its leader's: %s", l.ID, out.String())
	default:
	}

	want := fmt.Sprintf("process group %d, started by the command and left running, killed", g.ID)
	if !strings.Contains(out.String(), want) {
		t.Fatalf("testturn did not say %q: %s", want, out.String())
	}
}
