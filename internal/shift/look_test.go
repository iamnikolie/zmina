package shift

import (
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/registry"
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

// looker hands out a look made beforehand (lookOf).
type looker struct{ look *tmux.Look }

func (l looker) Look() (*tmux.Look, error) { return l.look, nil }

// takeLookOf is the look a caller takes before the lock (TakeLook): the state's marks now, tmux as lookOf sees it at at,
// and the registry's sessions of its panes.
func takeLookOf(t *testing.T, f fix, at time.Time) *BeatLook {
	t.Helper()

	look, err := f.s.TakeLook(looker{lookOf(f.tm, at)})
	require.NoError(t, err)

	return look
}

// lookTmuxOf is the beat's tmux over a look, with no role changed since.
func lookTmuxOf(inner Tmux, look *tmux.Look) Tmux {
	tm, _ := newLookTmux(inner, look, nil)

	return tm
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
	looked.s.Looked = takeLookOf(t, looked, *looked.now)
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
// takes the next look outside the lock (the shift area's lookedLock, internal/cli/shifting).
func TestAStaleLookIsNotUsed(t *testing.T) {
	f, ct, _ := lookFixture(t)
	f.s.Looked = takeLookOf(t, f, f.now.Add(-LookFresh-time.Second))

	f.s.Tick()
	assert.Positive(t, ct.count("qa", "probe"))
	assert.Nil(t, f.s.Looked, "used once")
}

// What an action is decided on is read live, whatever the look saw: a terminal attached since the look, a trust question
// answered since, a dead pane whose exit status tmux says only now.
func TestActionsAreDecidedOnLiveReads(t *testing.T) {
	f := fixtureWith(t, lookCrewYAML)
	f.tm.up["dev"] = 7
	ct := &readTmux{fakeTmux: f.tm, reads: map[string]int{}}
	lt := lookTmuxOf(ct, lookOf(f.tm, *f.now))

	f.tm.attached["dev"] = true
	attached, err := lt.Attached("dev")
	require.NoError(t, err)
	assert.True(t, attached, "attached after the look")

	// Dead before tmux knew its status: asked again until it says (exitOf).
	f.tm.die("dev")
	f.tm.exits = map[string]string{"dev": "status 7"}
	f.tm.exitLate = 1
	lt = lookTmuxOf(ct, lookOf(f.tm, *f.now))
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
	look := takeLookOf(t, f, *f.now)
	f.tm.screen = " Allow this tool?\n ❯ 1. Yes\n   2. No"

	f.s.Looked = look
	f.s.Tick()
	assert.Empty(t, f.tm.keys["designer#2"], "the question the look saw is gone")
	assert.False(t, f.ev.has("designer#2", "trusted"))

	f.tm.screen = question
	f.s.Looked = takeLookOf(t, f, *f.now)
	f.s.Tick()
	assert.Equal(t, []string{"Down", "Enter"}, f.tm.keys["designer#2"], "on screen now: answered")
}

// The beat's time under the lock with slow tmux: with the look, it is the few live reads an action needs; without it, every
// read of every role.
func TestTheBeatHoldsTheLockForItsLiveReadsOnly(t *testing.T) {
	const delay = 20 * time.Millisecond

	beat := func(withLook bool) (time.Duration, int, int) {
		f, ct, _ := lookFixture(t)
		slow := &slowTmux{readTmux: ct, delay: delay}
		reg := newReadReg(f.rg, delay)
		f.s.Tmux, f.s.Reg = slow, reg

		if withLook {
			// Taken before the lock: its reads are not the beat's.
			f.s.Looked = takeLookOf(t, f, *f.now)
			slow.n, reg.reads = 0, map[string]int{}
		}

		start := time.Now()
		f.s.Tick()

		return time.Since(start), slow.n, reg.total()
	}

	plain, plainReads, plainReg := beat(false)
	looked, lookedReads, lookedReg := beat(true)

	t.Logf("plain: %d tmux and %d registry reads, %s; looked: %d and %d, %s", plainReads, plainReg, plain, lookedReads,
		lookedReg, looked)
	assert.Less(t, lookedReads*3, plainReads, "a third of the tmux reads at most")
	assert.Less(t, lookedReg*3, plainReg, "a third of the registry reads at most")
	assert.Less(t, looked, plain/3)
	assert.Less(t, looked, time.Duration(lookedReads+lookedReg+10)*delay, "the held time is the live reads' and little else")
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

	lt := lookTmuxOf(ct, lookOf(f.tm, *f.now))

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

	lt := lookTmuxOf(ct, lookOf(f.tm, *f.now))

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

// readReg counts the registry's reads of each session (ByPID by pid, Last and Start by session id), each taking delay.
// TakeLook reads side by side.
type readReg struct {
	*fakeReg
	delay time.Duration
	mu    sync.Mutex
	reads map[string]int
}

func newReadReg(f *fakeReg, delay time.Duration) *readReg {
	return &readReg{fakeReg: f, delay: delay, reads: map[string]int{}}
}

func (c *readReg) read(key string) {
	c.mu.Lock()
	c.reads[key]++
	c.mu.Unlock()
	time.Sleep(c.delay)
}

func (c *readReg) ByPID(pid int) (*registry.Session, error) {
	c.read(fmt.Sprintf("pid:%d", pid))

	return c.fakeReg.ByPID(pid)
}

func (c *readReg) Last(id string) (registry.Turn, error) {
	c.read("last:" + id)

	return c.fakeReg.Last(id)
}

func (c *readReg) Start(id string) (registry.Start, error) {
	c.read("start:" + id)

	return c.fakeReg.Start(id)
}

func (c *readReg) total() int {
	n := 0
	for _, v := range c.reads {
		n += v
	}

	return n
}

// Another command starts a role between the beat's look and its lock: the look, taken before, shows no session for it,
// and the beat must not take that for a role that ended (it was not: it has just started).
func TestALookFromBeforeAnUpDoesNotEndTheRole(t *testing.T) {
	f := fixtureWith(t, lookCrewYAML)
	f.tm.up["dispatcher"] = 100
	f.status("dispatcher", "idle", f.now.Add(-time.Hour))
	f.s.Tick()
	*f.now = f.now.Add(time.Minute)

	look := takeLookOf(t, f, *f.now) // ops has no session yet

	require.NoError(t, f.s.UpWith("ops", UpOptions{}))
	require.True(t, f.s.State.Role("ops").Up)
	*f.now = f.now.Add(2 * time.Second)

	f.s.Looked = look
	f.s.Tick()

	assert.False(t, f.ev.has("ops", "ended"), "a role started after the look is not reported ended")
	assert.True(t, f.s.State.Role("ops").Up)
	assert.Zero(t, f.s.State.Role("ops").QuickEnds)
	assert.Nil(t, f.s.State.Role("ops").LastEnd)
}

// Another command puts a role down between the beat's look and its lock: the look still shows its pane, and the beat must
// not take it for up again (nor read its screen or session from the look).
func TestALookFromBeforeADownDoesNotBringTheRoleBack(t *testing.T) {
	f := fixtureWith(t, lookCrewYAML)
	f.tm.up["dispatcher"], f.tm.up["ops"] = 100, 101
	f.status("dispatcher", "idle", f.now.Add(-time.Hour))
	f.status("ops", "idle", f.now.Add(-time.Hour))
	f.s.Tick()
	require.True(t, f.s.State.Role("ops").Up)
	*f.now = f.now.Add(time.Minute)

	look := takeLookOf(t, f, *f.now) // ops up

	// The down as zmina down ends it: held, not up, its session gone.
	rs := f.s.State.Role("ops")
	rs.Up, rs.Held = false, true
	delete(f.tm.up, "ops")
	*f.now = f.now.Add(2 * time.Second)

	ct := &readTmux{fakeTmux: f.tm, reads: map[string]int{}}
	f.s.Tmux = ct
	f.s.Looked = look
	f.s.Tick()

	assert.False(t, f.s.State.Role("ops").Up, "the down stands")
	assert.True(t, f.s.State.Role("ops").Held)
	assert.Empty(t, f.tm.argv["ops"], "not started again")
	assert.Positive(t, ct.count("ops", "probe"), "a role changed since the look is read live")
}

// A role another command typed into between the look and the lock is read live; one nothing changed is read from the look,
// its registry session and conversation size too.
func TestARoleChangedSinceTheLookIsReadLive(t *testing.T) {
	f, ct, _ := lookFixture(t)
	reg := newReadReg(f.rg, 0)
	f.s.Reg = reg

	look := takeLookOf(t, f, *f.now)
	before := maps.Clone(reg.reads)

	// zmina send typed a line into qa meanwhile.
	f.s.State.Role("qa").TypedAt = *f.now

	f.s.Looked = look
	f.s.Tick()

	assert.Positive(t, ct.count("qa", "probe"), "qa changed since the look: read live")
	assert.Zero(t, ct.count("docs", "probe", "capture"), "docs did not: read from the look")

	pid := fmt.Sprintf("pid:%d", f.tm.up["docs"])
	assert.Equal(t, before[pid], reg.reads[pid], "docs' session is the look's")

	pid = fmt.Sprintf("pid:%d", f.tm.up["qa"])
	assert.Greater(t, reg.reads[pid], before[pid], "qa's is read again")
}

// start-size reads the conversations' sessions and fresh starts from the beat's look, taken before the lock: under the
// lock the registry is not asked for a role nothing changed.
func TestStartSizeReadsTheLook(t *testing.T) {
	f := restarting(t, "", 100_000, time.Minute)
	store := &asks.Store{Dir: f.s.Crew.Layout().Asks()}
	f.s.Asks = store
	f.rg.starts = map[string]registry.Start{"sid-designer": heavyStart(54_000)}

	reg := newReadReg(f.rg, 0)
	f.s.Reg = reg
	f.s.Looked = takeLookOf(t, f, *f.now)
	require.Positive(t, reg.reads["start:sid-designer"], "the look read the start")

	reg.reads = map[string]int{}
	unlook := f.s.useLook()

	did := f.s.startSize(*f.now)
	require.Len(t, did, 1)
	assert.Contains(t, did[0], "fresh sessions start at 54k tokens")
	assert.Zero(t, reg.total(), "nothing asked of the registry under the lock")

	unlook()
	assert.Same(t, reg, f.s.Reg, "the shift's own registry again")
}

// So does trim, up to the /compact it types: the conversation's size is the look's.
func TestTrimReadsTheLook(t *testing.T) {
	f := fixtureWith(t, trimCrew)
	f.s.Tick()

	*f.now = f.now.Add(3 * time.Minute)
	f.rg.context["sid-dispatcher"] = 362_000
	f.status("dispatcher", "idle", f.now.Add(-10*time.Minute))

	reg := newReadReg(f.rg, 0)
	f.s.Reg = reg
	f.s.Looked = takeLookOf(t, f, *f.now)
	require.Positive(t, reg.reads["last:sid-dispatcher"], "the look read the conversation's end")

	reg.reads = map[string]int{}
	did := f.s.Tick()

	assert.Contains(t, did, "dispatcher: /compact, context 362k over 150k")
	assert.Zero(t, reg.reads["last:sid-dispatcher"], "its size is the look's")
}
