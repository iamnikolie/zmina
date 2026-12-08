package shift

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readTmux counts each read the beat asks tmux for, by kind and role; it reads an input line by pane id as the fake
// does by name (the fake's pane ids are "%" and the role).
type readTmux struct {
	*fakeTmux
	reads map[string]int
}

func (c *readTmux) note(kind, name string) { c.reads[kind+":"+name]++ }

func (c *readTmux) Probe(n string) (tmux.Pane, error) { c.note("probe", n); return c.fakeTmux.Probe(n) }

func (c *readTmux) Capture(n string, lines int) (string, error) {
	c.note("capture", n)

	return c.fakeTmux.Capture(n, lines)
}

func (c *readTmux) Attached(n string) (bool, error) {
	c.note("attached", n)
	return c.fakeTmux.Attached(n)
}

func (c *readTmux) Prompt(n string) (string, bool, error) {
	c.note("input", n)
	return c.fakeTmux.Prompt(n)
}

func (c *readTmux) Input(n string) (string, string, bool, error) {
	c.note("input", n)

	return c.fakeTmux.Input(n)
}

func (c *readTmux) InputPane(id string) (string, string, bool, error) {
	n := strings.TrimPrefix(id, "%")
	c.note("input-pane", n)

	return c.fakeTmux.Input(n)
}

// count is how many reads of these kinds the beat asked of a role.
func (c *readTmux) count(name string, kinds ...string) int {
	n := 0
	for _, k := range kinds {
		n += c.reads[k+":"+name]
	}

	return n
}

// lookOf is what a look at the fake's server would see at that time.
func lookOf(tm *fakeTmux, at time.Time) *tmux.Look {
	look := &tmux.Look{At: at, Panes: map[string]tmux.Seen{}}

	for _, set := range []map[string]bool{upSet(tm.up), tm.dead} {
		for name := range set {
			// The panes are this crew's, tagged as zmina starts them: the beat has no screen to keep for them.
			p, _ := tm.Probe(name)
			p.Kept = true
			look.Panes[name] = tmux.Seen{Pane: p, Attached: tm.attached[name], Screen: tm.screen, ScreenOK: true}
		}
	}

	return look
}

func upSet(m map[string]int) map[string]bool {
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}

	return out
}

// readTasks counts the ledger's whole reads.
type readTasks struct {
	*fakeTasks
	all, active int
}

func (c *readTasks) All() ([]task.Task, error) { c.all++; return c.fakeTasks.All() }

func (c *readTasks) Active() []task.Task { c.active++; return c.fakeTasks.Active() }

const lookCrewYAML = `namespace: /ns
claude: claude
roles:
  dispatcher:
    boot: read d and boot
  dev:
  ops:
  qa:
  docs:
`

var lookSeats = []string{"dev", "ops", "qa", "docs"}

// lookFixture is a crew whose seats are all up and idle a while, dev with a line queued and ops with the owner's draft
// in its input line, after one beat that settled it; the next beat is the one looked at.
func lookFixture(t *testing.T) (fix, *readTmux, *readTasks) {
	t.Helper()

	f := fixtureWith(t, lookCrewYAML)
	f.s.Random = func(n int) string { return strings.Repeat("a", n) }

	for i, name := range append([]string{"dispatcher"}, lookSeats...) {
		f.tm.up[name] = 100 + i
		f.status(name, "idle", f.now.Add(-time.Hour))
	}

	f.tk.list = []task.Task{{ID: "T-1", Role: "qa", State: task.Open, Asked: "a thing"}}
	f.s.Tick()

	*f.now = f.now.Add(10 * time.Minute)

	for _, name := range append([]string{"dispatcher"}, lookSeats...) {
		f.status(name, "idle", f.now.Add(-5*time.Minute))
	}

	f.s.State.Role("dev").Inbox = []string{"a line for dev"}
	f.tm.drafts["ops"] = "the owner is typing"

	ct := &readTmux{fakeTmux: f.tm, reads: map[string]int{}}
	ck := &readTasks{fakeTasks: f.tk}
	f.s.Tmux, f.s.Tasks = ct, ck

	return f, ct, ck
}

// The beat with a look taken before the lock asks tmux, under the lock, for nothing of a role it does nothing to but what
// an action is decided on: no probe, no screen; an input line only by its pane's id, and whether a terminal is attached. It does what the beat that asks tmux for each read
// does, line for line, and reads the ledger once.
func TestTheBeatReadsTmuxFromItsLook(t *testing.T) {
	plain, plainTmux, plainTasks := lookFixture(t)
	plainDid := plain.s.Tick()

	looked, lookTmux, lookTasks := lookFixture(t)
	looked.s.TmuxLook = lookOf(looked.tm, *looked.now)
	lookedDid := looked.s.Tick()

	assert.Equal(t, plainDid, lookedDid, "the same beat")
	assert.Equal(t, plain.tm.typed, looked.tm.typed)
	assert.Equal(t, plain.tm.keys, looked.tm.keys)
	assert.Equal(t, []string{"a line for dev"}, looked.tm.typed["dev"], "the queued line went")
	assert.Empty(t, looked.tm.typed["ops"], "and none over the owner's draft")

	// Asked for each read, each role's pane was looked up many times over.
	plainReads := 0
	for _, name := range lookSeats {
		plainReads += plainTmux.count(name, "probe", "capture", "attached")
	}

	assert.Greater(t, plainReads, len(lookSeats), "the beat that asks tmux for each read")

	for _, name := range append([]string{"dispatcher"}, lookSeats...) {
		if len(looked.tm.typed[name])+len(looked.tm.keys[name]) > 0 {
			continue
		}

		assert.Zero(t, lookTmux.count(name, "probe", "capture", "input"), name+": read from the look")
	}

	assert.Positive(t, lookTmux.count("dev", "input-pane"), "the input line is read live before a line is typed")

	assert.LessOrEqual(t, lookTasks.all, 1, "the ledger read once a beat")
	assert.LessOrEqual(t, lookTasks.active, 1)
	assert.LessOrEqual(t, plainTasks.all+plainTasks.active, 2, "with or without a look")

	assert.Same(t, lookTmux, looked.s.Tmux, "the shift's own tmux again after the beat")
	assert.Same(t, lookTasks, looked.s.Tasks, "and its own ledger")
}

// A look older than LookFresh (the lock was waited for) is not used: the beat asks tmux for each read, and the caller
// takes the next look outside the lock (cmd's lookedLock).
func TestAStaleLookIsNotUsed(t *testing.T) {
	f, ct, _ := lookFixture(t)
	f.s.TmuxLook = lookOf(f.tm, f.now.Add(-LookFresh-time.Second))

	f.s.Tick()
	assert.Positive(t, ct.count("qa", "probe"))
	assert.Nil(t, f.s.TmuxLook, "used once")
}

// What an action is decided on is read live, whatever the look saw: a terminal attached since the look, a trust question
// answered since, a dead pane whose exit status tmux says only now.
func TestActionsAreDecidedOnLiveReads(t *testing.T) {
	f := fixtureWith(t, lookCrewYAML)
	f.tm.up["dev"] = 7
	ct := &readTmux{fakeTmux: f.tm, reads: map[string]int{}}
	lt := newLookTmux(ct, lookOf(f.tm, *f.now))

	f.tm.attached["dev"] = true
	attached, err := lt.Attached("dev")
	require.NoError(t, err)
	assert.True(t, attached, "attached after the look")

	// Dead before tmux knew its status: asked again until it says (exitOf).
	f.tm.die("dev")
	f.tm.exits = map[string]string{"dev": "status 7"}
	f.tm.exitLate = 1
	lt = newLookTmux(ct, lookOf(f.tm, *f.now))
	f.tm.exitLate = 0

	p, err := lt.Probe("dev")
	require.NoError(t, err)
	assert.Equal(t, "status 7", p.Exit)
}

// The trust question is answered on the screen as it is now: one the look saw and the owner answered since is not answered
// again into whatever the pane shows now.
func TestTrustIsAnsweredOnTheLiveScreen(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	wt := filepath.Join(f.s.Crew.Layout().Worktrees(), "api-T-3")
	question := " Accessing workspace:\n " + wt + "\n Quick safety check: Is this a project you created or one you trust?\n\n" +
		" ❯ No, exit\n   Yes, I trust this folder\n\n Enter to confirm · Esc to cancel"

	require.NoError(t, f.s.UpWith("designer#2", UpOptions{Dir: wt}))
	f.tm.drafts["designer#2"] = "-"
	*f.now = f.now.Add(time.Minute)

	f.tm.screen = question
	look := lookOf(f.tm, *f.now)
	f.tm.screen = " Allow this tool?\n ❯ 1. Yes\n   2. No"

	f.s.TmuxLook = look
	f.s.Tick()
	assert.Empty(t, f.tm.keys["designer#2"], "the question the look saw is gone")
	assert.False(t, f.ev.has("designer#2", "trusted"))

	f.tm.screen = question
	f.s.TmuxLook = lookOf(f.tm, *f.now)
	f.s.Tick()
	assert.Equal(t, []string{"Down", "Enter"}, f.tm.keys["designer#2"], "on screen now: answered")
}

// The beat's time under the lock with slow tmux: with the look, it is the few live reads an action needs; without it, every
// read of every role.
func TestTheBeatHoldsTheLockForItsLiveReadsOnly(t *testing.T) {
	const delay = 20 * time.Millisecond

	beat := func(withLook bool) (time.Duration, int) {
		f, ct, _ := lookFixture(t)
		slow := &slowTmux{readTmux: ct, delay: delay}
		f.s.Tmux = slow

		if withLook {
			f.s.TmuxLook = lookOf(f.tm, *f.now)
		}

		start := time.Now()
		f.s.Tick()

		return time.Since(start), slow.n
	}

	plain, plainReads := beat(false)
	looked, lookedReads := beat(true)

	t.Logf("plain: %d reads, %s; looked: %d reads, %s", plainReads, plain, lookedReads, looked)
	assert.Less(t, lookedReads*3, plainReads, "a third of the reads at most")
	assert.Less(t, looked, plain/2)
	assert.Less(t, looked, time.Duration(lookedReads+10)*delay, "the held time is the live reads' and little else")
}

// slowTmux is a tmux whose every read takes delay.
type slowTmux struct {
	*readTmux
	delay time.Duration
	n     int
}

func (s *slowTmux) wait() { s.n++; time.Sleep(s.delay) }

func (s *slowTmux) Probe(n string) (tmux.Pane, error) { s.wait(); return s.readTmux.Probe(n) }

func (s *slowTmux) Capture(n string, lines int) (string, error) {
	s.wait()

	return s.readTmux.Capture(n, lines)
}

func (s *slowTmux) Attached(n string) (bool, error) { s.wait(); return s.readTmux.Attached(n) }

func (s *slowTmux) Prompt(n string) (string, bool, error) { s.wait(); return s.readTmux.Prompt(n) }

func (s *slowTmux) Input(n string) (string, string, bool, error) {
	s.wait()
	return s.readTmux.Input(n)
}

func (s *slowTmux) InputPane(id string) (string, string, bool, error) {
	s.wait()

	return s.readTmux.InputPane(id)
}

// What the beat does to a role makes its next reads ask tmux: a look from before a start, a kill, a typed line or a key
// is not what the pane is now.
func TestLookTmuxAsksAgainAfterARoleIsTouched(t *testing.T) {
	f := fixtureWith(t, lookCrewYAML)
	f.tm.up["dev"] = 7
	f.tm.screen = "one\ntwo\nthree"
	ct := &readTmux{fakeTmux: f.tm, reads: map[string]int{}}

	lt := newLookTmux(ct, lookOf(f.tm, *f.now))

	p, err := lt.Probe("dev")
	require.NoError(t, err)
	assert.Equal(t, tmux.Up, p.State)

	p, err = lt.Probe("ops")
	require.NoError(t, err)
	assert.Equal(t, tmux.Absent, p.State, "not on the server when the look was taken")

	text, err := lt.Capture("dev", 2)
	require.NoError(t, err)
	assert.Equal(t, "two\nthree", text)

	_, err = lt.Capture("dev", tmux.LookLines+1)
	require.NoError(t, err)
	assert.Equal(t, 1, ct.count("dev", "capture"), "a longer screen than the look keeps is asked for")
	assert.Zero(t, ct.count("dev", "probe"))

	_, _, _, err = lt.Input("dev")
	require.NoError(t, err)
	assert.Equal(t, 1, ct.count("dev", "input-pane"))

	require.NoError(t, lt.Type("dev", "hi"))

	_, err = lt.Probe("dev")
	require.NoError(t, err)
	_, err = lt.Capture("dev", 2)
	require.NoError(t, err)
	_, _, err = lt.Prompt("dev")
	require.NoError(t, err)

	assert.Equal(t, 2, ct.count("dev", "probe"), "the pane asked for before the line, and after it")
	assert.Equal(t, 2, ct.count("dev", "capture"))
	assert.Equal(t, 1, ct.count("dev", "input"), "by its name, after the line was typed")

	_, isLister := lt.(sessionLister)
	assert.False(t, isLister, "a tmux that lists no sessions is not made one")
}

// A pane that is no longer what the look saw is not typed into, pressed or killed: the write is refused as one that sent
// nothing, and the next beat looks again.
func TestLookTmuxActsOnlyOnThePaneItSaw(t *testing.T) {
	f := fixtureWith(t, lookCrewYAML)
	f.tm.up["dev"], f.tm.up["ops"] = 7, 8
	ct := &readTmux{fakeTmux: f.tm, reads: map[string]int{}}

	lt := newLookTmux(ct, lookOf(f.tm, *f.now))

	// dev ended after the look; ops did not.
	f.tm.die("dev")

	err := lt.Type("dev", "a line")
	require.ErrorIs(t, err, tmux.ErrNotTyped)
	require.ErrorIs(t, err, errPaneChanged)
	assert.Empty(t, f.tm.typed["dev"])

	require.NoError(t, lt.Type("ops", "a line"))
	assert.Equal(t, []string{"a line"}, f.tm.typed["ops"])

	// Once acted on (or refused), the role is read from tmux: the beat sees dev dead now.
	p, err := lt.Probe("dev")
	require.NoError(t, err)
	assert.Equal(t, tmux.Dead, p.State)
}

// The beat's ledger reads once and again after it writes; a store that names its unreadable files still does.
func TestBeatLedgerReadsOnceUntilAWrite(t *testing.T) {
	ck := &readTasks{fakeTasks: &fakeTasks{list: []task.Task{{ID: "T-1", Role: "dev", State: task.Open}}}}
	b := newBeatLedger(ck)

	for range 3 {
		all, err := b.All()
		require.NoError(t, err)
		assert.Len(t, all, 1)
		assert.Len(t, b.Active(), 1)
	}

	assert.Equal(t, 1, ck.all)
	assert.Equal(t, 1, ck.active)

	require.NoError(t, b.Put(task.Task{ID: "T-1", Role: "dev", State: task.Done}))
	assert.Empty(t, b.Active(), "read again after the write")
	assert.Equal(t, 2, ck.active)

	store := &task.Store{Dir: t.TempDir()}
	sb := newBeatLedger(store)
	_, ok := sb.(scanningStore)
	assert.True(t, ok, "a scanning store stays one")

	task.ResetScans()

	_, err := sb.Add(task.Task{Role: "dev", Asked: "x"}, time.Now())
	require.NoError(t, err)

	for range 3 {
		all, err := sb.All()
		require.NoError(t, err)
		assert.Len(t, all, 1)
		assert.Len(t, sb.Active(), 1)
		_, bad, err := sb.(scanningStore).ScanFiles()
		require.NoError(t, err)
		assert.Empty(t, bad)
	}

	n, _ := task.Scans()
	assert.LessOrEqual(t, n, 2, "the add's own read of the directory, and one read for the rest")
}
