package cli

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// PSTimeout is the deadline of ps and lsof, which a beat may run for each role it reads: a ps stuck on a dying process
// must not hold the beat or a command for good. A variable, so tests can shorten it.
var PSTimeout = 5 * time.Second

// ProcList lists the machine's processes: pid, parent and command line (ps -A, POSIX on macOS and Linux; not to a
// terminal, ps does not cut the command line).
func ProcList() ([]shift.Proc, error) {
	out, err := host.RunTool(PSTimeout, false, "ps", "-A", "-o", "pid=,ppid=,args=")
	if err != nil {
		return nil, err
	}

	return parseProcs(string(out)), nil
}

// parseProcs reads ps's pid=,ppid=,args= lines; a line that does not read is left out.
func parseProcs(out string) []shift.Proc {
	var procs []shift.Proc

	for line := range strings.SplitSeq(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}

		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])

		if err1 != nil || err2 != nil {
			continue
		}

		procs = append(procs, shift.Proc{PID: pid, PPID: ppid, Args: strings.Join(f[2:], " ")})
	}

	return procs
}

// ProcCwds reads the working directories of these processes: /proc on Linux, else one lsof call for all of them. A
// process that ended, or one of another user (whose directory this user may not read; a seat runs as this user), is left
// out.
func ProcCwds(pids []int) (map[int]string, error) {
	out := make(map[int]string, len(pids))

	if runtime.GOOS == "linux" {
		for _, pid := range pids {
			d, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd")

			switch {
			case err == nil:
				out[pid] = d
			case errors.Is(err, fs.ErrNotExist), errors.Is(err, fs.ErrPermission):
			default:
				return nil, err
			}
		}

		return out, nil
	}

	list := make([]string, 0, len(pids))
	for _, pid := range pids {
		list = append(list, strconv.Itoa(pid))
	}

	raw, err := host.RunTool(PSTimeout, false, "lsof", "-a", "-d", "cwd", "-p", strings.Join(list, ","), "-Fn")
	// lsof exits 1 when one of the processes asked for had nothing to list: it ended, or is another user's.
	if exit := (*exec.ExitError)(nil); err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return nil, err
	}

	return lsofCwds(string(raw)), nil
}

// lsofCwds reads lsof's -Fn output: a p<pid> line opens each process, its n<name> line is the directory.
func lsofCwds(raw string) map[int]string {
	out := map[int]string{}
	pid := 0

	for line := range strings.SplitSeq(raw, "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "n") && pid > 0 && len(line) > 1:
			out[pid] = line[1:]
		}
	}

	return out
}

// LazyTmux finds tmux the first time a command needs it.
type LazyTmux struct {
	Socket string
	Drop   []string
	// Owner is the crew's tag on the panes it starts (tmux.OwnerTag).
	Owner string

	mu sync.Mutex
	c  *tmux.Client
}

// Client is the tmux Client, made the first time it is found. A tmux that is not found is looked for again at the
// next call: a process that lives long (the courier) must not keep the failure of its first look.
func (l *LazyTmux) Client() (*tmux.Client, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.c != nil {
		return l.c, nil
	}

	c, err := tmux.New(l.Socket)
	if err != nil {
		return nil, err
	}

	c.Drop, c.Owner = l.Drop, l.Owner
	l.c = c

	return l.c, nil
}

func (l *LazyTmux) Probe(name string) (tmux.Pane, error) {
	c, err := l.Client()
	if err != nil {
		return tmux.Pane{}, err
	}

	return c.Probe(name)
}

// Sessions lists the sessions of the crew's tmux server (shift's optional sessionLister): the ticker's look for sessions no role names.
func (l *LazyTmux) Sessions() ([]tmux.SessionInfo, error) {
	c, err := l.Client()
	if err != nil {
		return nil, err
	}

	return c.Sessions()
}

func (l *LazyTmux) Start(name, dir string, env, argv []string) error {
	c, err := l.Client()
	if err != nil {
		return err
	}

	return c.Start(name, dir, env, argv)
}

func (l *LazyTmux) Kill(name string) error {
	c, err := l.Client()
	if err != nil {
		return err
	}

	return c.Kill(name)
}

func (l *LazyTmux) Type(name, text string) error {
	c, err := l.Client()
	if err != nil {
		return err
	}

	return c.Type(name, text)
}

func (l *LazyTmux) TypeLines(name, text string) error {
	c, err := l.Client()
	if err != nil {
		return err
	}

	return c.TypeLines(name, text)
}

func (l *LazyTmux) Keys(name string, keys ...string) error {
	c, err := l.Client()
	if err != nil {
		return err
	}

	return c.Keys(name, keys...)
}

func (l *LazyTmux) Capture(name string, lines int) (string, error) {
	c, err := l.Client()
	if err != nil {
		return "", err
	}

	return c.Capture(name, lines)
}

func (l *LazyTmux) Attached(name string) (bool, error) {
	c, err := l.Client()
	if err != nil {
		return false, err
	}

	return c.Attached(name)
}

func (l *LazyTmux) Prompt(name string) (string, bool, error) {
	c, err := l.Client()
	if err != nil {
		return "", false, err
	}

	return c.Prompt(name)
}

func (l *LazyTmux) Input(name string) (string, string, bool, error) {
	c, err := l.Client()
	if err != nil {
		return "", "", false, err
	}

	return c.Input(name)
}

func (l *LazyTmux) KeepScreens(name string) error {
	c, err := l.Client()
	if err != nil {
		return err
	}

	return c.KeepScreens(name)
}

// InputPane reads a pane's input line by its id (shift's paneInput: the beat's look gave the id).
func (l *LazyTmux) InputPane(id string) (string, string, bool, error) {
	c, err := l.Client()
	if err != nil {
		return "", "", false, err
	}

	return c.InputPane(id)
}

// TakeLook is the beat's look over crew c (shift.TakeLook), taken before the state lock: the state as it reads without
// the lock, then the crew's tmux server and the registry's sessions of what it runs. nil when there is no crew or tmux
// cannot be asked, and the beat takes one under the lock. A state that does not read gives no marks: every role is
// then read live.
func TakeLook(c *crew.Crew) *shift.BeatLook {
	if c == nil {
		return nil
	}

	s := &shift.Shift{Crew: c, Reg: &registry.Registry{Namespace: c.Namespace}}

	if st, err := shift.Read(c.StateDir()); err == nil {
		// As the beat holds it: its roles under their names now (withState).
		st.FoldWas(c.Was())
		s.State = st
	}

	look, err := s.TakeLook(&LazyTmux{Socket: c.Socket(), Drop: c.DropEnv, Owner: tmux.OwnerTag(c.Path)})
	if err != nil {
		return nil
	}

	return look
}

// Look is one look at every session of the crew's server (tmux.Client.Look).
func (l *LazyTmux) Look() (*tmux.Look, error) {
	c, err := l.Client()
	if err != nil {
		return nil, err
	}

	return c.Look()
}

// self is this zmina's executable, for the hooks the roles it starts run; empty when it cannot be found.
// ProcArgs is a process's command line, as ps shows it.
func ProcArgs(pid int) (string, error) {
	out, err := host.RunTool(PSTimeout, false, "ps", "-o", "args=", "-p", strconv.Itoa(pid))

	return strings.TrimSpace(string(out)), err
}

// ProcParent reads a process's parent pid.
func ProcParent(pid int) (int, error) {
	out, err := host.RunTool(PSTimeout, false, "ps", "-o", "ppid=", "-p", strconv.Itoa(pid))
	if err != nil {
		return 0, err
	}

	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// ParentOf is how this run reads a process's parent: the app's fake in tests, else ps.
func (a *App) ParentOf() func(pid int) (int, error) {
	if a.Parent != nil {
		return a.Parent
	}

	return ProcParent
}

// HasTranscript reports whether a Claude conversation is under a namespace (<namespace>/projects/*/<id>.jsonl). A
// namespace with no projects yet has none of them: a conversation recorded elsewhere is not there either.
var HasTranscript = func(ns, id string) bool {
	if filepath.Base(id) != id {
		return false
	}

	// Each project dir by name, never a glob: a namespace path may hold [ ] * ? as plain characters. A listing or a
	// lookup that fails for any reason but absence is no proof either way: claude is left to say.
	dirs, err := os.ReadDir(filepath.Join(ns, "projects"))
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}

	unsure := false

	for _, d := range dirs {
		dir := filepath.Join(ns, "projects", d.Name())

		// Only a project directory can hold a conversation: a file there (.DS_Store), or a link to one, is skipped. A
		// link that cannot be followed is unknown.
		if !d.IsDir() {
			if d.Type()&fs.ModeSymlink == 0 {
				continue
			}

			fi, err := os.Stat(dir)
			if err == nil && !fi.IsDir() || errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				continue
			}

			if err != nil {
				unsure = true

				continue
			}
		}

		_, err := os.Stat(filepath.Join(dir, id+".jsonl"))
		if err == nil {
			return true
		}

		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			unsure = true
		}
	}

	return unsure
}

// SpawnDetached starts this zmina in a session of its own with nothing on stdin, stdout or stderr, so the hook that
// started it returns at once and Claude Code waits for no pipe it holds.
func SpawnDetached(args []string) error {
	bin := Self()
	if bin == "" {
		bin = "zmina"
	}

	c := exec.Command(bin, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := c.Start(); err != nil {
		return err
	}

	return c.Process.Release()
}

// CheckSignals are the signals that end a check along with the command that runs it. A check has a session and process
// group of its own, which none of these reaches by itself: a terminal's interrupt, a pane that is killed (hangup), a
// service stopped or a quit.
var CheckSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

// TryLockFile takes the lock at path without waiting; errBusy when another process holds it. The func lets it go; once is enough,
// and a second call does nothing.
func TryLockFile(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()

		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}

		return nil, err
	}

	var once sync.Once

	return func() {
		once.Do(func() {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			_ = f.Close()
		})
	}, nil
}

// ErrBusy is a lock another process holds.
var ErrBusy = errors.New("another pass is running")

// SignalContext is a context one of sigs ends. Its stop stops listening and says which signal came, nil when none did: the caller,
// having ended what it ran in good order, raises it again (raise), so that the process ends by it as it would have.
func SignalContext(sigs ...os.Signal) (context.Context, func() os.Signal) {
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan os.Signal, 1)
	done := make(chan struct{})
	exited := make(chan struct{})
	got := make(chan os.Signal, 1)

	signal.Notify(ch, sigs...)

	go func() {
		defer close(exited)

		select {
		case sig := <-ch:
			got <- sig

			cancel()
		case <-done:
		}
	}()

	return ctx, func() os.Signal {
		signal.Stop(ch)
		close(done)
		<-exited
		cancel()

		select {
		case sig := <-got:
			return sig
		case sig := <-ch:
			return sig
		default:
			return nil
		}
	}
}

// RaiseWait is how long raise waits for the signal it sent to end the process before it ends the process itself.
const RaiseWait = time.Second

// Raise sends sig to this process again, its handling given back to the default, and does not return: the signal reaches a
// Go process on another thread a while after the kill, and the caller going on meanwhile would run what the signal stops
// (the rest of the tick) and could end with 0. Should the signal not have ended the process within raiseWait, it ends with
// 128+sig, as a shell reports a process a signal ended.
func Raise(sig os.Signal) {
	n, ok := sig.(syscall.Signal)
	if !ok {
		return
	}

	signal.Reset(n)

	_ = syscall.Kill(os.Getpid(), n)

	time.Sleep(RaiseWait)
	os.Exit(128 + int(n))
}
