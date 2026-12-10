//go:build slow

// The tests that run a real go (go tool testturn, go test) or end process groups: signals that reach a command's group,
// guards, a terminal's job control, all in real seconds a loaded machine stretches. They run in make test and make
// test-slow, not in the fast gate (see AGENTS.md, the slow tag).

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iamnikolie/zmina/internal/testtmux"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/turn"
)

// The tests that use tmux keep their servers in testtmux's sandbox, which no server of the run outlives; the fast
// tests start none.
func init() { runTests = func(m *testing.M) int { return testtmux.Main(m) } }

// goWhole waits until the go toolchain the nested go commands use lists its whole standard library. A toolchain still
// being unpacked (right after a bump, or while another run fetches it) fails every go command in it with "cannot find
// package" for a while: the test would fail on that, not on what it proves. Whole, it stays whole.
func goWhole(t *testing.T) {
	t.Helper()

	wholeMu.Lock()
	defer wholeMu.Unlock()

	if whole {
		return
	}

	var out []byte

	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(time.Second) {
		c := exec.Command("go", "list", "std")
		c.Dir = os.TempDir()
		c.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOFLAGS=", "GOWORK=off")

		var err error
		if out, err = c.CombinedOutput(); err == nil {
			whole = true
			return
		}

		if time.Now().After(deadline) {
			t.Fatalf("the go toolchain is not whole 2 minutes on: %v\n%s", err, out)
		}
	}
}

var (
	wholeMu sync.Mutex
	whole   bool
)

// started is a command running, its output in a file (not a pipe: Wait would wait for every process that holds a
// pipe's end, the ones left running too), and ended, closed once it is over.
type started struct {
	cmd   *exec.Cmd
	out   *os.File
	ended chan struct{}
	err   error
}

// start starts c in a process group of its own and, at the end of the test, ends the group.
func start(t *testing.T, c *exec.Cmd) *started {
	t.Helper()

	out, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = out.Close() })

	c.Stdout, c.Stderr = out, out
	c.SysProcAttr = &unix.SysProcAttr{Setpgid: true}

	if err := c.Start(); err != nil {
		t.Fatal(err)
	}

	s := &started{cmd: c, out: out, ended: make(chan struct{})}

	t.Cleanup(func() { _ = unix.Kill(-c.Process.Pid, unix.SIGKILL) })

	go func() { s.err = c.Wait(); close(s.ended) }()

	return s
}

// said is what the command printed so far.
func (s *started) said() string {
	b, _ := os.ReadFile(s.out.Name())
	return string(b)
}

// waitEnd waits up to wait for the command to end and returns how: a command that did not is killed, and the test
// fails with what it printed.
func (s *started) waitEnd(t *testing.T, wait time.Duration, what string) error {
	t.Helper()

	select {
	case <-s.ended:
		return s.err
	case <-time.After(wait):
		_ = unix.Kill(-s.cmd.Process.Pid, unix.SIGKILL)
		<-s.ended
		t.Fatalf("%s: not over within %s; it printed:\n%s", what, wait, s.said())
	}

	return nil
}

// goEnv is this process's environment for a run that builds Go (HOME, the caches, PATH with the toolchain running this
// suite first), with the slot files under lock and no turn passed down: the turn this suite runs under is not the run's.
// The go commands never fetch a toolchain (GOTOOLCHAIN=local): what they build needs none but this one.
func goEnv(lock string, env ...string) []string {
	var out []string

	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !strings.HasPrefix(name, "ZMINA_TEST_") && name != "CI" && name != "GOFLAGS" && name != "GOWORK" {
			out = append(out, kv)
		}
	}

	return append(out, append([]string{turn.EnvLock + "=" + lock, envWait + "=1m", "GOTOOLCHAIN=local",
		"GOWORK=off"}, env...)...)
}

// buildTurn builds testturn as a binary of its own, named as the real one is (a terminal shows that name).
func buildTurn(t *testing.T) string {
	t.Helper()
	goWhole(t)

	out := filepath.Join(t.TempDir(), "testturn")

	c := exec.Command("go", "build", "-o", out, ".")
	c.Env = goEnv(filepath.Join(t.TempDir(), "turn"))

	if b, err := c.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, b)
	}

	return out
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

// waitFor waits up to a minute for ok.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()

	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}

	t.Fatalf("%s: not within a minute", what)
}

// pids reads the pids a command wrote to path, waiting up to wait for it; s, when not nil, is that command: it ending
// first fails the test at once, with what it printed, instead of after the wait.
func pids(t *testing.T, path string, n int, wait time.Duration, s *started) []int {
	t.Helper()

	for deadline := time.Now().Add(wait); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		b, _ := os.ReadFile(path)
		if f := strings.Fields(string(b)); len(f) == n && strings.HasSuffix(string(b), "\n") {
			var out []int

			for _, field := range f {
				p, err := strconv.Atoi(field)
				if err != nil {
					t.Fatalf("%s: %q", path, b)
				}

				out = append(out, p)
			}

			return out
		}

		if s != nil {
			select {
			case <-s.ended:
				t.Fatalf("the command ended before it wrote %d pids to %s (%v); it printed:\n%s", n, path, s.err, s.said())
			default:
			}
		}
	}

	t.Fatalf("no %d pids in %s within %s", n, path, wait)

	return nil
}

// killAtEnd stops each of pids at the end of the test, by its pid.
func killAtEnd(t *testing.T, pids ...int) {
	t.Helper()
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

// A waiting run says who holds the turn: the holder's pid, its command and directory. The waiter waits a minute and is
// ended once it has said it.
func TestAWaitingRunSaysWhoHoldsTheTurn(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, "turn")

	holder := turnRun(t, lock, nil, "sleep", "30")
	holder.Dir = dir

	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}

	// testturn passes the end on to its sleep and gives the turn back.
	t.Cleanup(func() { _ = holder.Process.Signal(unix.SIGTERM); _ = holder.Wait() })
	waitFor(t, "the holder holds the turn", func() bool { b, _ := os.ReadFile(lock + ".1"); return len(b) > 0 })

	waiter := start(t, turnRun(t, lock, nil, "true"))

	want := []string{"waiting for the machine's test turn", "slot 1 held by pid", "(sleep 30 in "}
	waitFor(t, "the waiting run says who holds the turn", func() bool {
		for _, w := range want {
			if !strings.Contains(waiter.said(), w) {
				return false
			}
		}

		return true
	})
}

func TestATurnIsFreedWhenItsHolderDies(t *testing.T) {
	dir := t.TempDir()
	lock, pidFile := filepath.Join(dir, "turn"), filepath.Join(dir, "pid")

	holder := turnRun(t, lock, nil, "sh", "-c", `echo $$ >"$0"; exec sleep 30`, pidFile)
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}

	killAtEnd(t, holder.Process.Pid)
	killAtEnd(t, pids(t, pidFile, 1, time.Minute, nil)...) // the sleep it ran: killing testturn leaves it

	waitFor(t, "the holder holds the turn", func() bool { b, _ := os.ReadFile(lock + ".1"); return len(b) > 0 })

	_ = holder.Process.Signal(os.Kill)
	_ = holder.Wait()

	c := turnRun(t, lock, []string{envWait + "=0"}, "true")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

// A command a signal ended says so in the status, as a shell would; SIGTERM sent to testturn alone reaches it.
func TestASignalReachesTheCommandAndItsStatusSaysSo(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "turn")

	if got := status(turnRun(t, lock, nil, "sh", "-c", "kill -TERM $$").Run()); got != 128+int(unix.SIGTERM) {
		t.Fatalf("status %d, want %d", got, 128+int(unix.SIGTERM))
	}

	ran := filepath.Join(t.TempDir(), "ran")
	r := start(t, turnRun(t, lock, nil, "sh", "-c", `: >"$0"; exec sleep 30`, ran))

	waitFor(t, "the command runs: testturn listens", func() bool { _, err := os.Stat(ran); return err == nil })

	_ = r.cmd.Process.Signal(unix.SIGTERM)

	err := r.waitEnd(t, time.Minute, "SIGTERM did not end the command")
	if status(err) != 128+int(unix.SIGTERM) {
		t.Fatalf("SIGTERM did not end the command: %v", err)
	}
}

// SIGINT and SIGQUIT sent to testturn alone, not by a terminal to its whole group, end its command and give the turn
// back, as they did when testturn exec'd it.
func TestAnInterruptSentToTheRunAloneEndsItsCommand(t *testing.T) {
	for _, sig := range []unix.Signal{unix.SIGINT, unix.SIGQUIT} {
		t.Run(unix.SignalName(sig), func(t *testing.T) {
			dir := t.TempDir()
			lock, pidFile := filepath.Join(dir, "turn"), filepath.Join(dir, "pid")

			r := start(t, turnRun(t, lock, nil, "sh", "-c", `echo $$ >"$0"; exec sleep 30`, pidFile))
			cmd := pids(t, pidFile, 1, time.Minute, r)[0]
			killAtEnd(t, cmd)

			_ = r.cmd.Process.Signal(sig)

			err := r.waitEnd(t, time.Minute, sig.String()+" sent to testturn alone did not end it")

			if got := status(err); got != 128+int(sig) || !gone(cmd) || !turnFree(t, lock) {
				t.Fatalf("status %d (want %d), command gone %v, turn free %v", got, 128+int(sig), gone(cmd), turnFree(t, lock))
			}
		})
	}
}

// The turn is given back only once no guard of a process group the command started apart from its own holds the
// guards file: a guard outlives the command here, and testturn waits for it. The guard holds the file a second, the wait
// for it is up to grace (5 s).
func TestTheTurnWaitsForTheGuardsOfTheCommand(t *testing.T) {
	dir := t.TempDir()
	lock, guardFile := filepath.Join(dir, "turn"), filepath.Join(dir, "guard")

	// The guard is started in the background, and the command ends once it holds the guards file.
	script := `TESTTURN_GUARD="$1" "$0" & until [ -s "$1" ]; do sleep 0.05; done`

	var out bytes.Buffer

	c := turnRun(t, lock, nil, "sh", "-c", script, bin, guardFile)
	c.Stderr = &out

	if err := c.Run(); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}

	if b, _ := os.ReadFile(guardFile); string(b) != "done\n" {
		t.Fatalf("testturn gave the turn back while the guard was at %q: %s", b, out.String())
	}

	if !turnFree(t, lock) {
		t.Fatal("the turn was not given back")
	}
}

// go tool passes a SIGINT sent to it alone on to testturn alone: testturn passes it on to its command.
func TestAnInterruptSentToGoToolEndsTheCommand(t *testing.T) {
	goWhole(t)

	dir := t.TempDir()
	lock, pidFile := filepath.Join(dir, "turn"), filepath.Join(dir, "pid")

	c := exec.Command("go", "tool", "testturn", "sh", "-c", `echo $$ $PPID >"$0"; exec sleep 30`, pidFile)
	c.Env = goEnv(lock)
	r := start(t, c)

	p := pids(t, pidFile, 2, 2*time.Minute, r) // go tool may build testturn first
	cmd, wrapper := p[0], p[1]
	killAtEnd(t, cmd, wrapper)

	_ = c.Process.Signal(unix.SIGINT)

	_ = r.waitEnd(t, time.Minute, "SIGINT sent to go tool did not end it")

	waitFor(t, "testturn is gone", func() bool { return gone(wrapper) })

	if !gone(cmd) || !turnFree(t, lock) {
		t.Fatalf("command gone %v, turn free %v", gone(cmd), turnFree(t, lock))
	}
}

// SIGTERM sent to testturn running go test ends the test binary the go command started too, before the turn is given
// back: the next run never runs beside it.
func TestATerminatedRunEndsItsTestsBeforeGivingTheTurnBack(t *testing.T) {
	bin := buildTurn(t)
	dir := t.TempDir()
	lock, pidFile := filepath.Join(dir, "turn"), filepath.Join(dir, "pid")

	c := exec.Command(bin, "go", "test", "-count=1", "-run", "^TestWait$", ".")
	c.Dir, c.Env = probeModule(t), goEnv(lock, "PROBE_PID="+pidFile)
	r := start(t, c)

	p := pids(t, pidFile, 2, 2*time.Minute, r)
	test, gocmd := p[0], p[1]
	killAtEnd(t, test, gocmd)

	_ = c.Process.Signal(unix.SIGTERM)

	err := r.waitEnd(t, time.Minute, "SIGTERM did not end testturn")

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
	bin := buildTurn(t)

	c, err := tmux.New("testturn-" + strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Skip(err)
	}

	t.Cleanup(func() { tmux.KillServer(c.Socket) })

	dir := t.TempDir()
	lock, pidFile := filepath.Join(dir, "turn"), filepath.Join(dir, "pid")
	env := []string{turn.EnvTurn + "=", "CI=", turn.EnvSlots + "=", turn.EnvLock + "=" + lock, envWait + "=1m",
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

	p := pids(t, pidFile, 2, 2*time.Minute, nil)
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
