package turn

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestMain(m *testing.M) {
	PollEvery = 10 * time.Millisecond

	os.Exit(m.Run())
}

func machine(t *testing.T, slots int) Machine {
	t.Helper()

	return Machine{Prefix: filepath.Join(t.TempDir(), "turn"), Slots: slots}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()

	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}

	t.Fatal("timed out")
}

// receive is the next value on ch, or a failure when none comes in a while: a waiter that never answers fails the test
// instead of hanging it.
func receive(t *testing.T, ch <-chan string) string {
	t.Helper()

	select {
	case v := <-ch:
		return v
	case <-time.After(30 * time.Second):
		t.Fatal("no answer from a waiter")

		return ""
	}
}

func TestTurnsAreTakenInOrderOfArrival(t *testing.T) {
	m := machine(t, 1)
	ctx := context.Background()

	first, err := m.Take(ctx, Who{Cmd: "first"}, time.Second, nil)
	if err != nil || first == nil {
		t.Fatalf("%v, %v", first, err)
	}

	got := make(chan string, 3)

	var released sync.WaitGroup

	for i, name := range []string{"a", "b", "c"} {
		released.Add(1)

		go func() {
			defer released.Done()

			tr, err := m.Take(ctx, Who{Cmd: name}, 10*time.Second, nil)
			if err != nil {
				got <- "error " + err.Error()
				return
			}

			got <- name

			time.Sleep(30 * time.Millisecond)

			_ = tr.Release()
		}()

		waitFor(t, func() bool { return len(m.Look().Waiting) == i+1 })
	}

	st := m.Look()
	if len(st.Held) != 1 || st.Held[0].Who == nil || st.Held[0].Who.Cmd != "first" || len(st.Waiting) != 3 {
		t.Fatalf("look: %+v", st)
	}

	_ = first.Release()

	var order []string
	for range 3 {
		order = append(order, receive(t, got))
	}

	if strings.Join(order, " ") != "a b c" {
		t.Fatalf("order %v, want a b c", order)
	}

	released.Wait()

	if st := m.Look(); len(st.Held) != 0 || len(st.Waiting) != 0 {
		t.Fatalf("after all: %+v", st)
	}
}

func TestAWaitThatRunsOutSaysWhoHeldTheTurn(t *testing.T) {
	m := machine(t, 1)

	held, err := m.Take(context.Background(), Who{Task: "T-1", Crew: "acme"}, time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = held.Release() }()

	// The wait runs out by the test's clock once the waiter has looked, not by a real one: a loaded machine can spend any
	// fixed wait on the first look and give up before it says what it saw.
	start, looks := time.Now(), 0
	keep := now
	now = func() time.Time { return start.Add(time.Duration(looks) * time.Minute) }

	t.Cleanup(func() { now = keep })

	var looked Status

	_, err = m.Take(context.Background(), Who{Cmd: "go test"}, time.Minute, func(st Status) { looked = st; looks++ })
	if !errors.Is(err, ErrNoTurn) || !strings.Contains(err.Error(), "the check of T-1 in acme") {
		t.Fatalf("err %v", err)
	}

	if looked.Ahead != 1 {
		t.Fatalf("ahead %d, want 1", looked.Ahead)
	}

	if names, _ := filepath.Glob(filepath.Join(m.queue(), "*")); len(names) != 0 {
		t.Fatalf("a waiter that gave up left its ticket: %v", names)
	}
}

func TestAWaiterThatDiedIsNotWaitedFor(t *testing.T) {
	m := machine(t, 1)

	// A ticket nobody holds, older than any waiter: one that died while it waited.
	if err := os.MkdirAll(m.queue(), 0o777); err != nil {
		t.Fatal(err)
	}

	dead := filepath.Join(m.queue(), "00000000000000000001-1.json")
	if err := os.WriteFile(dead, []byte(`{"pid":1}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if st := m.Look(); len(st.Waiting) != 0 {
		t.Fatalf("a dead waiter is listed: %+v", st)
	}

	tr, err := m.Take(context.Background(), Who{}, time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}

	_ = tr.Release()

	if _, err := os.Stat(dead); !os.IsNotExist(err) {
		t.Fatalf("the dead ticket is still there: %v", err)
	}
}

func TestASlotHeldByAScriptIsWaitedFor(t *testing.T) {
	m := machine(t, 2)

	// flock(1) or lockf(1) on slot 1: a lock with no record.
	f, err := os.OpenFile(m.slot(1), os.O_RDWR|os.O_CREATE, 0o666)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}

	tr, err := m.Take(context.Background(), Who{}, time.Second, nil)
	if err != nil || tr.Path != m.slot(2) {
		t.Fatalf("%v, %v", tr, err)
	}

	defer func() { _ = tr.Release() }()

	if !Held(tr.Path) || Held(m.slot(3)+".none") == false {
		t.Fatal("Held")
	}

	st := m.Look()
	if len(st.Held) != 2 || st.Held[0].Who != nil || !strings.Contains(st.String(), "slot 1 held by a run that does not say which") {
		t.Fatalf("look: %+v %s", st, st)
	}
}

func TestAStaleTurnIsNotHeld(t *testing.T) {
	p := filepath.Join(t.TempDir(), "turn.1")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if Held(p) {
		t.Fatal("a slot file nobody locks is held")
	}
}

func TestATakeIsStoppedByItsContext(t *testing.T) {
	m := machine(t, 1)

	held, _ := m.Take(context.Background(), Who{}, time.Second, nil)
	defer func() { _ = held.Release() }()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()

	if _, err := m.Take(ctx, Who{}, time.Hour, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
}

func TestFromEnvAndParseWait(t *testing.T) {
	env := map[string]string{EnvSlots: "3"}

	m, err := FromEnv(func(k string) string { return env[k] })
	if err != nil || m.Slots != 3 || m.Prefix != DefaultPrefix {
		t.Fatalf("%+v %v", m, err)
	}

	env[EnvSlots] = "0"
	if _, err := FromEnv(func(k string) string { return env[k] }); err == nil {
		t.Fatal("0 slots accepted")
	}

	for in, want := range map[string]time.Duration{"90": 90 * time.Second, "2m": 2 * time.Minute, "0": 0} {
		if got, err := ParseWait(in); err != nil || got != want {
			t.Errorf("ParseWait(%q) = %v, %v; want %v", in, got, err, want)
		}
	}

	if _, err := ParseWait("soon"); err == nil {
		t.Fatal("soon accepted")
	}
}

// A slot or a queue name in shared /tmp may be anyone's: a link put there is refused, and what it points at is left
// as it was, its bytes and its mode.
func TestLinksInTheSharedNamesAreNotFollowed(t *testing.T) {
	m := machine(t, 1)
	dir := t.TempDir()

	sentinel := filepath.Join(dir, "private")
	if err := os.WriteFile(sentinel, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(sentinel, m.slot(1)); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Take(context.Background(), Who{}, 0, nil); err == nil {
		t.Fatal("a slot that is a link was taken")
	}

	b, _ := os.ReadFile(sentinel)
	fi, _ := os.Stat(sentinel)

	if string(b) != "secret" || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the link's target changed: %q %v", b, fi.Mode())
	}

	// A hard link to a file elsewhere is no slot either.
	_ = os.Remove(m.slot(1))
	if err := os.Link(sentinel, m.slot(1)); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Take(context.Background(), Who{}, 0, nil); err == nil {
		t.Fatal("a slot that is a hard link was taken")
	}

	if b, _ := os.ReadFile(sentinel); string(b) != "secret" {
		t.Fatalf("the hard link's file changed: %q", b)
	}

	// The queue as a link to a private directory.
	m = machine(t, 1)
	private := filepath.Join(dir, "queue")

	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(private, m.queue()); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Take(context.Background(), Who{}, 0, nil); err == nil {
		t.Fatal("a queue that is a link was used")
	}

	if fi, _ := os.Stat(private); fi.Mode().Perm() != 0o700 {
		t.Fatalf("the private directory's mode changed: %v", fi.Mode())
	}

	if names, _ := os.ReadDir(private); len(names) != 0 {
		t.Fatalf("a ticket was written through the link: %v", names)
	}
}

// With two slots and one still held, a waiter that came later does not take the free slot before one that came first.
func TestAFreeSlotGoesToTheWaiterThatCameFirst(t *testing.T) {
	m := machine(t, 2)
	ctx := context.Background()

	one, _ := m.Take(ctx, Who{Cmd: "one"}, time.Second, nil)
	two, _ := m.Take(ctx, Who{Cmd: "two"}, time.Second, nil)

	defer func() { _ = one.Release() }()

	old := PollEvery
	PollEvery = 300 * time.Millisecond // the older waiter sleeps between looks: the newer must not slip in

	t.Cleanup(func() { PollEvery = old })

	// The waiters end before PollEvery is put back and before the next test starts.
	var waiters sync.WaitGroup
	t.Cleanup(waiters.Wait)

	got := make(chan string, 2)
	take := func(name string) {
		defer waiters.Done()

		tr, err := m.Take(ctx, Who{Cmd: name}, 10*time.Second, nil)
		if err != nil {
			got <- name + ": " + err.Error()
			return
		}

		got <- name

		time.Sleep(100 * time.Millisecond)

		_ = tr.Release()
	}

	waiters.Add(1)

	go take("older")
	waitFor(t, func() bool { return len(m.Look().Waiting) == 1 })

	_ = two.Release()

	waiters.Add(1)

	go take("newer")

	if first := receive(t, got); first != "older" {
		t.Fatalf("%s took the free slot before the waiter that came first", first)
	}

	if second := receive(t, got); second != "newer" {
		t.Fatalf("second %s", second)
	}
}

// A ticket is a dot name until it is locked and in the queue. A waiter that looks in that moment finds it unlocked: it
// must pass it over, not clear it as a dead waiter's, or the newcomer's rename fails and its Take errs.
func TestATicketBeingWrittenIsNotCleared(t *testing.T) {
	m := machine(t, 1)

	if err := os.Mkdir(m.queue(), 0o777); err != nil {
		t.Fatal(err)
	}

	// Made, not yet locked: enqueue between its open and its flock.
	writing := filepath.Join(m.queue(), ".00000000000000000002-1.json")
	if err := os.WriteFile(writing, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	tr, err := m.Take(context.Background(), Who{}, time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}

	_ = tr.Release()

	if _, err := os.Stat(writing); err != nil {
		t.Fatalf("a ticket still being written was cleared: %v", err)
	}
}

// A pipe planted as a slot or as a ticket in the shared queue is refused or passed over at once: opening one to read
// would wait for a writer for ever, before any deadline.
func TestAPipeInTheSharedNamesDoesNotBlock(t *testing.T) {
	// returns runs f and fails when it has not returned in a while; a writer on the pipes then frees an old build's open.
	returns := func(t *testing.T, what string, pipes []string, f func()) {
		t.Helper()

		done := make(chan struct{})

		go func() {
			defer close(done)
			f()
		}()

		select {
		case <-done:
		case <-time.After(5 * time.Second):
			for _, p := range pipes {
				if w, err := os.OpenFile(p, os.O_WRONLY|unix.O_NONBLOCK, 0); err == nil {
					_ = w.Close()
				}
			}

			t.Fatalf("%s: blocked on a pipe", what)
		}
	}

	t.Run("slot", func(t *testing.T) {
		m := machine(t, 1)
		if err := unix.Mkfifo(m.slot(1), 0o666); err != nil {
			t.Fatal(err)
		}

		returns(t, "Look", []string{m.slot(1)}, func() { m.Look() })

		var err error

		returns(t, "Take", []string{m.slot(1), m.slot(1)}, func() {
			var tn *Turn
			if tn, err = m.Take(context.Background(), Who{}, 0, nil); tn != nil {
				_ = tn.Release()
			}
		})

		if err == nil || !strings.Contains(err.Error(), "refused") {
			t.Fatalf("a pipe as the slot: %v, want it refused", err)
		}

		returns(t, "Held", []string{m.slot(1)}, func() {
			if Held(m.slot(1)) {
				t.Error("a pipe passed down as the turn is taken as held")
			}
		})
	})

	t.Run("ticket", func(t *testing.T) {
		m := machine(t, 1)
		if err := os.Mkdir(m.queue(), 0o777); err != nil {
			t.Fatal(err)
		}

		ticket := filepath.Join(m.queue(), "00000000000000000001-1.json")
		if err := unix.Mkfifo(ticket, 0o666); err != nil {
			t.Fatal(err)
		}

		returns(t, "Look", []string{ticket}, func() {
			if st := m.Look(); len(st.Waiting) != 0 {
				t.Errorf("a pipe is counted as a waiter: %v", st)
			}
		})

		returns(t, "Take", []string{ticket, ticket}, func() {
			tn, err := m.Take(context.Background(), Who{}, 0, nil)
			if err != nil {
				t.Errorf("a pipe in the queue kept the free turn: %v", err)
				return
			}

			_ = tn.Release()
		})
	})
}

// flockFile holds an exclusive lock on p as flock(1) or lockf(1) would, until the test ends or the returned func runs.
func flockFile(t *testing.T, p string) func() {
	t.Helper()

	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE, 0o666)
	if err != nil {
		t.Fatal(err)
	}

	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = f.Close() })

	return func() { _ = f.Close() }
}

// TakeAll takes every slot or none: a slot held past the taker's own count, or a run waiting, and it holds nothing; free,
// it holds at least n slots, so a run with more slots than the machine's own waits too, until Release.
func TestTakeAllTakesEverySlotOrNone(t *testing.T) {
	m := machine(t, 1)
	wide := Machine{Prefix: m.Prefix, Slots: 4}

	free := flockFile(t, m.slot(3))

	if _, err := m.TakeAll(Who{}, 2); !errors.Is(err, ErrBusy) || !strings.Contains(err.Error(), "slot 3 held") {
		t.Fatalf("slot 3 held: %v", err)
	}

	if st := wide.Look(); len(st.Held) != 1 {
		t.Fatalf("a busy TakeAll left slots held: %s", st)
	}

	free()

	all, err := m.TakeAll(Who{Cmd: "trim"}, 4)
	if err != nil {
		t.Fatal(err)
	}

	if st := wide.Look(); len(st.Held) != 4 || st.Held[3].Who == nil || st.Held[3].Who.Cmd != "trim" {
		t.Fatalf("all four held, each saying who: %s", st)
	}

	if _, err := wide.Take(context.Background(), Who{}, 0, nil); !errors.Is(err, ErrNoTurn) {
		t.Fatalf("a run with four slots got one under TakeAll: %v", err)
	}

	all.Release()

	tr, err := wide.Take(context.Background(), Who{}, 0, nil)
	if err != nil {
		t.Fatalf("released: %v", err)
	}

	// A run waiting for the turn is named too: it would take a slot the moment one is free.
	got := make(chan string, 1)

	go func() {
		w, err := m.Take(context.Background(), Who{}, 10*time.Second, nil)
		if err == nil {
			_ = w.Release()
		}

		got <- "taken"
	}()

	waitFor(t, func() bool { return len(m.Look().Waiting) == 1 })

	if _, err := m.TakeAll(Who{}, 1); !errors.Is(err, ErrBusy) || !strings.Contains(err.Error(), "1 waiting") {
		t.Fatalf("a waiter: %v", err)
	}

	_ = tr.Release()
	receive(t, got)
}

// HoldFiles locks each file by its name, or none when one is held; a file not there is made and held, so a script that
// would start on it finds it held.
func TestHoldFilesAllOrNone(t *testing.T) {
	dir := t.TempDir()
	a, b, c := filepath.Join(dir, "run-1.lock"), filepath.Join(dir, "run-2.lock"), filepath.Join(dir, "sub", "run-3.lock")

	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	free := flockFile(t, b)

	if _, err := HoldFiles([]string{a, b, c}); !errors.Is(err, ErrBusy) || !strings.Contains(err.Error(), b) {
		t.Fatalf("run-2 held: %v", err)
	}

	if Held(a) {
		t.Fatal("a busy HoldFiles left run-1 held")
	}

	free()

	h, err := HoldFiles([]string{a, b, c})
	if err != nil {
		t.Fatal(err)
	}

	if !Held(a) || !Held(b) || !Held(c) {
		t.Fatal("all three held, run-3 made")
	}

	// A script that starts on a slot now finds it held: lockf -t 0 on run-3 fails.
	f, err := os.OpenFile(c, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); !errors.Is(err, unix.EWOULDBLOCK) {
		t.Fatalf("run-3 taken under HoldFiles: %v", err)
	}

	h.Release()

	if Held(a) || Held(b) || Held(c) {
		t.Fatal("released")
	}

	// A name that is a directory is no lock file: refused, nothing held.
	if _, err := HoldFiles([]string{a, dir}); err == nil || Held(a) {
		t.Fatalf("a directory: %v", err)
	}
}
