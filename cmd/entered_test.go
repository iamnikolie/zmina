package cmd

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
)

func opsAsk(t *testing.T, ops, id string) asks.Ask {
	t.Helper()

	c, err := crew.Load(ops)
	require.NoError(t, err)

	a, err := cli.AskStore(c).Get(id)
	require.NoError(t, err)

	return a
}

// What a session of another crew enters in this crew's ledger by hand says so, in todo ls, show and log; the owner's own
// terminal, and a session of the crew itself, enter as they always did.
func TestEnteredFromAnotherCrew(t *testing.T) {
	def, ops := peerCrews(t)

	// The default crew's dispatcher adds a question to ops's list.
	t.Setenv("ZMINA_CREW", def)
	t.Setenv("ZMINA_ROLE", "dispatcher")

	_, _, err := zm(t, ops, "todo", "add", "Restart the box?", "--rec", "yes")
	require.NoError(t, err)
	assert.Equal(t, "dispatcher of crew default", opsAsk(t, ops, "A-1").Entered)

	out, _, err := zm(t, ops, "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "entered by dispatcher of crew default")

	// It answers with the owner's hand (no role), still in its own crew's session.
	t.Setenv("ZMINA_ROLE", "")

	_, _, err = zm(t, ops, "todo", "answer", "A-1", "the owner said in chat: yes, tonight")
	require.NoError(t, err)
	assert.Equal(t, "owner, entered by a session of crew default", opsAsk(t, ops, "A-1").ClosedBy)

	out, _, err = zm(t, ops, "show", "A-1")
	require.NoError(t, err)
	assert.Contains(t, out, "entered by: dispatcher of crew default")
	assert.Contains(t, out, "closed by: owner, entered by a session of crew default")

	out, _, err = zm(t, ops, "log")
	require.NoError(t, err)
	assert.Contains(t, out, "(entered by a session of crew default)")

	// The owner's own terminal, and a session of ops itself, are no other crew's.
	t.Setenv("ZMINA_CREW", "")

	_, _, err = zm(t, ops, "todo", "add", "Rotate the logs?")
	require.NoError(t, err)
	assert.Empty(t, opsAsk(t, ops, "A-2").Entered)

	t.Setenv("ZMINA_CREW", ops)
	t.Setenv("ZMINA_ROLE", "dispatcher")

	_, _, err = zm(t, ops, "todo", "answer", "A-2", "yes")
	require.NoError(t, err)
	assert.Equal(t, "role dispatcher", opsAsk(t, ops, "A-2").ClosedBy)

	out, _, err = zm(t, ops, "show", "A-2")
	require.NoError(t, err)
	assert.NotContains(t, out, "entered by")
}

// A tool of a seat on the shared Codex daemon carries neither $ZMINA_CREW nor $ZMINA_ROLE, only its thread: what it enters in another
// crew's ledger says whose it is all the same, on the question, its answer and the events. A thread no crew's seat runs (the owner's own
// Codex) enters as the owner's hand did before.
func TestEnteredFromASharedCodexSeatOfAnotherCrew(t *testing.T) {
	def, ops := peerCrews(t)

	text, err := os.ReadFile(def)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(def, []byte(strings.Replace(string(text), "  dev:\n    boot: hello\n", codexSeats("dev"), 1)), 0o600))

	seats := newCodexSeatCrew(t, def, map[string]string{"dev": "thread-1"})
	target := &codexSeatCrew{File: ops, Pids: seats.Pids}

	_, errOut, err := target.Zm(t, "", "thread-1", "todo", "add", "Restart the box?")
	require.NoError(t, err, errOut)
	assert.Equal(t, "dev of crew default", opsAsk(t, ops, "A-1").Entered)

	_, errOut, err = target.Zm(t, "", "thread-1", "todo", "answer", "A-1", "yes, tonight")
	require.NoError(t, err, errOut)
	assert.Equal(t, "role codex-thread, entered by dev of crew default", opsAsk(t, ops, "A-1").ClosedBy)

	out, _, err := target.Zm(t, "", "", "log")
	require.NoError(t, err)
	assert.Contains(t, out, "(entered by dev of crew default)")

	// A Codex thread no seat runs: no crew's seat is named, but with a shared seat on the node it cannot be told from a child of one, so
	// its answer is not the owner's own (ownerHand); the plain terminal's is.
	_, errOut, err = target.Zm(t, "", "thread-owner", "todo", "add", "Rotate the logs?")
	require.NoError(t, err, errOut)
	assert.Empty(t, opsAsk(t, ops, "A-2").Entered)

	_, errOut, err = target.Zm(t, "", "thread-owner", "todo", "answer", "A-2", "yes")
	require.NoError(t, err, errOut)
	assert.Equal(t, "role codex-thread", opsAsk(t, ops, "A-2").ClosedBy)

	_, errOut, err = target.Zm(t, "", "", "todo", "add", "Rotate the keys?")
	require.NoError(t, err, errOut)

	_, errOut, err = target.Zm(t, "", "", "todo", "answer", "A-3", "yes")
	require.NoError(t, err, errOut)
	assert.Equal(t, "owner", opsAsk(t, ops, "A-3").ClosedBy)

	// The seat working its own crew enters nothing.
	_, errOut, err = seats.Zm(t, "", "thread-1", "todo", "add", "--option", "yes", "--option", "no", "Ship it?")
	require.NoError(t, err, errOut)

	c, err := crew.Load(def)
	require.NoError(t, err)

	own, err := cli.AskStore(c).Get("A-1")
	require.NoError(t, err)
	assert.Equal(t, "dev", own.By)
	assert.Empty(t, own.Entered)
}

// seatCrew makes the crew file at path (a new crew under the node's ~/.zmina when it does not exist yet, as a copy of ops) have the role
// lines roles in place of its dev, brings up the Codex seats of threads on their threads (seat -> thread), and returns their pane pids.
func seatCrew(t *testing.T, ops, path, roles string, threads map[string]string) map[string]int {
	t.Helper()

	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		raw, err = os.ReadFile(ops)
		require.NoError(t, err)

		raw = []byte(strings.Replace(string(raw), "name: ops\n", "name: "+filepath.Base(filepath.Dir(path))+"\n", 1))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	}

	require.NoError(t, err)

	text := strings.Replace(string(raw), "  dev:\n    boot: hello\n", roles, 1)
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))

	return newCodexSeatCrew(t, path, threads).Pids
}

// sharedSeatCrew is seatCrew with every seat of threads on the shared Codex daemon.
func sharedSeatCrew(t *testing.T, ops, path string, threads map[string]string) map[string]int {
	t.Helper()

	var seats []string
	for seat := range threads {
		seats = append(seats, seat)
	}

	sort.Strings(seats)

	return seatCrew(t, ops, path, codexSeats(seats...), threads)
}

// crewPids is the pane pids of the seats of each crew, by its crew file: a seat's pane is its own crew's, so two crews may each have a
// seat of one name.
type crewPids map[string]map[string]int

func (c crewPids) of(path string) map[string]int {
	for file, pids := range c {
		if cli.SamePath(file, path) {
			return pids
		}
	}

	return nil
}

// enteredBy is what a command run on the shared daemon's thread enters in the crew file at target: the ask it adds, the close of its
// answer, and the line its events print in zmina log. pids answers for the seats of every crew.
func enteredBy(t *testing.T, target string, pids map[string]int, thread string) (added, closed, logged string) {
	t.Helper()

	return enteredAcross(t, target, func(string) map[string]int { return pids }, thread)
}

// enteredByCrews is enteredBy with each crew's seats its own.
func enteredByCrews(t *testing.T, target string, pids crewPids, thread string) (added, closed, logged string) {
	t.Helper()

	return enteredAcross(t, target, pids.of, thread)
}

func enteredAcross(t *testing.T, target string, pidsOf func(path string) map[string]int, thread string) (added, closed, logged string) {
	t.Helper()

	run := func(thread string, args ...string) (string, string, error) {
		t.Setenv("ZMINA_ROLE", "")
		t.Setenv("CLAUDE_CODE_SESSION_ID", "")
		t.Setenv("CODEX_THREAD_ID", thread)

		var out, errb bytes.Buffer

		root := newRoot(&app{App: &cli.App{Out: &out, Err: &errb, ShiftSeams: func(s *shift.Shift) {
			s.Tmux = seatTmux{Tmux: s.Tmux, Pids: pidsOf(s.Crew.Path)}
		}}})
		root.SetArgs(append([]string{"--crew", target}, args...))
		err := root.Execute()

		return out.String(), errb.String(), err
	}

	_, errOut, err := run(thread, "todo", "add", "--option", "yes", "--option", "no", "Is it ready?")
	require.NoError(t, err, errOut)

	all, _, err := cli.AskStore(mustCrew(t, target)).Scan()
	require.NoError(t, err)

	last := all[0]
	for _, a := range all {
		if a.Created.After(last.Created) || a.Created.Equal(last.Created) && a.ID > last.ID {
			last = a
		}
	}

	_, errOut, err = run(thread, "todo", "answer", last.ID, "yes")
	require.NoError(t, err, errOut)

	// Whole: a line clipped to the terminal's width may lose the end of a long entered-by.
	out, _, err := run("", "log", "--full")
	require.NoError(t, err)

	lines := strings.Split(strings.TrimSpace(out), "\n")

	return opsAsk(t, target, last.ID).Entered, opsAsk(t, target, last.ID).ClosedBy, lines[len(lines)-1]
}

// Whose a shared Codex tool is, across the crews of a node: the crew being worked is asked first, then every other one, before any is
// named. A thread the crew being worked runs is its own seat's however another crew's record lags; one other crew's is named; two others'
// are said to be another crew's, not told apart, and never one of them as if sure; a thread no crew's seat runs, or that only a seat off
// the shared daemon runs, is the owner's; a crew whose file or state does not read claims nothing and breaks no command.
func TestEnteredFromASharedCodexSeatAcrossCrews(t *testing.T) {
	merge := func(ms ...map[string]int) map[string]int {
		out := map[string]int{}
		for _, m := range ms {
			for k, v := range m {
				out[k] = v
			}
		}

		return out
	}

	t.Run("its own seat, with another crew's stale record of the thread", func(t *testing.T) {
		def, ops := peerCrews(t)
		pids := merge(sharedSeatCrew(t, ops, def, map[string]string{"dev": "thread-1"}),
			sharedSeatCrew(t, ops, ops, map[string]string{"review": "thread-1"}))

		added, closed, logged := enteredBy(t, ops, pids, "thread-1")
		assert.Empty(t, added)
		assert.Equal(t, "role review", closed)
		assert.NotContains(t, logged, "entered by")
	})

	t.Run("one other crew's seat", func(t *testing.T) {
		def, ops := peerCrews(t)
		pids := sharedSeatCrew(t, ops, def, map[string]string{"dev": "thread-1"})

		added, closed, logged := enteredBy(t, ops, pids, "thread-1")
		assert.Equal(t, "dev of crew default", added)
		assert.Equal(t, "role codex-thread, entered by dev of crew default", closed)
		assert.Contains(t, logged, "(entered by dev of crew default)")
	})

	t.Run("two other crews claim the thread", func(t *testing.T) {
		def, ops := peerCrews(t)
		lab := filepath.Join(filepath.Dir(def), "lab", "crew.yaml")
		pids := merge(sharedSeatCrew(t, ops, def, map[string]string{"dev": "thread-1"}),
			sharedSeatCrew(t, ops, lab, map[string]string{"review": "thread-1"}))

		const both = "a seat of another crew, not told apart (dev of crew default or review of crew lab)"

		added, closed, logged := enteredBy(t, ops, pids, "thread-1")
		assert.Equal(t, both, added)
		assert.Equal(t, "role codex-thread, entered by "+both, closed)
		assert.Contains(t, logged, "(entered by "+both+")")
	})

	t.Run("two other crews, each its own thread", func(t *testing.T) {
		def, ops := peerCrews(t)
		lab := filepath.Join(filepath.Dir(def), "lab", "crew.yaml")
		pids := merge(sharedSeatCrew(t, ops, def, map[string]string{"dev": "thread-1"}),
			sharedSeatCrew(t, ops, lab, map[string]string{"review": "thread-2"}))

		added, _, _ := enteredBy(t, ops, pids, "thread-1")
		assert.Equal(t, "dev of crew default", added)

		added, closed, logged := enteredBy(t, ops, pids, "thread-2")
		assert.Equal(t, "review of crew lab", added)
		assert.Equal(t, "role codex-thread, entered by review of crew lab", closed)
		assert.Contains(t, logged, "(entered by review of crew lab)")
	})

	t.Run("a thread no crew's seat runs, or only a seat off the shared daemon", func(t *testing.T) {
		def, ops := peerCrews(t)
		pids := sharedSeatCrew(t, ops, def, map[string]string{"dev": "thread-1"})

		// lab runs thread-2 on a Codex seat of its own process, not on the shared daemon: its tools carry $ZMINA_ROLE.
		lab := filepath.Join(filepath.Dir(def), "lab", "crew.yaml")
		raw, err := os.ReadFile(ops)
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Dir(lab), 0o700))
		require.NoError(t, os.WriteFile(lab, []byte(strings.Replace(strings.Replace(string(raw), "name: ops\n", "name: lab\n", 1),
			"  dev:\n    boot: hello\n", "  review:\n    runtime: codex\n", 1)), 0o600))
		pids = merge(pids, newCodexSeatCrew(t, lab, map[string]string{"review": "thread-2"}).Pids)

		// Neither is named, and neither is the owner's own answer while default has a shared seat (ownerHand).
		for _, thread := range []string{"thread-owner", "thread-2"} {
			added, closed, logged := enteredBy(t, ops, pids, thread)
			assert.Empty(t, added, thread)
			assert.Equal(t, "role codex-thread", closed, thread)
			assert.NotContains(t, logged, "entered by", thread)
		}
	})

	t.Run("a crew that does not load and a state that does not parse", func(t *testing.T) {
		def, ops := peerCrews(t)
		pids := sharedSeatCrew(t, ops, def, map[string]string{"dev": "thread-1"})

		home := filepath.Dir(def)
		broken := filepath.Join(home, "broken", "crew.yaml")
		require.NoError(t, os.MkdirAll(filepath.Dir(broken), 0o700))
		require.NoError(t, os.WriteFile(broken, []byte("roles: [not, a, map\n"), 0o600))

		lab := filepath.Join(home, "lab", "crew.yaml")
		pids = merge(pids, sharedSeatCrew(t, ops, lab, map[string]string{"review": "thread-1"}))
		require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(lab), "state.json"), []byte("{not json"), 0o600))

		added, closed, logged := enteredBy(t, ops, pids, "thread-1")
		assert.Equal(t, "dev of crew default", added, "the crews that read are asked as ever")
		assert.Equal(t, "role codex-thread, entered by dev of crew default", closed)
		assert.Contains(t, logged, "(entered by dev of crew default)")

		added, closed, _ = enteredBy(t, ops, pids, "thread-owner")
		assert.Empty(t, added)
		assert.Equal(t, "role codex-thread", closed)
	})
}

// treeOf is every file under dir, but those under skip, with its bytes.
func treeOf(t *testing.T, dir, skip string) map[string]string {
	t.Helper()

	out := map[string]string{}

	require.NoError(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() {
			if path == skip {
				return filepath.SkipDir
			}

			return nil
		}

		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		out[path] = string(raw)

		return nil
	}))

	return out
}

// The look into the other crews writes nothing of theirs: their state, events, crew-file history and every other file are byte for byte
// as they were, though one has a crew file edited outside zmina that no command of its own has seen, one claims the thread and one does
// not read.
func TestEnteredLookWritesNothingOfAnotherCrew(t *testing.T) {
	def, ops := peerCrews(t)
	home := filepath.Dir(def)

	// default has a seat on the shared daemon and one on its own process; lab has two shared seats on one thread.
	lab := filepath.Join(home, "lab", "crew.yaml")
	pids := crewPids{
		def: seatCrew(t, ops, def, codexSeats("dev")+"  review:\n    runtime: codex\n", map[string]string{"dev": "thread-1", "review": "thread-3"}),
		lab: sharedSeatCrew(t, ops, lab, map[string]string{"dev": "thread-2", "review": "thread-2"}),
	}

	broken := filepath.Join(home, "broken", "crew.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(broken), 0o700))
	require.NoError(t, os.WriteFile(broken, []byte("roles: [not, a, map\n"), 0o600))

	for _, path := range []string{def, lab} {
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, append(raw, "# an edit made outside zmina\n"...), 0o600))
	}

	records, err := crew.HistoryOf(def).List()
	require.NoError(t, err)
	require.NotEmpty(t, records)

	before := treeOf(t, home, filepath.Dir(ops))

	for _, thread := range []string{"thread-1", "thread-2", "thread-3", "thread-owner"} {
		_, _, _ = enteredByCrews(t, ops, pids, thread)
	}

	after := treeOf(t, home, filepath.Dir(ops))

	var changed []string

	for path, raw := range after {
		if was, ok := before[path]; !ok || was != raw {
			changed = append(changed, strings.TrimPrefix(path, home))
		}
	}

	for path := range before {
		if _, ok := after[path]; !ok {
			changed = append(changed, strings.TrimPrefix(path, home)+" (gone)")
		}
	}

	sort.Strings(changed)
	assert.Empty(t, changed, "no file of another crew changed, was added or went")
	assert.Equal(t, "dev of crew default", opsAsk(t, ops, "A-1").Entered, "the look was made")
}

// Every seat that runs a thread is counted, each on its own: a seat is a claim only when it is a Codex seat on the shared daemon, up, whose
// live conversation is the thread. Two seats of one crew are as ambiguous as two crews; a seat on its own process, one that is down and one
// whose conversation cannot be read count for nothing, whatever other seats their crew has. Every case is checked on the ask it adds, the
// close of its answer and the event zmina log prints.
func TestEnteredCountsEverySeatThatRunsTheThread(t *testing.T) {
	const private = "  review:\n    runtime: codex\n"

	type want struct{ added, closed, logged string }

	marked := func(who string) want {
		return want{who, "role codex-thread, entered by " + who, "(entered by " + who + ")"}
	}

	// A Codex thread no seat runs is named nowhere, and with a shared seat on the node its answer is not the owner's own (ownerHand).
	unmarked := want{"", "role codex-thread", ""}

	check := func(t *testing.T, ops string, pids crewPids, thread string, w want) {
		t.Helper()

		added, closed, logged := enteredByCrews(t, ops, pids, thread)
		assert.Equal(t, w.added, added, "the ask")
		assert.Equal(t, w.closed, closed, "the close")

		if w.logged == "" {
			assert.NotContains(t, logged, "entered by", "the event")
		} else {
			assert.Contains(t, logged, w.logged, "the event")
		}
	}

	t.Run("two shared seats of one other crew on one thread", func(t *testing.T) {
		def, ops := peerCrews(t)
		pids := crewPids{def: sharedSeatCrew(t, ops, def, map[string]string{"dev": "thread-1", "review": "thread-1"})}

		check(t, ops, pids, "thread-1", marked("a seat of another crew, not told apart (dev of crew default or review of crew default)"))
	})

	t.Run("two shared seats of one other crew, each its own thread", func(t *testing.T) {
		def, ops := peerCrews(t)
		pids := crewPids{def: sharedSeatCrew(t, ops, def, map[string]string{"dev": "thread-1", "review": "thread-2"})}

		check(t, ops, pids, "thread-1", marked("dev of crew default"))
		check(t, ops, pids, "thread-2", marked("review of crew default"))
	})

	t.Run("a shared and a private seat of one other crew on one thread", func(t *testing.T) {
		def, ops := peerCrews(t)
		pids := crewPids{def: seatCrew(t, ops, def, codexSeats("dev")+private, map[string]string{"dev": "thread-1", "review": "thread-1"})}

		check(t, ops, pids, "thread-1", marked("dev of crew default"))
	})

	t.Run("a private seat's thread, in a crew with an unrelated shared seat", func(t *testing.T) {
		def, ops := peerCrews(t)
		pids := crewPids{def: seatCrew(t, ops, def, codexSeats("dev")+private, map[string]string{"dev": "thread-9", "review": "thread-1"})}

		check(t, ops, pids, "thread-1", unmarked)
		check(t, ops, pids, "thread-9", marked("dev of crew default"))
	})

	t.Run("the crew's own seats, several, with another crew's stale record", func(t *testing.T) {
		def, ops := peerCrews(t)
		pids := crewPids{
			def: sharedSeatCrew(t, ops, def, map[string]string{"dev": "thread-1"}),
			ops: sharedSeatCrew(t, ops, ops, map[string]string{"dev": "thread-1", "review": "thread-1"}),
		}

		added, closed, logged := enteredByCrews(t, ops, pids, "thread-1")
		assert.Empty(t, added)
		assert.NotContains(t, closed, "entered by")
		assert.NotContains(t, logged, "entered by")
	})

	t.Run("a seat that is down, and one whose conversation cannot be read", func(t *testing.T) {
		def, ops := peerCrews(t)
		lab := filepath.Join(filepath.Dir(def), "lab", "crew.yaml")
		pids := crewPids{
			def: sharedSeatCrew(t, ops, def, map[string]string{"dev": "thread-1", "review": "thread-1"}),
			lab: sharedSeatCrew(t, ops, lab, map[string]string{"dev": "thread-1"}),
		}

		// default's review is down; lab's dev is up, but its bridge's record is gone.
		a := &app{App: &cli.App{CrewFile: def, Out: io.Discard, Err: io.Discard}}
		require.NoError(t, a.WithState(func(s *shift.Shift) error { s.State.Role("review").Up = false; return nil }))
		require.NoError(t, os.Remove(filepath.Join(filepath.Dir(lab), "codex", strconv.Itoa(pids[lab]["dev"])+".json")))

		check(t, ops, pids, "thread-1", marked("dev of crew default"))
	})

	t.Run("two other crews, one seat each, on one thread", func(t *testing.T) {
		def, ops := peerCrews(t)
		lab := filepath.Join(filepath.Dir(def), "lab", "crew.yaml")
		pids := crewPids{
			def: sharedSeatCrew(t, ops, def, map[string]string{"dev": "thread-1"}),
			lab: sharedSeatCrew(t, ops, lab, map[string]string{"dev": "thread-1"}),
		}

		check(t, ops, pids, "thread-1", marked("a seat of another crew, not told apart (dev of crew default or dev of crew lab)"))
	})

	t.Run("the owner's own terminal and Codex", func(t *testing.T) {
		def, ops := peerCrews(t)
		pids := crewPids{def: sharedSeatCrew(t, ops, def, map[string]string{"dev": "thread-1", "review": "thread-1"})}

		check(t, ops, pids, "", want{"", "owner", ""})
		check(t, ops, pids, "thread-owner", unmarked)
	})
}

// Who a command acts as is as it was: in a crew with a seat on the shared daemon and one on its own process, each one's thread is that seat,
// and a thread neither runs is codex-thread.
func TestActAsIsUnchangedByThePrivateSeatOfASharedCrew(t *testing.T) {
	file := testCrew(t, codexSeats("dev")+"  review:\n    runtime: codex\n")
	seats := newCodexSeatCrew(t, file, map[string]string{"dev": "thread-1", "review": "thread-2"})

	for thread, want := range map[string]string{"thread-1": "dev", "thread-2": "review", "thread-3": "codex-thread"} {
		_, errOut, err := seats.Zm(t, "", thread, "note", "--if-up=false", "from "+thread)
		require.NoError(t, err, errOut)
		assert.Contains(t, dispatcherLines(t, file), want+": from "+thread, thread)
	}
}
