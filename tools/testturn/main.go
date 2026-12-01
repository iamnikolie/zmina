// Command testturn runs a heavy test command when this machine gives it a turn: one at a time by default, whatever
// worktree it starts in, so five suites started together run one after the other instead of all at once and slowing
// each other's timing tests into the red. make test and make test-fast run their go test step through it:
//
//	go tool testturn go test ./...
//
// The turn is internal/turn's: an exclusive flock(2) on a slot file, /tmp/zmina-test-turn.<n> (the lock flock(1) takes
// on Linux and lockf(1) on macOS), taken in order of arrival with zmina task done's checks. The command runs in this
// process (exec), so the turn is held exactly as long as it runs and the kernel drops it when the command ends or dies,
// however it dies.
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
	"runtime"
	"strings"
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

// execute replaces this process with the command. The turn's descriptor stays open across the exec, so the command
// holds the turn until it ends; its children do not inherit it (Go's exec passes only the standard descriptors, and
// so does any command that opens its own files with close-on-exec).
func execute(args []string, t *turn.Turn) int {
	bin, err := exec.LookPath(args[0])
	if err != nil {
		say("%v", err)
		return 127
	}

	env := os.Environ()

	if t != nil {
		env = turn.Env(env, t.Path)

		if _, err := unix.FcntlInt(t.File().Fd(), unix.F_SETFD, 0); err != nil {
			say("keep %s open across exec: %v", t.Path, err)
			return exitNoTurn
		}
	}

	err = unix.Exec(bin, args, env)
	runtime.KeepAlive(t)
	say("exec %s: %v", bin, err)

	return 126
}

func say(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "testturn: "+format+"\n", a...)
}
