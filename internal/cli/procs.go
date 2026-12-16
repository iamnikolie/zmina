package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/roleproc"
)

// ParentOf is how this run reads a process's parent: the app's fake in tests, else ps.
func (a *App) ParentOf() func(pid int) (int, error) {
	if a.Parent != nil {
		return a.Parent
	}

	return roleproc.ProcParent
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
