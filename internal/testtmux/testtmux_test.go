package testtmux

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A child run of this binary (TestChild) is told its parent dir, what to do and where to write its server's pid.
const (
	childParent = "TESTTMUX_CHILD_PARENT"
	childMode   = "TESTTMUX_CHILD_MODE"
	childPid    = "TESTTMUX_CHILD_PID"
)

func TestMain(m *testing.M) {
	if p := os.Getenv(childParent); p != "" {
		parent = p
	}

	os.Exit(Main(m))
}

func TestASandboxIsMarkedAndHeldByALock(t *testing.T) {
	p := Dir(t)

	s, err := open(p)
	require.NoError(t, err)

	f, err := os.Open(filepath.Join(s.dir, marker))
	require.NoError(t, err, "the marker")

	defer func() { _ = f.Close() }()

	require.ErrorIs(t, syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), syscall.EWOULDBLOCK, "the run holds the lock")

	s.close()
	require.NoDirExists(t, s.dir)
	require.NoError(t, syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), "closed, the lock is free")
}

func TestASweepEndsADeadRunsServerAndRemovesItsDir(t *testing.T) {
	needTmux(t)

	p := Dir(t)
	dead := filepath.Join(p, prefix+"dead")
	require.NoError(t, os.Mkdir(dead, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dead, marker), nil, 0o600)) // marked, and nobody holds it

	pid := startServer(t, dead, "dead")

	require.NoError(t, sweep(p))
	require.True(t, gone(pid, 0), "the dead run's server is ended")
	require.NoDirExists(t, dead)
}

func TestASweepLeavesALockedDirAndAnUnmarkedDir(t *testing.T) {
	needTmux(t)

	p := Dir(t)

	live, err := open(p)
	require.NoError(t, err)
	t.Cleanup(live.close)

	unmarked := filepath.Join(p, prefix+"old")
	require.NoError(t, os.Mkdir(unmarked, 0o700))

	livePid := startServer(t, live.dir, "live")
	oldPid := startServer(t, unmarked, "old")

	require.NoError(t, sweep(p))
	require.False(t, gone(livePid, 0), "a live run's server is left")
	require.False(t, gone(oldPid, 0), "a server in an unmarked dir is left")
	require.FileExists(t, filepath.Join(live.dir, marker))
	require.DirExists(t, unmarked)
}

func TestTheNextSandboxEndsAKilledRunsServer(t *testing.T) {
	needTmux(t)

	p := Dir(t)
	pidFile := filepath.Join(p, "pid")

	hang := child(p, "hang", pidFile)
	require.NoError(t, hang.Start())

	var pid int

	var dir string

	require.Eventually(t, func() bool { pid, dir = readPid(pidFile); return pid > 0 }, 30*time.Second, 20*time.Millisecond)
	t.Cleanup(func() { end(pid) })

	require.NoError(t, hang.Process.Kill())

	_ = hang.Wait()

	require.False(t, gone(pid, 0), "the server outlives its run's SIGKILL")
	require.DirExists(t, dir)

	out, err := child(p, "none", "").CombinedOutput()
	require.NoError(t, err, "%s", out)
	require.True(t, gone(pid, 0), "the next sandbox ended the server")
	require.NoDirExists(t, dir)
}

func TestARunThatLeavesItsServerUpFails(t *testing.T) {
	needTmux(t)

	p := Dir(t)
	pidFile := filepath.Join(p, "pid")

	out, err := child(p, "leak", pidFile).CombinedOutput()

	pid, dir := readPid(pidFile)
	require.Positive(t, pid, "%s", out)
	t.Cleanup(func() { end(pid) })

	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit, "%s", out)
	require.NotZero(t, exit.ExitCode())
	require.Contains(t, string(out), `tmux server "child-leak"`)
	require.True(t, gone(pid, 0), "the left server is ended anyway")
	require.NoDirExists(t, dir)
}

// TestChild is the run the tests above start as a child binary: in its own sandbox it starts a server and then hangs
// (to be killed), returns with it up (a leak), or does nothing.
func TestChild(t *testing.T) {
	mode := os.Getenv(childMode)
	if mode == "" {
		t.Skip("a child run of the tests above")
	}

	if mode == "none" {
		return
	}

	pid := startServer(t, os.Getenv("TMUX_TMPDIR"), "child-"+mode)

	tmp := os.Getenv(childPid) + ".new"
	require.NoError(t, os.WriteFile(tmp, fmt.Appendf(nil, "%d %s", pid, current.dir), 0o600))
	require.NoError(t, os.Rename(tmp, os.Getenv(childPid)))

	if mode == "hang" {
		time.Sleep(time.Minute)
	}
}

func child(parent, mode, pidFile string) *exec.Cmd {
	c := exec.Command(os.Args[0], "-test.run=^TestChild$", "-test.count=1", "-test.timeout=2m")
	c.Env = append(os.Environ(), childParent+"="+parent, childMode+"="+mode, childPid+"="+pidFile)

	return c
}

func readPid(file string) (int, string) {
	b, err := os.ReadFile(file)
	if err != nil {
		return 0, ""
	}

	pid, dir, _ := strings.Cut(string(b), " ")
	n, _ := strconv.Atoi(pid)

	return n, dir
}

// startServer starts a tmux server labelled label with its socket in dir and returns its pid. A child run leaves it
// up; the parent's tests end it when they are done.
func startServer(t *testing.T, dir, label string) int {
	t.Helper()

	run := func(args ...string) string {
		c := exec.Command("tmux", append([]string{"-f", "/dev/null", "-L", label}, args...)...)
		c.Env = append(os.Environ(), "TMUX_TMPDIR="+dir, "TMUX=")
		out, err := c.CombinedOutput()
		require.NoError(t, err, "tmux %v: %s", args, out)

		return strings.TrimSpace(string(out))
	}

	run("new-session", "-d", "-s", "s", "sleep 600")

	pid, err := strconv.Atoi(run("display-message", "-p", "#{pid}"))
	require.NoError(t, err)

	if os.Getenv(childMode) == "" {
		t.Cleanup(func() { end(pid) })
	}

	return pid
}

func needTmux(t *testing.T) {
	t.Helper()

	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
}
