// Command testturn runs a heavy test command when this machine gives it a turn: one at a time by default, whatever
// worktree it starts in, so five suites started together run one after the other instead of all at once and slowing
// each other's timing tests into the red. make test and make test-fast run their go test step through it:
//
//	go tool testturn go test ./...
//
// The turn is internal/turn's: an exclusive flock(2) on a slot file, /tmp/zmina-test-turn.<n> (the lock flock(1) takes
// on Linux and lockf(1) on macOS), taken in order of arrival with zmina task done's checks. This process holds the turn
// and runs the command as its child, until it ends; the kernel drops the turn when this process ends or dies, however it
// dies. The turn's descriptor is close-on-exec, so neither the command nor anything it starts holds it: a process the
// command leaves running (a test's tmux server, a daemon) cannot keep the machine's turn once the command has ended.
//
// The environment:
//
//   - CI set and not empty: no turn, the command runs at once (CI machines run one suite each).
//   - ZMINA_TEST_TURN: a caller already holds the turn and passes it down (testturn sets it for its command, the
//     crew's done check may set it to the slot file it holds), so a make verify inside it does not wait for itself.
//     A value naming a slot file nobody holds is stale: said, and a turn is taken as usual.
//   - ZMINA_TEST_WAIT: how long to wait for a turn, a Go duration or seconds; 30m by default. A run that does not get
//     one in time exits 75 (EX_TEMPFAIL): could not run, not a test failure.
//   - ZMINA_TEST_SLOTS: how many heavy runs the machine takes at once; 1 by default.
//   - ZMINA_TEST_LOCK: the slot files' prefix; /tmp/zmina-test-turn by default.
//
// A waiting run says which run holds each slot (its pid, command and directory) and for how long. The command's own
// exit status is returned as it is.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/iamnikolie/zmina/internal/turn"
)

const (
	exitNoTurn = 75 // EX_TEMPFAIL: the crew's done check reads it as "could not run"
	exitUsage  = 64 // EX_USAGE

	envWait     = "ZMINA_TEST_WAIT"
	defaultWait = 30 * time.Minute
)

// sayEvery is how often a waiting run says again who holds the turn.
var sayEvery = 5 * time.Minute

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}

	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: testturn [--] command [args...]")
		return exitUsage
	}

	if os.Getenv("CI") != "" {
		return execute(args, nil)
	}

	if held := os.Getenv(turn.EnvTurn); held != "" {
		if turn.Held(held) {
			return execute(args, nil)
		}

		say("%s=%s names a turn nobody holds: taking one", turn.EnvTurn, held)
	}

	wait := defaultWait
	if v := os.Getenv(envWait); v != "" {
		d, err := turn.ParseWait(v)
		if err != nil {
			say("%s=%v", envWait, err)
			return exitUsage
		}

		wait = d
	}

	m, err := turn.FromEnv(os.Getenv)
	if err != nil {
		say("%v", err)
		return exitUsage
	}

	dir, _ := os.Getwd()
	start := time.Now()

	var said time.Time

	t, err := m.Take(context.Background(), turn.Who{Dir: dir, Cmd: strings.Join(args, " ")}, wait, func(st turn.Status) {
		if !said.IsZero() && time.Since(said) < sayEvery {
			return
		}

		say("waiting for the machine's test turn (%s=%d, up to %s, waited %s, %d ahead): %s",
			turn.EnvSlots, m.Slots, wait, time.Since(start).Round(time.Second), st.Ahead, st)

		said = time.Now()
	})

	switch {
	case errors.Is(err, turn.ErrNoTurn):
		say("%v; exit %d, not a test failure (%s sets the wait)", err, exitNoTurn, envWait)
		return exitNoTurn
	case err != nil:
		say("%v", err)
		return exitNoTurn
	}

	if !said.IsZero() {
		say("got the turn after %s", time.Since(start).Round(time.Second))
	}

	return execute(args, t)
}

// execute runs the command. Without a turn it replaces this process (exec). With one, the command runs as a child of
// this process, which keeps the turn until the command ends: the turn's descriptor stays close-on-exec, as internal/turn
// opened it, so it is never inherited. SIGTERM and SIGHUP sent to this process are passed on to the command; SIGINT and
// SIGQUIT, which a terminal sends its whole foreground group, the command gets from the terminal itself. The command's
// exit status is returned, 128+n when signal n ended it.
func execute(args []string, t *turn.Turn) int {
	bin, err := exec.LookPath(args[0])
	if err != nil {
		say("%v", err)
		return 127
	}

	if t == nil {
		err = unix.Exec(bin, args, os.Environ())
		say("exec %s: %v", bin, err)

		return 126
	}

	cmd := &exec.Cmd{Path: bin, Args: args, Env: turn.Env(os.Environ(), t.Path), Stdin: os.Stdin, Stdout: os.Stdout,
		Stderr: os.Stderr}

	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, unix.SIGTERM, unix.SIGHUP, unix.SIGINT, unix.SIGQUIT)

	defer signal.Stop(sigs)

	if err := cmd.Start(); err != nil {
		say("start %s: %v", bin, err)
		return 126
	}

	go func() {
		for s := range sigs {
			if s == unix.SIGTERM || s == unix.SIGHUP {
				_ = cmd.Process.Signal(s)
			}
		}
	}()

	_ = cmd.Wait()

	runtime.KeepAlive(t)

	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}

	return cmd.ProcessState.ExitCode()
}

func say(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "testturn: "+format+"\n", a...)
}
