//go:build slow

// The tests that run a real go (go tool testturn, go test) or a terminal's job control in real minutes: building and
// linking under a loaded machine moves what they wait for. They run in make test and make test-slow, not in the fast
// gate (see AGENTS.md, the slow tag).

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/turn"
)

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

	return append(out, append([]string{turn.EnvLock + "=" + lock, envWait + "=1m", "GOTOOLCHAIN=local",
		"GOWORK=off"}, env...)...)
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

	hung := time.AfterFunc(time.Minute, func() { _ = c.Process.Kill() })
	_ = c.Wait()

	if !hung.Stop() {
		t.Fatalf("SIGINT sent to go tool did not end it in 1m; command gone %v, testturn gone %v", gone(cmd), gone(wrapper))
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

	hung := time.AfterFunc(time.Minute, func() { _ = c.Process.Kill() })
	err := c.Wait()

	if !hung.Stop() {
		t.Fatal("SIGTERM did not end testturn in 1m")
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
