// Package testtmux keeps the tmux servers a package's tests start in a sandbox dir of the run's own, and sees that none
// outlives the run. Only tests import it.
//
// The run's sockets live under one dir in /tmp (a short path: macOS caps a socket's at 104 bytes), its TMUX_TMPDIR.
// The dir carries a marker file the run holds an flock on until it ends. The kernel lets go of the lock however the
// process ends, SIGKILL included, so a marked dir whose lock is free belongs to a run that is gone, and a reused pid
// cannot say otherwise. Each run first sweeps the parent dir for those: it ends every process that holds a socket in
// such a dir (a tmux server daemonizes, so the kill of a test's process group does not reach it) and removes the dir.
// A dir whose lock is held, or that carries no marker, is never touched.
//
// Per-test cleanups stay the first to end a test's server; this is the net under them. When the tests are done, Main
// looks for servers still up in its own dir: each fails the package, by its label (the socket's name), and is ended
// anyway. Servers are found by the socket a process holds open (lsof), never by a command line.
//
// A dir goes only once its run knows no server holds a socket in it. When the servers cannot be listed (lsof missing,
// failing or not answering) or one does not end, the run fails and the dir stays, marked, its lock let go: the next
// run's sweep finds it and tries again. A sweep that cannot clear a dead run's dir leaves it as well, and fails.
package testtmux

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	// prefix starts the name of every sandbox dir.
	prefix = "zt"
	// marker is the file a sandbox dir carries and its run holds locked.
	marker = ".testtmux"
)

var (
	// parent is where the sandbox dirs go; the package's own tests point it elsewhere.
	parent = "/tmp"
	// current is the run's sandbox, set by Main.
	current *sandbox
	// settle is how long a server found up after the tests is given to end by itself (its last session just ended)
	// before it counts as left behind.
	settle = 2 * time.Second
	// lsofWait bounds one lsof run: one that never answers fails the run instead of holding it.
	lsofWait = 30 * time.Second
	// endServer is end; the package's own tests stand in a server that does not end.
	endServer = end
)

// Main runs the package's tests with TMUX_TMPDIR in a sandbox dir of the run's own and returns the exit code: TestMain
// is os.Exit(testtmux.Main(m)). It first ends the servers of dead runs in the same parent dir; after the tests it
// fails the run for each server of its own still up, names it, and ends it.
func Main(m interface{ Run() int }) int {
	_, err := exec.LookPath("tmux")
	haveTmux := err == nil

	if haveTmux {
		if err := sweep(parent); err != nil {
			fmt.Fprintln(os.Stderr, "testtmux:", err)

			return 1
		}
	}

	s, err := open(parent)
	if err != nil {
		fmt.Fprintln(os.Stderr, "testtmux:", err)

		return 1
	}

	_ = os.Setenv("TMUX_TMPDIR", s.dir)
	current = s

	code := m.Run()
	if !s.finish(haveTmux) && code == 0 {
		code = 1
	}

	return code
}

// Dir is a new dir of the test's own in the run's sandbox, short enough for a socket path, for a test that keeps
// tmux sockets apart from the run's (TMUX_TMPDIR=Dir(t)). Main's exit check covers it; it goes when the run ends.
func Dir(t testing.TB) string {
	t.Helper()

	if current == nil {
		t.Fatal("testtmux.Dir: the package's TestMain does not run testtmux.Main")
	}

	dir, err := os.MkdirTemp(current.dir, "d")
	if err != nil {
		t.Fatal(err)
	}

	return dir
}

// sandbox is a run's dir and the open marker that holds its lock.
type sandbox struct {
	dir  string
	lock *os.File
}

// open makes a sandbox dir in parent and locks its marker. The marker is locked under another name and then renamed,
// so a sweep never finds it marked and unlocked.
func open(parent string) (*sandbox, error) {
	dir, err := os.MkdirTemp(parent, prefix)
	if err != nil {
		return nil, err
	}

	f, err := os.Create(filepath.Join(dir, marker+".new"))
	if err == nil {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			err = os.Rename(f.Name(), filepath.Join(dir, marker))
		}
	}

	if err != nil {
		if f != nil {
			_ = f.Close()
		}

		_ = os.RemoveAll(dir)

		return nil, fmt.Errorf("sandbox %s: %w", dir, err)
	}

	return &sandbox{dir: dir, lock: f}, nil
}

// remove removes the dir. The run still holds the lock, so no sweep is in the dir meanwhile.
func (s *sandbox) remove() {
	_ = os.RemoveAll(s.dir)
}

// release lets go of the lock. A dir still there is from then on a dead run's to the next sweep.
func (s *sandbox) release() {
	_ = s.lock.Close()

	if current == s {
		current = nil
	}
}

// finish ends the run's sandbox and says whether the run left nothing behind. With servers it first checks for
// servers of the run still up (check). It removes the dir only when it knows none is left, so a dir it could not clear
// stays, marked, for the next run's sweep; then it lets go of the lock.
func (s *sandbox) finish(servers bool) bool {
	if !servers {
		s.remove()
		s.release()

		return true
	}

	left, err := s.check()
	if err != nil {
		fmt.Fprintf(os.Stderr, "testtmux: %v; %s stays for the next run's sweep\n", err, s.dir)
	} else {
		s.remove()
	}

	s.release()

	return err == nil && left == 0
}

// check ends the servers of the sandbox still up after the tests and names each. It returns how many there were, and
// an error when it could not list them or one did not end: then a server may still hold a socket in the dir.
func (s *sandbox) check() (int, error) {
	left, err := serversIn(s.dir)
	for deadline := time.Now().Add(settle); err == nil && len(left) > 0 && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
		left, err = serversIn(s.dir)
	}

	if err != nil {
		return 0, err
	}

	stuck := 0

	for _, sv := range left {
		if endServer(sv.pid) {
			fmt.Fprintf(os.Stderr, "testtmux: tmux server %q (pid %d) was still up after the tests; ended it\n", sv.label, sv.pid)

			continue
		}

		fmt.Fprintf(os.Stderr, "testtmux: tmux server %q (pid %d) was still up after the tests and did not end\n", sv.label, sv.pid)

		stuck++
	}

	if stuck > 0 {
		return len(left), fmt.Errorf("%d of the run's tmux servers did not end", stuck)
	}

	return len(left), nil
}

// sweep ends the servers of every dead run's sandbox in parent and removes the dir: a dir named as a sandbox, with
// the marker, whose lock it can take. A dir it cannot lock, or without the marker, it leaves alone. A dead run's dir
// whose servers it cannot list, or one of whose servers does not end, it leaves too, and fails: the next sweep tries
// again.
func sweep(parent string) error {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return err
	}

	var stuck []error

	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}

		dir := filepath.Join(parent, e.Name())

		f, err := os.Open(filepath.Join(dir, marker))
		if err != nil {
			continue
		}

		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			_ = f.Close()

			continue
		}

		servers, err := serversIn(dir)
		if err != nil {
			_ = f.Close()

			return fmt.Errorf("%w; %s stays for the next sweep", err, dir)
		}

		ended := true

		for _, sv := range servers {
			if !endServer(sv.pid) {
				stuck = append(stuck, fmt.Errorf("tmux server %q (pid %d) of a dead run in %s did not end; the dir stays for the next sweep", sv.label, sv.pid, dir))
				ended = false
			}
		}

		if ended {
			_ = os.RemoveAll(dir)
		}

		_ = f.Close()
	}

	return errors.Join(stuck...)
}

// server is a process holding a socket in a sandbox dir: a tmux server, by its label (the socket's name).
type server struct {
	label string
	pid   int
}

// serversIn lists the processes, this one aside, that hold a unix socket whose path is under dir.
func serversIn(dir string) ([]server, error) {
	under := []string{filepath.Clean(dir) + string(os.PathSeparator)}
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != filepath.Clean(dir) {
		under = append(under, real+string(os.PathSeparator))
	}

	ctx, cancel := context.WithTimeout(context.Background(), lsofWait)
	defer cancel()

	out, err := exec.CommandContext(ctx, "lsof", "-w", "-U", "-F", "pn").Output()
	if err != nil {
		// lsof exits 1 when it lists nothing.
		var exit *exec.ExitError
		if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return nil, fmt.Errorf("lsof, which finds the tmux servers a run leaves: %w", err)
		}
	}

	var (
		found []server
		seen  = map[int]bool{}
		pid   int
	)

	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}

		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
		case 'n':
			// Linux's lsof follows the path with " type=STREAM".
			name, _, _ := strings.Cut(line[1:], " type=")
			if pid <= 0 || pid == os.Getpid() || seen[pid] || !underAny(name, under) {
				continue
			}

			seen[pid] = true
			found = append(found, server{label: filepath.Base(name), pid: pid})
		}
	}

	return found, sc.Err()
}

func underAny(name string, dirs []string) bool {
	for _, d := range dirs {
		if strings.HasPrefix(name, d) {
			return true
		}
	}

	return false
}

// end stops the process pid, with SIGTERM and then SIGKILL, and says whether it is gone.
func end(pid int) bool {
	_ = syscall.Kill(pid, syscall.SIGTERM)
	if gone(pid, 3*time.Second) {
		return true
	}

	_ = syscall.Kill(pid, syscall.SIGKILL)

	return gone(pid, 3*time.Second)
}

// gone waits up to within for the process pid to be no more.
func gone(pid int, within time.Duration) bool {
	for deadline := time.Now().Add(within); ; {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return true
		}

		if !time.Now().Before(deadline) {
			return false
		}

		time.Sleep(20 * time.Millisecond)
	}
}
