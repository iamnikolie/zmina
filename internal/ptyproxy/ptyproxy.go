// Package ptyproxy runs a command on a pty of its own between the terminal this process is on and the command, so what
// the owner types can be looked at on its way in. The terminal goes raw; its input goes through a Filter to the command;
// the command's output goes to the terminal as it comes, untouched; the terminal's size follows. However the run ends,
// the terminal is given back as it was.
package ptyproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/term"
)

// Filter is what the terminal's input passes through on its way to the command.
type Filter interface {
	// Feed takes what the terminal sent in one read and returns what goes on to the command now. It may take its time
	// (ctx ends when the run does) and keep bytes back: Hold says for how long.
	Feed(ctx context.Context, p []byte) []byte
	// Hold is how long what Feed kept back may wait for more input; 0 when it keeps nothing.
	Hold() time.Duration
	// Flush returns what Feed kept back, once Hold has run out with no more input.
	Flush() []byte
}

// ErrNoPty is a run that could not be set up on a pty (no pty to open, no terminal to make raw): nothing has run, and
// the command is still to be run some other way.
var ErrNoPty = errors.New("cannot run on a pty")

// SignalError is a run that ended because this process was told to stop: the command was hung up and the terminal given
// back.
type SignalError struct{ Signal syscall.Signal }

func (e *SignalError) Error() string { return "interrupted (" + e.Signal.String() + ")" }

const (
	// stopWait is how long a command that was hung up has to end before it is killed.
	stopWait = 2 * time.Second
	// drainWait is how long what a command wrote last has to reach the terminal after it ended.
	drainWait = time.Second
	// pumpWait is how long the input side has to end once the run is over.
	pumpWait = 2 * time.Second
)

// Run starts cmd on a pty and bridges it to in and out (the terminal) until cmd ends. in must be a terminal; it is
// made raw for the run, and restored when Run returns, whatever way it returns, a panic of the bridge's own included.
// What cmd's Wait returns is returned as it is (an *exec.ExitError for a command that failed), so a caller reads the
// command's end as it would of Cmd.Run; a bridge that failed, or a signal that stopped this process, ends the command
// and is returned instead. cmd's Stdin, Stdout and Stderr are replaced.
func Run(cmd *exec.Cmd, in *os.File, out io.Writer, filter Filter) error {
	size, err := pty.GetsizeFull(in)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNoPty, err)
	}

	master, slave, err := pty.Open()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNoPty, err)
	}

	defer func() { _ = master.Close() }()

	if err := pty.Setsize(master, size); err != nil {
		_ = slave.Close()

		return fmt.Errorf("%w: %v", ErrNoPty, err)
	}

	fd := int(in.Fd())

	state, err := term.MakeRaw(fd)
	if err != nil {
		_ = slave.Close()

		return fmt.Errorf("%w: %v", ErrNoPty, err)
	}

	// The terminal is given back on every way out of this function (and by the bridge's goroutines through failed): the
	// deferred call also runs for a panic of this goroutine.
	var once sync.Once

	restore := func() { once.Do(func() { _ = term.Restore(fd, state) }) }
	defer restore()

	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}

	cmd.SysProcAttr.Setsid, cmd.SysProcAttr.Setctty = true, true

	// Signals are taken before the command starts: none ends this process with the terminal raw. A write to a closed
	// pipe (stdout gone) is then an error of that write, and ends the run, rather than the process.
	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, syscall.SIGWINCH, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGPIPE)

	defer signal.Stop(sigs)

	if err := cmd.Start(); err != nil {
		_ = slave.Close()

		return err
	}

	_ = slave.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	waited := make(chan error, 1)

	go func() { waited <- cmd.Wait() }()

	failed := make(chan error, 4)
	outDone, pumpDone := make(chan struct{}), make(chan struct{})

	go guard(failed, func() {
		defer close(outDone)

		copyOut(out, master, failed)
	})
	go guard(failed, func() {
		defer close(pumpDone)

		pump(ctx, in, master, filter, failed)
	})

	// The terminal may have changed size since it was read.
	_ = pty.InheritSize(in, master)

	var result error

loop:
	for {
		select {
		case result = <-waited:
			break loop
		case err := <-failed:
			result = err
			_ = stop(cmd, master, waited)

			break loop
		case s := <-sigs:
			if s == syscall.SIGWINCH {
				_ = pty.InheritSize(in, master)

				continue
			}

			if s == syscall.SIGPIPE {
				continue
			}

			result = &SignalError{Signal: s.(syscall.Signal)}
			_ = stop(cmd, master, waited)

			break loop
		}
	}

	// What the command wrote last reaches the terminal before it is given back.
	select {
	case <-outDone:
	case <-time.After(drainWait):
	}

	cancel()

	_ = master.Close()

	select {
	case <-pumpDone:
	case <-time.After(pumpWait):
	}

	restore()

	return result
}

// stop ends a command: hung up (closing the pty does not always do it, a read of it may be holding it open), killed when
// it does not go.
func stop(cmd *exec.Cmd, master *os.File, waited <-chan error) error {
	_ = cmd.Process.Signal(syscall.SIGHUP)
	_ = master.Close()

	select {
	case err := <-waited:
		return err
	case <-time.After(stopWait):
	}

	_ = cmd.Process.Kill()

	return <-waited
}

// guard runs fn; a panic in it is not the end of the process (which would leave the terminal raw) but an error of the run.
func guard(failed chan<- error, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			report(failed, fmt.Errorf("internal error in the terminal bridge: %v\n%s", r, debug.Stack()))
		}
	}()

	fn()
}

func report(failed chan<- error, err error) {
	select {
	case failed <- err:
	default:
	}
}

// copyOut copies the command's output to the terminal until the command's side closes: EOF on macOS, EIO on Linux.
func copyOut(out io.Writer, master *os.File, failed chan<- error) {
	buf := make([]byte, 32<<10)

	for {
		n, err := master.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				report(failed, fmt.Errorf("terminal output: %w", werr))

				return
			}
		}

		if err != nil {
			return
		}
	}
}

// pump takes the terminal's input, read on a goroutine of its own so that a read nobody ends cannot hold the run up,
// through the filter to the command; a hold the filter asked for ends with its Flush.
func pump(ctx context.Context, in *os.File, master *os.File, filter Filter, failed chan<- error) {
	chunks := make(chan []byte)
	closed := make(chan error, 1)

	// This goroutine may stay in Read after the run is over (the process ends right after); it hands nothing on then.
	go guard(failed, func() {
		buf := make([]byte, 32<<10)

		for {
			n, err := in.Read(buf)
			if n > 0 {
				select {
				case chunks <- append([]byte(nil), buf[:n]...):
				case <-ctx.Done():
					return
				}
			}

			if err != nil {
				closed <- err

				return
			}
		}
	})

	send := func(b []byte) bool {
		if len(b) == 0 {
			return true
		}

		if _, err := master.Write(b); err != nil {
			// The command's end closing the pty is the run ending, not a failure.
			if ctx.Err() == nil && !errors.Is(err, os.ErrClosed) {
				report(failed, fmt.Errorf("command input: %w", err))
			}

			return false
		}

		return true
	}

	timer := time.NewTimer(time.Hour)
	defer timer.Stop()

	for {
		var due <-chan time.Time

		if d := filter.Hold(); d > 0 {
			timer.Reset(d)

			due = timer.C
		}

		select {
		case b := <-chunks:
			if !send(filter.Feed(ctx, b)) {
				return
			}
		case <-due:
			if !send(filter.Flush()) {
				return
			}
		case err := <-closed:
			_ = send(filter.Flush())

			report(failed, fmt.Errorf("terminal input: %w", err))

			return
		case <-ctx.Done():
			return
		}
	}
}
