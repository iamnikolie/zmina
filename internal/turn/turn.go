// Package turn is the machine's turn for heavy test runs: one at a time by default, whatever worktree, crew or user
// starts them, taken in order of arrival. make test and make verify take it through tools/testturn, and zmina task done
// takes it for a crew whose done check asks for it, so a make verify inside that check does not wait for itself.
//
// A turn is an exclusive flock(2) on a slot file, <prefix>.<n> (/tmp/zmina-test-turn.1 by default: the lock flock(1)
// takes on Linux and lockf(1) on macOS, so a shell script can hold the same turn). The kernel drops it when its holder
// ends or dies, however it dies. The holder writes who it is into the slot file, for the runs that wait to say.
//
// The order of arrival is a queue of ticket files in <prefix>.queue, named by when each waiter came. A waiter holds a
// flock on its own ticket while it waits, so the ticket of one that died is free and is cleared by the next waiter to
// look; it takes a slot only when fewer runs wait before it than the machine has slots.
package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// The environment a turn is read from and passed down in.
const (
	// EnvTurn names the slot file of a turn a caller holds and passes down to what it runs.
	EnvTurn = "ZMINA_TEST_TURN"
	// EnvSlots is how many heavy runs the machine takes at once; 1 when unset.
	EnvSlots = "ZMINA_TEST_SLOTS"
	// EnvLock is the slot files' prefix; DefaultPrefix when unset.
	EnvLock = "ZMINA_TEST_LOCK"

	DefaultPrefix = "/tmp/zmina-test-turn"
)

// PollEvery is how often a waiter looks again.
var PollEvery = 2 * time.Second

// now is the clock a wait is measured by; tests replace it.
var now = time.Now

// ErrNoTurn is Take's error for a wait that ran out.
var ErrNoTurn = errors.New("no turn")

// Machine is the turn of one machine: its slot files and its queue.
type Machine struct {
	Prefix string
	Slots  int
}

// FromEnv reads the machine's turn from the environment (EnvLock, EnvSlots).
func FromEnv(getenv func(string) string) (Machine, error) {
	m := Machine{Prefix: getenv(EnvLock), Slots: 1}
	if m.Prefix == "" {
		m.Prefix = DefaultPrefix
	}

	if v := getenv(EnvSlots); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return Machine{}, fmt.Errorf("%s=%q: want a whole number of at least 1", EnvSlots, v)
		}

		m.Slots = n
	}

	return m, nil
}

// Who is a run that holds or waits for the turn.
type Who struct {
	PID   int       `json:"pid"`
	Since time.Time `json:"since"`
	Dir   string    `json:"dir,omitempty"`
	Cmd   string    `json:"cmd,omitempty"`
	Crew  string    `json:"crew,omitempty"`
	Task  string    `json:"task,omitempty"`
}

// String is who in a line: pid, what and where, and for how long.
func (w Who) String() string {
	out := "pid " + strconv.Itoa(w.PID)

	if w.Task != "" {
		out += " (the check of " + w.Task
		if w.Crew != "" {
			out += " in " + w.Crew
		}

		out += ")"
	} else if w.Cmd != "" {
		out += " (" + w.Cmd
		if w.Dir != "" {
			out += " in " + w.Dir
		}

		out += ")"
	}

	if !w.Since.IsZero() {
		out += " for " + time.Since(w.Since).Round(time.Second).String()
	}

	return out
}

// Holder is a slot that is held: Who is nil when its holder does not say (a script that took it with flock or lockf).
type Holder struct {
	Slot int
	Who  *Who
}

// Status is the machine's turn as a waiter sees it.
type Status struct {
	Slots   int
	Held    []Holder
	Waiting []Who // in order of arrival
	Ahead   int   // for a waiter: the runs before it, holders and those that came earlier
}

// String says who holds the turn and who waits.
func (s Status) String() string {
	var parts []string

	for _, h := range s.Held {
		if h.Who == nil {
			parts = append(parts, fmt.Sprintf("slot %d held by a run that does not say which", h.Slot))
		} else {
			parts = append(parts, fmt.Sprintf("slot %d held by %s", h.Slot, h.Who))
		}
	}

	if n := len(s.Waiting); n > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting", n))
	}

	if len(parts) == 0 {
		return "free"
	}

	return strings.Join(parts, "; ")
}

// Turn is a turn held: release it, or keep its file open across an exec.
type Turn struct {
	f    *os.File
	Path string
}

// File is the slot file whose lock is the turn.
func (t *Turn) File() *os.File { return t.f }

// Release gives the turn back.
func (t *Turn) Release() error { return t.f.Close() }

func (m Machine) slot(n int) string { return m.Prefix + "." + strconv.Itoa(n) }
func (m Machine) queue() string     { return m.Prefix + ".queue" }

// Take waits for a turn, in order of arrival, until wait passes or ctx is done; progress, when not nil, is called each time
// it looks and finds none. A wait that ran out is ErrNoTurn, with who held the turn.
func (m Machine) Take(ctx context.Context, who Who, wait time.Duration, progress func(Status)) (*Turn, error) {
	if who.PID == 0 {
		who.PID = os.Getpid()
	}

	start := now()
	who.Since = start

	ticket, name, err := m.enqueue(who)
	if err != nil {
		return nil, err
	}

	defer func() {
		_ = os.Remove(filepath.Join(m.queue(), name))
		_ = ticket.Close()
	}()

	for {
		st := m.look(name)

		// The waiters before this one take the free slots first: it goes only when fewer of them wait than slots are free.
		if st.Ahead-len(st.Held) < m.Slots-len(st.Held) {
			t, err := m.takeSlot(who)
			if err != nil || t != nil {
				return t, err
			}
		}

		waited := now().Sub(start)
		if waited >= wait {
			return nil, fmt.Errorf("%w in %s: %s", ErrNoTurn, span(wait), st)
		}

		if progress != nil {
			progress(st)
		}

		timer := time.NewTimer(min(PollEvery, wait-waited))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// Look is the machine's turn as it stands: who holds each slot, who waits. It changes nothing.
func (m Machine) Look() Status { return m.look("") }

// look reads the slots and the queue; mine, when not empty, is the caller's ticket: the waiters before it are counted in
// Ahead, and the tickets of waiters that died are cleared.
func (m Machine) look(mine string) Status {
	st := Status{Slots: m.Slots}

	for n := 1; n <= m.Slots; n++ {
		if h, held := heldBy(m.slot(n)); held {
			st.Held = append(st.Held, Holder{Slot: n, Who: h})
		}
	}

	st.Ahead = len(st.Held)

	names, _ := filepath.Glob(filepath.Join(m.queue(), "*.json"))
	slices.Sort(names)

	for _, p := range names {
		name := filepath.Base(p)

		// The glob matches a dot name too: a ticket still being written, not yet locked, is no dead waiter's.
		if strings.HasPrefix(name, ".") {
			continue
		}

		f, err := openRead(p)
		if err != nil {
			continue
		}

		if unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB) == nil {
			// Nobody holds it: a waiter that died. Only a waiter clears it; Look changes nothing.
			if mine != "" {
				_ = os.Remove(p)
			}

			_ = f.Close()

			continue
		}

		var w Who
		if json.NewDecoder(f).Decode(&w) == nil {
			st.Waiting = append(st.Waiting, w)

			if mine != "" && name < mine {
				st.Ahead++
			}
		}

		_ = f.Close()
	}

	return st
}

// enqueue writes the caller's ticket and holds it: it is locked before it is in the queue, so no one sees it free. Until
// then it is a dot name, which look passes over.
func (m Machine) enqueue(who Who) (*os.File, string, error) {
	dir := m.queue()

	switch err := os.Mkdir(dir, 0o777); {
	case err == nil:
		// Every user's, and sticky: only a ticket's owner removes it. Made here, so its mode is ours to set.
		_ = os.Chmod(dir, 0o777|os.ModeSticky)
	case !errors.Is(err, os.ErrExist):
		return nil, "", fmt.Errorf("the turn's queue: %w", err)
	}

	// A name in a shared directory may be anyone's: a link or a file in its place is refused, never followed.
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return nil, "", fmt.Errorf("the turn's queue %s is not a directory: refused", dir)
	}

	name := fmt.Sprintf("%020d-%d.json", who.Since.UnixNano(), who.PID)
	tmp := filepath.Join(dir, "."+name)

	f, err := os.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o644)
	if err != nil {
		return nil, "", fmt.Errorf("the turn's queue: %w", err)
	}

	b, _ := json.Marshal(who)

	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)

		return nil, "", fmt.Errorf("the turn's queue: %w", err)
	}

	if _, err = f.Write(b); err == nil {
		err = os.Rename(tmp, filepath.Join(dir, name))
	}

	if err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)

		return nil, "", fmt.Errorf("the turn's queue: %w", err)
	}

	return f, name, nil
}

// takeSlot locks the first free slot and writes who holds it. No free slot is (nil, nil).
func (m Machine) takeSlot(who Who) (*Turn, error) {
	for n := 1; n <= m.Slots; n++ {
		p := m.slot(n)

		f, err := openSlot(p)
		if err != nil {
			return nil, err
		}

		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			who.Since = time.Now()
			if b, err := json.Marshal(who); err == nil && f.Truncate(0) == nil {
				_, _ = f.WriteAt(append(b, '\n'), 0) // best effort: a slot file this user may not write still locks
			}

			return &Turn{f: f, Path: p}, nil
		}

		_ = f.Close()

		if !errors.Is(err, unix.EWOULDBLOCK) {
			return nil, fmt.Errorf("lock %s: %w", p, err)
		}
	}

	return nil, nil //nolint:nilnil // no free slot is not an error
}

// openSlot opens a slot file, creating it writable by every user of the machine: the turn is the machine's. The name is
// in a shared directory, so it may be anyone's: a link is never followed, and only a plain file with one name is taken.
// Only a file made here has its mode set.
func openSlot(p string) (*os.File, error) {
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o666)
	if err == nil {
		_ = f.Chmod(0o666) // the umask took bits away

		return f, nil
	}

	if !errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("open %s: %w", p, err)
	}

	// Without blocking: a pipe in the slot's place opens at once, and plain refuses it, instead of waiting for a writer.
	f, err = os.OpenFile(p, os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrPermission) {
		f, err = os.OpenFile(p, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0) // another user's: a lock needs only a descriptor
	}

	if err != nil {
		return nil, fmt.Errorf("open %s: %w (a link or a file this user cannot open is refused)", p, err)
	}

	if err := plain(f); err != nil {
		_ = f.Close()

		return nil, fmt.Errorf("%s: %w", p, err)
	}

	return f, nil
}

// plain refuses what is not a plain file with one name: a device, a pipe, or a hard link to a file elsewhere, which
// writing who holds the turn would overwrite.
func plain(f *os.File) error {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return err
	}

	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
		return errors.New("not a plain file with one name: refused")
	}

	return nil
}

// openRead opens a slot file or a ticket to read and lock, never through a link and without blocking: a pipe in its
// place would wait for a writer for ever. Only a plain file is kept; anything else is refused before it is locked or read.
func openRead(p string) (*os.File, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}

	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		_ = f.Close()

		return nil, fmt.Errorf("%s: %w", p, errNotPlain)
	}

	return f, nil
}

// errNotPlain is a shared name that is there but is not a plain file: a pipe, a device, a directory.
var errNotPlain = errors.New("not a plain file: refused")

// heldBy says whether a slot is held and, when its holder says, by whom. A record whose pid is gone was left by an
// earlier holder: the one now does not say who it is.
func heldBy(p string) (*Who, bool) {
	f, err := openRead(p)
	if err != nil {
		return nil, false
	}

	defer func() { _ = f.Close() }()

	if unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB) == nil {
		return nil, false
	}

	var w Who
	if json.NewDecoder(f).Decode(&w) != nil || w.PID <= 0 || errors.Is(unix.Kill(w.PID, 0), unix.ESRCH) {
		return nil, true
	}

	return &w, true
}

// Held says whether a passed-down turn is held: false for a slot file nobody holds a lock on, a stale value, and for a
// name that is there but is not a plain file (a pipe, a device). One that is not a file it can open is taken on trust:
// the caller holds its turn some other way.
func Held(path string) bool {
	f, err := openRead(path)
	if err != nil {
		return !errors.Is(err, errNotPlain)
	}

	defer func() { _ = f.Close() }()

	return unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB) != nil
}

// ParseWait reads a wait: a Go duration (30m) or whole seconds.
func ParseWait(v string) (time.Duration, error) {
	if n, err := strconv.Atoi(v); err == nil && n >= 0 {
		return time.Duration(n) * time.Second, nil
	}

	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%q: want a duration (30m) or seconds", v)
	}

	return d, nil
}

// Env is env with the turn at path passed down in EnvTurn.
func Env(env []string, path string) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, EnvTurn+"=") })

	return append(out, EnvTurn+"="+path)
}

// span is d as a person writes it: 30m, 90s, 1h, not 30m0s.
func span(d time.Duration) string {
	switch {
	case d == 0:
		return "0s"
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d%time.Second == 0:
		return fmt.Sprintf("%ds", d/time.Second)
	default:
		return d.String()
	}
}

// ErrBusy is TakeAll's error when a heavy run holds a slot or waits for one.
var ErrBusy = errors.New("busy")

// TakeAll takes the whole machine without waiting: every slot from 1 to at least n, and each slot file past n that is
// there, so a run with more slots than the taker's own finds none free either. All or none: a slot held, a run waiting in
// the queue or a slot that cannot be locked, and it gives back what it took and says why (ErrBusy for a run). While they
// are held no heavy run starts on the machine: it waits in the queue. Release gives them all back.
func (m Machine) TakeAll(who Who, n int) (*Turns, error) {
	n = max(n, m.Slots, m.lastSlot())

	if st := (Machine{Prefix: m.Prefix, Slots: n}).Look(); len(st.Held) > 0 || len(st.Waiting) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrBusy, st)
	}

	if who.PID == 0 {
		who.PID = os.Getpid()
	}

	who.Since = time.Now()
	b, _ := json.Marshal(who)
	all := &Turns{}

	for i := 1; i <= n; i++ {
		p := m.slot(i)

		f, err := openSlot(p)
		if err != nil {
			all.Release()

			return nil, err
		}

		if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			_ = f.Close()

			all.Release()

			if errors.Is(err, unix.EWOULDBLOCK) {
				return nil, fmt.Errorf("%w: slot %d was taken meanwhile", ErrBusy, i)
			}

			return nil, fmt.Errorf("lock %s: %w", p, err)
		}

		if f.Truncate(0) == nil {
			_, _ = f.WriteAt(append(b, '\n'), 0) // best effort, as takeSlot
		}

		all.held = append(all.held, &Turn{f: f, Path: p})
	}

	return all, nil
}

// Turns is every slot of the machine held at once (TakeAll).
type Turns struct{ held []*Turn }

// Release gives every slot back.
func (t *Turns) Release() {
	for _, h := range t.held {
		_ = h.Release()
	}

	t.held = nil
}

// lastSlot is the highest slot number whose file is there; 0 for none.
func (m Machine) lastSlot() int {
	names, _ := filepath.Glob(m.Prefix + ".*")

	last := 0

	for _, p := range names {
		if n, err := strconv.Atoi(strings.TrimPrefix(p, m.Prefix+".")); err == nil && n > last {
			last = n
		}
	}

	return last
}

// HoldFiles takes an exclusive lock, without waiting, on each of the files, creating one that is not there: the lock
// files a crew's own scripts hold (flock(1), lockf(1)) while they run a check, each by its fixed name, so a check that
// would start on a slot not yet made finds it held too. A file held by another is ErrBusy, and what was taken is given
// back; so is a name that is not a plain file, or one that cannot be opened. Release gives them back.
func HoldFiles(paths []string) (*Turns, error) {
	all := &Turns{}

	for _, p := range paths {
		f, err := openHold(p)
		if err != nil {
			all.Release()

			return nil, err
		}

		if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			_ = f.Close()

			all.Release()

			if errors.Is(err, unix.EWOULDBLOCK) {
				return nil, fmt.Errorf("%w: %s is held", ErrBusy, p)
			}

			return nil, fmt.Errorf("lock %s: %w", p, err)
		}

		all.held = append(all.held, &Turn{f: f, Path: p})
	}

	return all, nil
}

// openHold opens a hold's lock file to lock, creating it (and its directory) when it is not there; never through a link,
// never a name that is not a plain file.
func openHold(p string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return nil, fmt.Errorf("the directory of %s: %w", p, err)
	}

	f, err := os.OpenFile(p, os.O_RDONLY|os.O_CREATE|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", p, err)
	}

	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		_ = f.Close()

		return nil, fmt.Errorf("%s: %w", p, errNotPlain)
	}

	return f, nil
}
