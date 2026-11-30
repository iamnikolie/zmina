// Command testturn runs a heavy test command when this machine gives it a turn: one at a time by default, whatever
// worktree it starts in, so five suites started together run one after the other instead of all at once and slowing
// each other's timing tests into the red. make test and make test-fast run their go test step through it:
//
//	go tool testturn go test ./...
//
// A turn is an exclusive flock(2) on a slot file, /tmp/zmina-test-turn.<n> (the lock flock(1) takes on Linux and
// lockf(1) on macOS). The command runs in this process (exec), so the turn is held exactly as long as it runs and the
// kernel drops it when the command ends or dies, however it dies.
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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	exitNoTurn = 75 // EX_TEMPFAIL: the crew's done check reads it as "could not run"
	exitUsage  = 64 // EX_USAGE

	envTurn  = "ZMINA_TEST_TURN"
	envWait  = "ZMINA_TEST_WAIT"
	envSlots = "ZMINA_TEST_SLOTS"
	envLock  = "ZMINA_TEST_LOCK"

	defaultWait = 30 * time.Minute
	defaultLock = "/tmp/zmina-test-turn"
)

// Seams for the tests.
var (
	pollEvery = 2 * time.Second
	sayEvery  = 5 * time.Minute
)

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
		return execute(args, nil, "")
	}
	if held := os.Getenv(envTurn); held != "" {
		if !stale(held) {
			return execute(args, nil, held)
		}
		say("%s=%s names a turn nobody holds: taking one", envTurn, held)
	}
	wait, err := waitLimit(os.Getenv(envWait))
	if err != nil {
		say("%v", err)
		return exitUsage
	}
	slots, err := slotCount(os.Getenv(envSlots))
	if err != nil {
		say("%v", err)
		return exitUsage
	}
	prefix := os.Getenv(envLock)
	if prefix == "" {
		prefix = defaultLock
	}
	paths := make([]string, slots)
	for i := range paths {
		paths[i] = prefix + "." + strconv.Itoa(i+1)
	}

	start := time.Now()
	var lastSaid time.Time
	for {
		f, path, err := take(paths)
		if err != nil {
			say("%v", err)
			return exitNoTurn
		}
		if f != nil {
			if waited := time.Since(start); !lastSaid.IsZero() {
				say("got the turn after %s", waited.Round(time.Second))
			}
			record(f, args)
			return execute(args, f, path)
		}
		waited := time.Since(start)
		if waited >= wait {
			say("no test turn in %s: %s; exit %d, not a test failure (%s sets the wait)",
				wait, holders(paths), exitNoTurn, envWait)
			return exitNoTurn
		}
		if lastSaid.IsZero() || time.Since(lastSaid) >= sayEvery {
			say("waiting for the machine's test turn (%s=%d, up to %s, waited %s): %s",
				envSlots, slots, wait, waited.Round(time.Second), holders(paths))
			lastSaid = time.Now()
		}
		time.Sleep(min(pollEvery, wait-waited))
	}
}

// take locks the first free slot. No free slot is (nil, "", nil).
func take(paths []string) (*os.File, string, error) {
	for _, p := range paths {
		f, err := openSlot(p)
		if err != nil {
			return nil, "", err
		}
		if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err == nil {
			return f, p, nil
		} else if !errors.Is(err, unix.EWOULDBLOCK) {
			_ = f.Close()
			return nil, "", fmt.Errorf("lock %s: %w", p, err)
		}
		_ = f.Close()
	}
	return nil, "", nil
}

// openSlot opens a slot file, creating it writable by every user of the machine: the turn is the machine's.
func openSlot(p string) (*os.File, error) {
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE, 0o666)
	if err == nil {
		_ = f.Chmod(0o666) // the umask took bits away; only the owner can give them back, so an error is no matter
		return f, nil
	}
	// Another user's file this user may not write: a lock needs only a descriptor.
	if f, rerr := os.Open(p); rerr == nil {
		return f, nil
	}
	return nil, fmt.Errorf("open %s: %w", p, err)
}

// stale says whether a passed-down turn names a slot file nobody holds. A value that is not a file it can open is
// taken on trust: the caller holds its turn some other way.
func stale(held string) bool {
	f, err := os.Open(held)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return false
	}
	_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
	return true
}

// record writes who holds the turn into its slot file, for the runs that wait to say. Best effort: a slot file this
// user may not write still locks.
func record(f *os.File, args []string) {
	dir, _ := os.Getwd()
	b, err := json.Marshal(holder{PID: os.Getpid(), Since: time.Now(), Dir: dir, Cmd: strings.Join(args, " ")})
	if err != nil || f.Truncate(0) != nil {
		return
	}
	_, _ = f.WriteAt(append(b, '\n'), 0)
}

// holder is what a slot file says of the run that holds it.
type holder struct {
	PID   int       `json:"pid"`
	Since time.Time `json:"since"`
	Dir   string    `json:"dir"`
	Cmd   string    `json:"cmd"`
}

// holders says who holds each busy slot and for how long.
func holders(paths []string) string {
	var out []string
	for i, p := range paths {
		var h holder
		b, err := os.ReadFile(p)
		// A record whose pid is gone was left by an earlier holder: this one does not say who it is (the done check).
		if err != nil || json.Unmarshal(b, &h) != nil || h.PID <= 0 || errors.Is(unix.Kill(h.PID, 0), unix.ESRCH) {
			out = append(out, fmt.Sprintf("slot %d held by a run that does not say which (%s)", i+1, p))
			continue
		}
		out = append(out, fmt.Sprintf("slot %d held for %s by pid %d (%s in %s)",
			i+1, time.Since(h.Since).Round(time.Second), h.PID, h.Cmd, h.Dir))
	}
	return strings.Join(out, "; ")
}

// execute replaces this process with the command. The turn's descriptor stays open across the exec, so the command
// holds the turn until it ends; its children do not inherit it (Go's exec passes only the standard descriptors, and
// so does any command that opens its own files with close-on-exec).
func execute(args []string, turn *os.File, path string) int {
	bin, err := exec.LookPath(args[0])
	if err != nil {
		say("%v", err)
		return 127
	}
	env := os.Environ()
	if path != "" {
		env = append(withoutTurn(env), envTurn+"="+path)
	}
	if turn != nil {
		if _, err := unix.FcntlInt(turn.Fd(), unix.F_SETFD, 0); err != nil {
			say("keep %s open across exec: %v", path, err)
			return exitNoTurn
		}
	}
	err = unix.Exec(bin, args, env)
	runtime.KeepAlive(turn)
	say("exec %s: %v", bin, err)
	return 126
}

func withoutTurn(env []string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, envTurn+"=") {
			out = append(out, kv)
		}
	}
	return out
}

func waitLimit(v string) (time.Duration, error) {
	if v == "" {
		return defaultWait, nil
	}
	if n, err := strconv.Atoi(v); err == nil && n >= 0 {
		return time.Duration(n) * time.Second, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%s=%q: want a duration (30m) or seconds", envWait, v)
	}
	return d, nil
}

func slotCount(v string) (int, error) {
	if v == "" {
		return 1, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s=%q: want a whole number of at least 1", envSlots, v)
	}
	return n, nil
}

func say(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "testturn: "+format+"\n", a...)
}
