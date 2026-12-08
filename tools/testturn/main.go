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
// The command leads a process group, which a signal that ends the run reaches, and SIGKILL after a grace. A process
// group a process of the command starts apart from it (testshard's go commands) is noted in a file ZMINA_TEST_GROUPS
// names (internal/turn's groups file); one the command did not see the end of (testshard was killed) is killed before
// the turn is given back, if its number still names it.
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
	"slices"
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
// opened it, so it is never inherited. The command leads a process group of its own, which supervise looks after. The
// command's exit status is returned, 128+n when signal n ended it.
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

	env := turn.Env(os.Environ(), t.Path)

	groups, err := groupsFile()
	if err != nil {
		say("%v: no process group the command starts apart from its own is ended if it cannot end it", err)
	} else {
		defer func() { _ = os.Remove(groups) }()

		env = append(slices.DeleteFunc(env, func(kv string) bool { return strings.HasPrefix(kv, turn.EnvGroups+"=") }),
			turn.EnvGroups+"="+groups)
	}

	cmd := &exec.Cmd{Path: bin, Args: args, Env: env, Stdin: os.Stdin, Stdout: os.Stdout,
		Stderr: os.Stderr, SysProcAttr: &syscall.SysProcAttr{Setpgid: true}}

	sigs := make(chan os.Signal, 8)
	signal.Notify(sigs, unix.SIGTERM, unix.SIGHUP, unix.SIGINT, unix.SIGQUIT, unix.SIGTSTP, unix.SIGCONT)

	defer signal.Stop(sigs)

	if err := cmd.Start(); err != nil {
		say("start %s: %v", bin, err)
		return 126
	}

	supervise(cmd, sigs)

	if groups != "" {
		sweep(groups)
	}

	runtime.KeepAlive(t)

	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}

	return cmd.ProcessState.ExitCode()
}

// grace is how long the command's group has, once a signal that ends it was passed on, before it is killed; and then
// how long its end is waited for after SIGKILL.
var grace = 5 * time.Second

// supervise waits for the command and passes on the signals this process gets to the command's process group, the one
// it leads, never to another. The command is in no terminal's foreground group: a terminal's Ctrl-C, Ctrl-\ and Ctrl-Z
// reach this process (in its caller's group), and through it the command, as a signal sent to this process alone does.
// SIGTSTP stops the group and then this process, so the shell sees its job stopped with the turn held; SIGCONT (bg, fg)
// continues the group. SIGINT, SIGQUIT, SIGTERM and SIGHUP end the run: each is passed on once (a terminal's Ctrl-C
// under go tool arrives twice, from the terminal and from go tool, and the command is to get it once), then SIGCONT,
// so a stopped group gets it; the turn is kept until no process of the group is left, and a group still there after
// grace is killed. A command that ends on its own is not waited past: a process it left running in its group (a
// daemon) does not keep the turn. A command that reads the terminal is stopped by it (SIGTTIN): go test gives its test
// binaries no terminal input.
func supervise(cmd *exec.Cmd, sigs <-chan os.Signal) {
	group := -cmd.Process.Pid
	exited := make(chan struct{})

	go func() { _ = cmd.Wait(); close(exited) }()

	sent := map[os.Signal]bool{}

	var deadline, poll <-chan time.Time

	for killed := false; ; {
		select {
		case s := <-sigs:
			switch s {
			case unix.SIGTSTP:
				_ = unix.Kill(group, unix.SIGSTOP)
				_ = unix.Kill(os.Getpid(), unix.SIGSTOP)
			case unix.SIGCONT:
				_ = unix.Kill(group, unix.SIGCONT)
			default:
				if !sent[s] {
					sent[s] = true
					_ = unix.Kill(group, s.(syscall.Signal))
					_ = unix.Kill(group, unix.SIGCONT)
				}

				if deadline == nil {
					deadline, poll = time.After(grace), time.Tick(20*time.Millisecond)
				}
			}
		case <-exited:
			if deadline == nil {
				return
			}

			exited = nil
		case <-poll:
			if exited == nil && errors.Is(unix.Kill(group, 0), unix.ESRCH) {
				return
			}
		case <-deadline:
			if killed {
				say("process group %d still there %s after SIGKILL: giving the turn back", -group, grace)

				if exited != nil {
					<-exited
				}

				return
			}

			killed = true
			_ = unix.Kill(group, unix.SIGKILL)
			deadline = time.After(grace)
		}
	}
}

// groupsFile makes the command's groups file, empty, for turn.EnvGroups to name.
func groupsFile() (string, error) {
	f, err := os.CreateTemp("", "zmina-test-groups-")
	if err != nil {
		return "", err
	}

	return f.Name(), f.Close()
}

// sweep kills the process groups the groups file names as started and not ended: a process of the command started
// them apart from the command's group, which is all supervise reaches, and did not see their end (testshard killed
// before it could end its go commands). Each is killed only while its number still names it, never another group by
// that number; then waited for, grace at most, so none outlives the turn.
func sweep(path string) {
	left, err := turn.Left(path)
	if err != nil {
		say("%v", err)
	}

	var killed []turn.Group

	for _, g := range left {
		if !g.Same() {
			continue
		}

		if unix.Kill(-g.ID, unix.SIGKILL) == nil {
			say("process group %d, started by the command and left running, killed", g.ID)

			killed = append(killed, g)
		}
	}

	end := time.Now().Add(grace)

	for _, g := range killed {
		for !errors.Is(unix.Kill(-g.ID, 0), unix.ESRCH) {
			if time.Now().After(end) {
				say("process group %d still there %s after SIGKILL: giving the turn back", g.ID, grace)
				break
			}

			time.Sleep(20 * time.Millisecond)
		}
	}
}

func say(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "testturn: "+format+"\n", a...)
}
