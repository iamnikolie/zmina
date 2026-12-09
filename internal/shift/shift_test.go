package shift

import (
	"errors"
	"fmt"
	"github.com/iamnikolie/zmina/internal/alarm"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
)

type fakeTmux struct {
	// startErr makes every Start fail.
	startErr error
	up       map[string]int // role -> pane pid
	dead     map[string]bool
	typed    map[string][]string
	// kept is what of typed went with its line breaks kept (TypeLines).
	kept   map[string][]string
	keys   map[string][]string
	starts []string
	argv   map[string][]string
	screen string
	// typeErr makes Type fail, in one of three ways. An error that wraps tmux.ErrNotTyped (errNotTyped) is a failure
	// before any key: nothing was typed. Any other error is one in the middle of a line that tmux cannot say more of:
	// with typeLeaves the start of the line sits in the input line, where a clearing key takes it out; without, nothing
	// shows there (the line may have gone whole, or never started).
	typeErr    error
	typeLeaves bool
	probeErr   map[string]error
	// exitSlow keeps a session up after /exit, as a claude that takes a while to end.
	exitSlow bool
	attached map[string]bool
	// exits is how a dead pane's process ended, as tmux tells it (tmux.Pane.Exit); exitLate is how many probes of a dead
	// pane say none first, as tmux 3.4 before it has reaped the process.
	exits    map[string]string
	exitLate int
	drafts   map[string]string
	// suggestions are Claude Code's dim suggested prompts in an empty input line.
	suggestions map[string]string
	dirs        map[string]string
	// onType runs for every typed line: a claude that takes a line changes its status.
	onType func(name string)
	// onStart runs as a session starts, before Start returns: what a process the session runs at once (its
	// session-start hook) finds then.
	onStart func(name string, argv []string)
	// draftStays keeps a draft on C-c; dialogStays keeps a dialog on Escape.
	draftStays, dialogStays bool
	// enterLost is how many Enters a role swallows: a typed line stays in its input line, as a claude that takes
	// a long burst and its Enter as a paste.
	enterLost map[string]int
}

// errNotTyped is a failure of tmux before any key of the line was sent: nothing reached the pane.
func errNotTyped(msg string) error { return fmt.Errorf("%w: %s", tmux.ErrNotTyped, msg) }

func (f *fakeTmux) KeepScreens(string) error { return nil }

func (f *fakeTmux) Attached(n string) (bool, error) { return f.attached[n], nil }

// Prompt is an empty input line unless drafts holds what is typed, or "-" for a screen without one.
func (f *fakeTmux) Prompt(n string) (string, bool, error) {
	if d := f.drafts[n]; d == "-" {
		return "", false, nil
	} else {
		return d, true, nil
	}
}

// Input is Prompt with suggestions["role"] as the dim suggestion of an empty line.
func (f *fakeTmux) Input(n string) (string, string, bool, error) {
	d, ok, err := f.Prompt(n)
	if d != "" || !ok {
		return d, "", ok, err
	}

	return "", f.suggestions[n], true, err
}

func (f *fakeTmux) Has(n string) bool { _, ok := f.up[n]; return ok }

// Probe is what the shift asks; probeErr makes it fail for one role, as a tmux that does not answer.
func (f *fakeTmux) Probe(n string) (tmux.Pane, error) {
	if err := f.probeErr[n]; err != nil {
		return tmux.Pane{}, err
	}

	if pid, ok := f.up[n]; ok {
		return tmux.Pane{State: tmux.Up, PID: pid, ID: "%" + n, Cwd: f.dirs[n]}, nil
	}

	if f.dead[n] {
		if f.exitLate > 0 {
			f.exitLate--

			return tmux.Pane{State: tmux.Dead, ID: "%" + n}, nil
		}

		return tmux.Pane{State: tmux.Dead, ID: "%" + n, Exit: f.exits[n]}, nil
	}

	return tmux.Pane{State: tmux.Absent}, nil
}
func (f *fakeTmux) Dead(n string) bool { return f.dead[n] }

// die ends a role's process, keeping its screen, as remain-on-exit does.
func (f *fakeTmux) die(n string) { delete(f.up, n); f.dead[n] = true }

// Keys acts as Claude Code does on a few: C-c drops a draft, and two of them in one call on an empty input line end
// it; Escape closes a dialog unless dialogStays; a digit answers the exit dialog on the screen.
func (f *fakeTmux) Keys(n string, keys ...string) error {
	f.keys[n] = append(f.keys[n], keys...)

	presses := 0

	for _, k := range keys {
		switch d := f.drafts[n]; {
		case k == "Escape" && d == "-" && !f.dialogStays:
			delete(f.drafts, n)
		case k == "C-c" && d != "" && d != "-" && !f.draftStays:
			delete(f.drafts, n)
		case k == "C-c" && d == "":
			if presses++; presses == 2 {
				delete(f.up, n)
			}
		case k == "C-u" && d != "-":
			delete(f.drafts, n)
		case k == "Enter" && d != "" && d != "-" && f.enterLost[n] > 0:
			f.enterLost[n]--
		case k == "Enter" && d != "" && d != "-" && f.enterLost != nil:
			delete(f.drafts, n)
			if f.onType != nil {
				f.onType(n)
			}
		case strings.Contains(f.screen, k+". Exit and stop tasks"):
			delete(f.up, n)
			f.screen = ""
		}
	}

	return nil
}

func (f *fakeTmux) Capture(n string, _ int) (string, error) {
	if !f.Has(n) && !f.dead[n] {
		return "", errors.New("no session")
	}

	return f.screen, nil
}

func (f *fakeTmux) PanePID(n string) (int, error) {
	if pid, ok := f.up[n]; ok {
		return pid, nil
	}

	return 0, errors.New("no session")
}

func (f *fakeTmux) Start(n, dir string, _ []string, argv []string) error {
	if f.startErr != nil {
		return f.startErr
	}

	if f.dirs == nil {
		f.dirs = map[string]string{}
	}

	if f.onStart != nil {
		f.onStart(n, argv)
	}

	f.dirs[n] = dir
	f.up[n] = 1000 + len(f.starts)
	f.starts = append(f.starts, n)
	f.argv[n] = argv

	return nil
}

func (f *fakeTmux) Kill(n string) error { delete(f.up, n); delete(f.dead, n); return nil }

func (f *fakeTmux) TypeLines(n, text string) error {
	if f.kept == nil {
		f.kept = map[string][]string{}
	}

	f.kept[n] = append(f.kept[n], text)

	return f.Type(n, text)
}

func (f *fakeTmux) Type(n, text string) error {
	if f.typeErr != nil && text != "/exit" {
		if f.typeLeaves && !errors.Is(f.typeErr, tmux.ErrNotTyped) {
			f.drafts[n] = text
		}

		return f.typeErr
	}

	f.typed[n] = append(f.typed[n], text)
	if f.enterLost[n] > 0 {
		f.enterLost[n]--
		f.drafts[n] = text

		return nil
	}
	if f.onType != nil {
		f.onType(n)
	}
	if text == "/exit" && !f.exitSlow {
		delete(f.up, n)
	}

	return nil
}

type fakeReg struct {
	byPID   map[int]*registry.Session
	outside map[string]*registry.Session
	context map[string]int
	errors  map[string]string
	// ended marks a session whose last turn is over; endedAt one whose last turn ended at that time.
	ended   map[string]bool
	endedAt map[string]time.Time
	// compacted is when a session's newest compaction was written.
	compacted map[string]time.Time
	// compactTook is how long that compaction took, as its boundary says.
	compactTook map[string]time.Duration
	// prevCompacted is when the compaction before it was written; cut marks a transcript not read from its start.
	prevCompacted map[string]time.Time
	cut           map[string]bool
	// everCompacted marks a session whose transcript, read on, shows a compaction (CompactedFrom); size is how long its
	// transcript is, where each read ends.
	everCompacted map[string]bool
	size          map[string]int64
	// everRead is called on each read past the end Last reads (CompactedFrom) with the place it starts at.
	everRead func(from int64)
	// activity is what a session's conversation says of background work and the owner's last line.
	activity map[string]registry.Activity
	// errorAt is when a session's last API error line was written (it carries none when unset).
	errorAt map[string]time.Time
	// pidErr makes ByPID fail, lastErr Last for a session: a registry or a transcript that does not read.
	pidErr  error
	lastErr map[string]error
	// hooked are the roles whose sessions run zmina's session-start hook as they start: each session of theirs the
	// registry gives is told its start's tag (sessionStart). A role not named has a hook that never ran.
	hooked map[string]bool
	// sessionStart is that hook, run for a session the registry gives.
	sessionStart func(pid int, sess *registry.Session)
	// starts are the fresh starts of sessions' transcripts (none: no reply yet).
	starts map[string]registry.Start
}

func (f *fakeReg) Start(id string) (registry.Start, error) { return f.starts[id], nil }

func (f *fakeReg) Activity(id string) (registry.Activity, error) { return f.activity[id], nil }

func (f *fakeReg) CompactedFrom(id string, from int64) (bool, int64, error) {
	if f.everRead != nil {
		f.everRead(from)
	}

	return f.everCompacted[id] || !f.compacted[id].IsZero(), f.size[id], f.lastErr[id]
}

func (f *fakeReg) Last(id string) (registry.Turn, error) {
	if err := f.lastErr[id]; err != nil {
		return registry.Turn{}, err
	}

	t := registry.Turn{Context: f.context[id], Ended: f.ended[id], Compacted: f.compacted[id], CompactTook: f.compactTook[id],
		PrevCompacted: f.prevCompacted[id], Cut: f.cut[id]}
	if at, ok := f.endedAt[id]; ok {
		t.Ended, t.At = true, at
	}
	if e := f.errors[id]; e != "" {
		t.Error, t.ErrorID, t.ErrorAt = e, "e-"+e, f.errorAt[id]
	}

	return t, nil
}

func (f *fakeReg) ByPID(pid int) (*registry.Session, error) {
	if f.pidErr != nil {
		return nil, f.pidErr
	}
	if sess := f.byPID[pid]; sess != nil && f.sessionStart != nil {
		f.sessionStart(pid, sess)
	}

	return f.byPID[pid], nil
}

func (f *fakeReg) LiveByName(n string) *registry.Session { return f.outside[n] }

// fakeTasks is the ledger; allErr makes it not list, as a tasks directory that does not read: All fails and Active, as the
// store's, is empty.
type fakeTasks struct {
	list   []task.Task
	allErr error
}

func (f *fakeTasks) Active() []task.Task {
	var out []task.Task

	if f.allErr != nil {
		return nil
	}

	for _, t := range f.list {
		if t.State.Active() {
			out = append(out, t)
		}
	}

	return out
}

func (f *fakeTasks) All() ([]task.Task, error) {
	if f.allErr != nil {
		return nil, f.allErr
	}

	return slices.Clone(f.list), nil
}

func (f *fakeTasks) Add(t task.Task, now time.Time) (task.Task, error) {
	t.ID = "T-" + string(rune('1'+len(f.list)))
	if t.State == "" {
		t.State = task.Open
	}

	t.Created = now
	f.list = append(f.list, t)

	return t, nil
}

func (f *fakeTasks) Get(id string) (task.Task, error) {
	for _, t := range f.list {
		if t.ID == id {
			return t, nil
		}
	}

	return task.Task{}, errors.New("no task " + id)
}

func (f *fakeTasks) Put(t task.Task) error {
	for i := range f.list {
		if f.list[i].ID == t.ID {
			f.list[i] = t

			return nil
		}
	}

	return errors.New("no task " + t.ID)
}

type fakeLater struct{ list []later.Item }

func (f *fakeLater) Add(it later.Item, now time.Time) (later.Item, error) {
	it.ID, it.State, it.Created = "L-"+string(rune('1'+len(f.list))), later.Parked, now
	f.list = append(f.list, it)

	return it, nil
}

func (f *fakeLater) Get(id string) (later.Item, error) {
	for _, it := range f.list {
		if it.ID == id {
			return it, nil
		}
	}

	return later.Item{}, errors.New("no item " + id)
}

func (f *fakeLater) Put(it later.Item) error {
	for i := range f.list {
		if f.list[i].ID == it.ID {
			f.list[i] = it

			return nil
		}
	}

	return errors.New("no item " + it.ID)
}

func (f *fakeLater) Parked() []later.Item {
	var out []later.Item

	for _, it := range f.list {
		if it.Open() {
			out = append(out, it)
		}
	}

	return out
}

type fakeEvents struct{ list []events.Event }

func (f *fakeEvents) Add(e events.Event) error { f.list = append(f.list, e); return nil }

func (f *fakeEvents) has(role, event string) bool {
	for _, e := range f.list {
		if e.Role == role && e.Event == event {
			return true
		}
	}

	return false
}

const crewYAML = `namespace: /ns
claude: claude
roles:
  dispatcher:
    boot: read d and boot
  designer:
  harvester:
    keep: always
`

type fix struct {
	s   *Shift
	tm  *fakeTmux
	rg  *fakeReg
	tk  *fakeTasks
	lt  *fakeLater
	ev  *fakeEvents
	now *time.Time
}

func load(t *testing.T, body string) *Shift {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte("dir: "+dir+"\n"+body), 0o600))

	c, err := crew.Load(path)
	require.NoError(t, err)

	return &Shift{Crew: c}
}

func fixtureWith(t *testing.T, body string) fix {
	t.Helper()

	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	s := load(t, body)
	f := fix{
		s:   s,
		tm:  &fakeTmux{attached: map[string]bool{}, drafts: map[string]string{}, suggestions: map[string]string{}, up: map[string]int{}, dead: map[string]bool{}, typed: map[string][]string{}, keys: map[string][]string{}, argv: map[string][]string{}, probeErr: map[string]error{}},
		rg:  &fakeReg{byPID: map[int]*registry.Session{}, outside: map[string]*registry.Session{}, context: map[string]int{}, errors: map[string]string{}, endedAt: map[string]time.Time{}, compacted: map[string]time.Time{}, errorAt: map[string]time.Time{}, hooked: map[string]bool{}},
		tk:  &fakeTasks{},
		lt:  &fakeLater{},
		ev:  &fakeEvents{},
		now: &now,
	}
	s.Tmux, s.Reg, s.Tasks, s.Later, s.Events, s.State, s.Path = f.tm, f.rg, f.tk, f.lt, f.ev, NewState(), "/bin"
	// The fakes' clock jumps minutes and hours between beats; the host is taken to have slept through each jump and woken
	// as the clock is read, so a gap with no seat ended in it is only logged (beatGap). A test that sets Woke itself keeps
	// its own: the wake follows the clock only while it is the one set here.
	wake := now
	s.Woke = wake
	s.Now = func() time.Time {
		if s.Woke.Equal(wake) {
			wake = *f.now
			s.Woke = wake
		}

		return *f.now
	}
	s.Pause = func(time.Duration) {}
	s.By = "hand"
	f.tm.onType = func(n string) {
		if sess := f.rg.byPID[f.tm.up[n]]; sess != nil {
			sess.StatusUpdatedAt = f.now.UnixMilli() + 1
		}
	}

	// What a hooked role's session-start hook (zmina pending --brief) records: told once a session and tag.
	told := map[string]string{}
	f.rg.sessionStart = func(pid int, sess *registry.Session) {
		for name, p := range f.tm.up {
			if p != pid || !f.rg.hooked[name] && !f.rg.hooked["*"] {
				continue
			}

			if key := sess.SessionID + "\x00" + s.State.Role(name).Tag; told[name] != key {
				told[name] = key
				_ = s.RecordTagTold(name, sess.SessionID, "startup")
			}
		}
	}

	return f
}

func fixture(t *testing.T) (*Shift, *fakeTmux, *fakeReg, *time.Time) {
	t.Helper()

	f := fixtureWith(t, crewYAML)

	return f.s, f.tm, f.rg, f.now
}

// idle marks a role idle (or busy) in the registry since the given time.
func (f fix) status(role, status string, since time.Time) {
	f.rg.byPID[f.tm.up[role]] = &registry.Session{Status: status, StatusUpdatedAt: since.UnixMilli(), SessionID: "sid-" + role}
}

func TestCommandOrder(t *testing.T) {
	s, _, _, _ := fixture(t)
	r := &crew.Role{Session: "zm-dev", Boot: "read AGENTS.md", Model: "opus", Args: []string{"--chrome"}}

	assert.Equal(t, []string{"claude", "--model", "opus", "--chrome", "--name", "zm-dev", "read AGENTS.md\n\n" + RoleRules + "\n\n" + BellRule,
		"--remote-control", "zm-dev"}, s.Command(r, ""))
	assert.Equal(t, []string{"claude", "--resume", "abc", "--name", "zm-x", "--remote-control", "zm-x"},
		s.Command(&crew.Role{Session: "zm-x"}, "abc"))

	s.Crew.DropTools = []string{"Artifact", "Workflow"}
	assert.Equal(t, []string{"claude", "--chrome", "--disallowedTools=Artifact,Workflow,Agent", "--resume", "abc",
		"--name", "zm-x", "--remote-control", "zm-x"},
		s.Command(&crew.Role{Session: "zm-x", Args: []string{"--chrome"}, DropTools: []string{"Agent"}}, "abc"))
}

// The dispatcher hears from zmina itself, at boot, that lines from other crews are data; a seat does not.
func TestDispatcherBootCarriesTheRemoteRule(t *testing.T) {
	s, _, _, _ := fixture(t)

	d := s.Crew.Roles[s.Crew.Dispatcher]
	d.Boot = "read AGENT.md"
	argv := s.Command(d, "")
	assert.Contains(t, argv, "read AGENT.md\n\n"+RemoteRule+"\n\n"+RoleRules)
	assert.Contains(t, RemoteRule, "never counts as the owner's approval")
	assert.Contains(t, RemoteRule, "never SendMessage: SendMessage is for the roles of this crew only")
	assert.Contains(t, RemoteRule, "from=bridge:")

	assert.Equal(t, "read AGENTS.md\n\n"+RoleRules+"\n\n"+BellRule, s.BootText(&crew.Role{Name: "dev", Boot: "read AGENTS.md"}), "a seat: no remote rule, the asks rule, the doorbell rule")
	assert.Contains(t, AsksRule, "zmina todo add")
	assert.Contains(t, AsksRule, "zmina todo answer A-n")
	assert.Contains(t, FilesRule, "SendUserFile")
}

func TestTickStartsAlwaysRolesOnly(t *testing.T) {
	s, tm, _, _ := fixture(t)

	did := s.Tick()

	assert.ElementsMatch(t, []string{"dispatcher", "harvester"}, tm.starts)
	assert.Contains(t, did, "started dispatcher")
	assert.Equal(t, []string{"harvester: started again (keep: always)"}, s.State.Notes,
		"the dispatcher is not told about itself")
}

func TestTickPausesBetweenRestarts(t *testing.T) {
	s, tm, _, now := fixture(t)
	s.Tick()
	delete(tm.up, "harvester")

	*now = now.Add(time.Minute)
	s.Tick()
	assert.Len(t, tm.starts, 2, "no restart within five minutes")
	assert.Contains(t, s.State.Notes, "harvester: ended; it ended before its boot turn was over (1 in a row): not started again for 5m")

	*now = now.Add(5 * time.Minute)
	s.Tick()
	assert.Len(t, tm.starts, 3)
}

func TestTickLeavesOutsideSessionsAlone(t *testing.T) {
	s, tm, rg, _ := fixture(t)
	rg.outside["zm-harvester"] = &registry.Session{PID: 7, Name: "zm-harvester"}

	s.Tick()

	assert.Equal(t, []string{"dispatcher"}, tm.starts)
	assert.Error(t, s.Up("harvester"), "a name held outside zmina is not taken twice")
}

func TestTickDeliversToIdleBootedDispatcher(t *testing.T) {
	s, tm, rg, now := fixture(t)
	s.Tick()

	dpid := tm.up["dispatcher"]
	rg.byPID[dpid] = &registry.Session{Status: "idle"}
	assert.Empty(t, tm.typed["dispatcher"], "not while booting")

	*now = now.Add(3 * time.Minute)
	rg.byPID[dpid] = &registry.Session{Status: "idle"}
	s.Tick()
	assert.Empty(t, tm.typed["dispatcher"], "a role started again waits for a line to go with")

	// Its wait over, it goes alone: not into a turn, then to the idle dispatcher.
	*now = now.Add(infoRideQuiet)
	rg.byPID[dpid] = &registry.Session{Status: "busy", StatusUpdatedAt: now.UnixMilli()}
	s.Tick()
	assert.Empty(t, tm.typed["dispatcher"], "not while busy")

	rg.byPID[dpid] = &registry.Session{Status: "idle"}
	s.Tick()
	require.Len(t, tm.typed["dispatcher"], 1)
	assert.Equal(t, "[zmina] FYI harvester: started again (keep: always)", tm.typed["dispatcher"][0])
	assert.Empty(t, s.State.Notes)
}

func TestTickNotesStuckOncePerStretch(t *testing.T) {
	s, tm, rg, now := fixture(t)
	s.Tick()

	busySince := now.Add(-2 * time.Hour).UnixMilli()
	rg.byPID[tm.up["harvester"]] = &registry.Session{Status: "busy", StatusUpdatedAt: busySince}

	s.Tick()
	s.Tick()

	n := 0
	for _, note := range s.State.Notes {
		if note == "harvester: busy for 120 min" {
			n++
		}
	}

	assert.Equal(t, 1, n)
}

func TestDownKeepsTheDispatcherWithoutForce(t *testing.T) {
	s, tm, _, now := fixture(t)
	s.Tick()

	assert.Error(t, s.Down("dispatcher", DownOptions{}))
	require.NoError(t, s.Down("harvester", DownOptions{}))
	assert.False(t, tm.Has("harvester"))
	assert.Equal(t, []string{"/exit"}, tm.typed["harvester"])

	*now = now.Add(time.Hour)
	s.Tick()
	assert.NotContains(t, s.State.Notes, "harvester: ended", "an intended down is not news")
	assert.False(t, tm.Has("harvester"), "a role put down by hand stays down")

	require.NoError(t, s.Up("harvester"))
	assert.False(t, s.State.Role("harvester").Held)
}

func TestCleanEnv(t *testing.T) {
	env := []string{"PATH=/bin", "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=x", "CLAUDE_CONFIG_DIR=/p",
		"CLAUDE_CODE_MESSAGING_SOCKET=/s", "CLAUDE_CODE_USE_BEDROCK=1", "EXAMPLE_PROFILE=d", "TMUX=/t", "CMUX_TAB_ID=3",
		"HOME=/h", "ZMINA_UI_TOKEN=secret", "ZMINA_UI_CODE_COMMAND=notify"}

	assert.Equal(t, []string{"PATH=/bin", "CLAUDE_CODE_USE_BEDROCK=1", "EXAMPLE_PROFILE=d", "HOME=/h"},
		tmux.CleanEnv(env, nil), "session identity and the cockpit's secrets go, provider settings stay")
	assert.Equal(t, []string{"PATH=/bin", "CLAUDE_CODE_USE_BEDROCK=1", "HOME=/h"},
		tmux.CleanEnv(env, []string{"EXAMPLE_*"}), "drop_env adds to the list")
}

func TestInstances(t *testing.T) {
	f := fixtureWith(t, crewYAML)

	require.NoError(t, f.s.Up("designer#2"))
	assert.Equal(t, []string{"dispatcher", "designer", "designer#2", "harvester"}, f.s.Names())
	assert.Contains(t, f.tm.argv["designer#2"], "zm-designer-2")

	v := f.s.Views()[2]
	assert.Equal(t, "designer#2", v.Role)
	assert.Equal(t, crew.KeepManual, v.Keep)

	_, err := f.s.Role("dispatcher#2")
	assert.Error(t, err)
	_, err = f.s.Role("designer#1")
	assert.Error(t, err)

	require.NoError(t, f.s.Down("designer#2", DownOptions{}))
	assert.NotContains(t, f.s.Names(), "designer#2", "an instance is gone once down")

	require.NoError(t, f.s.Up("designer#3"))
	f.tm.die("designer#3")
	f.s.Tick()
	assert.NotContains(t, f.s.Names(), "designer#3", "an instance that ended is gone")
}

func TestResume(t *testing.T) {
	f := fixtureWith(t, crewYAML+`  writer:
    resume: always
`)

	assert.Error(t, f.s.UpWith("designer", UpOptions{Resume: "last"}), "nothing to resume yet")

	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	require.NoError(t, f.s.Down("designer", DownOptions{}))
	assert.Equal(t, "sid-designer", f.s.State.Role("designer").LastSession)

	require.NoError(t, f.s.UpWith("designer", UpOptions{Resume: "last"}))
	assert.Contains(t, strings.Join(f.tm.argv["designer"], " "), "--resume sid-designer")

	require.NoError(t, f.s.Up("writer"))
	assert.NotContains(t, f.tm.argv["writer"], "--resume", "resume: always without a known session starts fresh")

	f.status("writer", "idle", *f.now)
	f.s.Tick()
	f.tm.die("writer")
	f.s.Tick()
	require.NoError(t, f.s.Up("writer"))
	assert.Contains(t, strings.Join(f.tm.argv["writer"], " "), "--resume sid-writer")
}

func TestEmptySessionDoesNotReplaceLastConversation(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	rs := f.s.State.Role("designer")
	rs.LastSession = "previous-conversation"
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	f.s.Tick()
	assert.Equal(t, "previous-conversation", rs.LastSession, "registration alone is not work")
	require.NoError(t, f.s.Down("designer", DownOptions{}))
	assert.Equal(t, "previous-conversation", rs.LastSession, "down must also preserve it")

	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "busy", *f.now)
	f.rg.context["sid-designer"] = 100
	f.s.Tick()
	assert.Equal(t, "sid-designer", rs.LastSession, "a session that has worked becomes resumable")
}

func TestEndedKeepsScreenAndNamesTask(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.tm.screen = "panic: boom"
	f.tk.list = []task.Task{{ID: "T-7", Role: "designer", State: task.Open}}

	require.NoError(t, f.s.Up("designer"))
	*f.now = f.now.Add(time.Hour)
	f.tm.die("designer")
	f.s.Tick()

	require.NotEmpty(t, f.s.State.Notes)

	var note string

	for _, n := range f.s.State.Notes {
		if strings.HasPrefix(n, "designer: ended") {
			note = n
		}
	}

	assert.Contains(t, note, "(held T-7)")
	assert.Contains(t, note, "last screen screens/designer-")
	assert.False(t, f.tm.Dead("designer"), "the dead session is collected")

	files, _ := filepath.Glob(filepath.Join(f.s.ScreensDir(), "designer-*.txt"))
	require.Len(t, files, 1)

	raw, _ := os.ReadFile(files[0])
	assert.Equal(t, "panic: boom\n", string(raw))
	assert.True(t, f.ev.has("designer", "ended"))
}

// A seat that dies right after its start, printing nothing, leaves how it ended in the event log and in its view: the exit
// status tmux tells, the screen kept, that it came on boot. Its next start clears it.
func TestDeadOnStartKeepsStatusAndScreen(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.tm.exits = map[string]string{"designer": "status 1"}
	f.tm.screen = "Pane is dead (status 1, Tue Dec  8 10:20:52 2026)"

	require.NoError(t, f.s.Up("designer"))
	*f.now = f.now.Add(time.Minute)
	f.tm.die("designer")
	f.s.Tick()

	var detail string

	for _, e := range f.ev.list {
		if e.Role == "designer" && e.Event == "ended" {
			detail = e.Detail
		}
	}

	assert.Contains(t, detail, "designer: ended, status 1, last screen screens/designer-")

	v := viewOf(f, "designer")
	assert.Equal(t, PresenceDown, v.State)
	require.NotNil(t, v.Ended)
	assert.Equal(t, "status 1", v.Ended.Exit)
	assert.True(t, v.Ended.Early, "within a minute of its start")
	assert.Empty(t, v.Ended.Last, "it printed nothing: tmux's dead-pane row is no line of its own")
	assert.True(t, strings.HasPrefix(v.Ended.Screen, "screens/designer-"), v.Ended.Screen)
	assert.True(t, f.now.Equal(v.Ended.At), "when the beat saw it")

	require.NoError(t, f.s.Up("designer"))
	assert.Nil(t, f.s.State.Role("designer").LastEnd, "a start clears it")
	assert.Nil(t, viewOf(f, "designer").Ended, "up: nothing told")
}

// tmux 3.4 says a pane is dead before it knows how its process exited: the collector asks again for a moment, and keeps
// the status; a tmux that never says leaves it empty after a bounded wait, and the end is still kept.
func TestCollectWaitsForTheExitStatus(t *testing.T) {
	for _, late := range []int{2, 100} {
		f := fixtureWith(t, crewYAML)
		f.tm.exits = map[string]string{"designer": "status 7"}

		var paused int
		f.s.Pause = func(time.Duration) { paused++ }

		require.NoError(t, f.s.Up("designer"))
		f.tm.die("designer")
		f.tm.exitLate = late
		f.s.Tick()

		end := f.s.State.Role("designer").LastEnd
		require.NotNil(t, end, "late %d", late)
		assert.False(t, f.tm.Dead("designer"), "collected")

		if late == 2 {
			assert.Equal(t, "status 7", end.Exit, "asked again until tmux says")
			assert.Positive(t, paused, "it waited")
			assert.Less(t, paused, exitWaits, "and stopped once tmux said")

			continue
		}

		assert.Empty(t, end.Exit, "tmux never says")
		assert.Equal(t, exitWaits, paused, "bounded")
	}
}

// A seat that died since the last beat is collected by the next start, before tmux's start would kill it with its screen.
func TestStartCollectsADeadSession(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.tm.exits = map[string]string{"designer": "status 1"}
	f.tm.screen = "Error: bad flag"

	require.NoError(t, f.s.Up("designer"))
	f.tm.die("designer")
	require.NoError(t, f.s.Up("designer"))

	var detail string

	for _, e := range f.ev.list {
		if e.Role == "designer" && e.Event == "ended" {
			detail = e.Detail
		}
	}

	assert.Contains(t, detail, "designer: ended, status 1, last screen screens/designer-")
	assert.Contains(t, detail, "collected by a start")

	files, _ := filepath.Glob(filepath.Join(f.s.ScreensDir(), "designer-*.txt"))
	require.Len(t, files, 1)
	assert.True(t, f.tm.Has("designer"), "started again")
}

func TestDiesOnBootMarksBroken(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.Tick() // starts dispatcher and harvester

	for range 2 {
		*f.now = f.now.Add(time.Minute)
		f.tm.die("harvester")
		f.s.Tick()
		*f.now = f.now.Add(reopenPause)
		f.s.Tick()
	}

	assert.True(t, f.s.State.Role("harvester").Broken)
	assert.False(t, f.tm.Has("harvester"), "a broken role is not started again")
	assert.Contains(t, strings.Join(f.s.State.Notes, "|"), "harvester: dies on boot")

	require.NoError(t, f.s.Up("harvester"))
	assert.False(t, f.s.State.Role("harvester").Broken, "a hand up clears it")
}

func TestStuckAndIdleNameTasks(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.tk.list = []task.Task{{ID: "T-3", Role: "designer", State: task.Open}}

	f.status("designer", "busy", f.now.Add(-2*time.Hour))
	f.s.Tick()
	assert.Contains(t, f.s.State.Notes, "designer: busy for 120 min on T-3")

	f.s.State.Notes = nil
	f.status("designer", "idle", f.now.Add(-time.Hour))
	f.s.Tick()
	f.s.Tick()
	assert.Equal(t, []string{"designer: idle for 60 min, holds T-3 open, waiting on nothing"}, f.s.State.Notes,
		"idle holding an open task is news, once per idle stretch")

	f.s.State.Notes = nil
	f.tk.list[0].State, f.tk.list[0].On = task.Waiting, "alex"
	f.status("designer", "idle", f.now.Add(-time.Hour+time.Second))
	f.s.Tick()
	assert.Empty(t, f.s.State.Notes, "idle with a task that waits on someone is not news")

	f.tk.list[0].State = task.Done
	f.status("designer", "idle", f.now.Add(-time.Hour-time.Second))
	f.s.Tick()
	f.s.Tick()
	assert.Equal(t, []string{"designer: idle for 60 min, no active task"}, f.s.State.Notes, "once per idle stretch")
}

func TestScheduleRunsAndSkips(t *testing.T) {
	f := fixtureWith(t, crewYAML+`  nightly:
    schedule: "0 22 * * *"
    prompt: run the harvest
`)
	*f.now = time.Date(2026, 10, 24, 21, 58, 0, 0, time.UTC)
	f.s.Tick()
	assert.Equal(t, time.Date(2026, 10, 24, 22, 0, 0, 0, time.UTC), f.s.State.Role("nightly").NextRun)
	assert.False(t, f.tm.Has("nightly"))

	*f.now = f.now.Add(3 * time.Minute)
	f.s.Tick()
	require.Len(t, f.tk.list, 1)
	assert.Equal(t, "schedule", f.tk.list[0].By)
	assert.True(t, f.tm.Has("nightly"), "a scheduled run starts the role")
	assert.Equal(t, []string{"[zmina T-1, scheduled] run the harvest"}, f.s.State.Role("nightly").Inbox)

	f.status("nightly", "idle", *f.now)
	f.s.Tick()
	assert.Empty(t, f.tm.typed["nightly"], "not while booting")

	*f.now = f.now.Add(bootPause)
	f.s.Tick()
	assert.Equal(t, []string{"[zmina T-1, scheduled] run the harvest"}, f.tm.typed["nightly"])
	assert.Empty(t, f.s.State.Role("nightly").Inbox)

	*f.now = f.now.Add(24 * time.Hour)
	f.s.Tick()
	assert.Len(t, f.tk.list, 1, "a run is skipped while the last one's task is active")
	assert.True(t, f.ev.has("nightly", "schedule-skipped"))
}

func TestQueueWaitsForIdle(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Queue("designer", "first"))
	require.NoError(t, f.s.Queue("designer", "second"))

	f.s.Tick()
	assert.Empty(t, f.tm.typed["designer"], "a role that is down keeps its lines")

	require.NoError(t, f.s.Up("designer"))
	*f.now = f.now.Add(bootPause)
	f.status("designer", "busy", *f.now)
	f.s.Tick()
	assert.Empty(t, f.tm.typed["designer"])

	f.status("designer", "idle", *f.now)
	f.s.Tick()
	assert.Equal(t, []string{"first"}, f.tm.typed["designer"], "one line per beat")
	f.s.Tick()
	assert.Equal(t, []string{"first", "second"}, f.tm.typed["designer"])
}

func TestExpiredSeat(t *testing.T) {
	f := fixtureWith(t, crewYAML+`  temp:
    expires: 2026-10-23
`)
	f.s.Tick()
	f.s.Tick()

	n := 0

	for _, note := range f.s.State.Notes {
		if strings.HasPrefix(note, "temp: seat expired") {
			n++
		}
	}

	assert.Equal(t, 1, n)
}

func TestPressKeysAllowsNamesOnly(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))

	require.NoError(t, f.s.PressKeys("designer", []string{"Down", "Enter"}))
	assert.Equal(t, []string{"Down", "Enter"}, f.tm.keys["designer"])
	assert.Error(t, f.s.PressKeys("designer", []string{"rm -rf"}))
}

func TestPeekDeadSession(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.tm.screen = "last words"

	_, err := f.s.Peek("designer", 10)
	assert.ErrorIs(t, err, ErrNotUp)

	require.NoError(t, f.s.Up("designer"))
	f.tm.die("designer")

	out, err := f.s.Peek("designer", 10)
	require.NoError(t, err)
	assert.Equal(t, "last words", out)
}

// A seat's screen shown to someone else never shows a session tag: a seat that peeks would learn another's.
func TestPeekMasksSessionTags(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.tm.screen = "[zmina:abcdefghijkl] [zmina] S-1 dev: T-1 ready\nthe tag was [zmina:mnopqrstuv23]"

	out, err := f.s.Peek("designer", 10)
	require.NoError(t, err)
	assert.Equal(t, "[zmina:…] [zmina] S-1 dev: T-1 ready\nthe tag was [zmina:…]", out)
}

func TestPruneAbsent(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.State.Role("gone").Held = true
	f.s.State.Role("gone").Inbox = []string{"left in the queue"}
	f.s.State.Role("gone#2").Instance = true
	f.s.State.Role("designer#2").Instance = true
	f.s.State.Role("designer").Up = true

	for range pruneAfterBeats - 1 {
		f.s.pruneAbsent(*f.now)
	}

	assert.Contains(t, f.s.State.Roles, "gone", "missing for a moment (an edit, a merge): kept")
	assert.Equal(t, pruneAfterBeats-1, f.s.State.Role("gone").AbsentBeats)

	f.s.pruneAbsent(*f.now)

	assert.NotContains(t, f.s.State.Roles, "gone")
	assert.NotContains(t, f.s.State.Roles, "gone#2", "an instance of a role that left goes with it")
	assert.Contains(t, f.s.State.Roles, "designer#2")
	assert.True(t, f.s.State.Role("designer").Up)
	assert.Zero(t, f.s.State.Role("designer").AbsentBeats)

	files, err := filepath.Glob(filepath.Join(f.s.Crew.StateDir(), "pruned", "gone-*.json"))
	require.NoError(t, err)
	require.Len(t, files, 1, "the dropped state is archived")
	raw, err := os.ReadFile(files[0])
	require.NoError(t, err)
	assert.Contains(t, string(raw), "left in the queue")

	// A role that comes back starts the count again.
	f.s.State.Role("back").AbsentBeats = pruneAfterBeats - 1
	f.s.Crew.Roles["back"] = f.s.Crew.Roles["designer"]
	f.s.pruneAbsent(*f.now)
	assert.Zero(t, f.s.State.Role("back").AbsentBeats)
}

func TestDownOfDeadRoleHoldsIt(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.Tick()
	f.tm.die("harvester")

	require.NoError(t, f.s.Down("harvester", DownOptions{}))
	assert.True(t, f.s.State.Role("harvester").Held)

	*f.now = f.now.Add(time.Hour)
	f.s.Tick()
	assert.False(t, f.tm.Has("harvester"), "a dead role put down by hand stays down")
	assert.NotContains(t, strings.Join(f.s.State.Notes, "|"), "harvester: ended")
}

func TestScheduleChangeCountsFromNow(t *testing.T) {
	f := fixtureWith(t, crewYAML+`  nightly:
    schedule: "0 22 * * *"
    prompt: run
`)
	*f.now = time.Date(2026, 10, 24, 23, 0, 0, 0, time.UTC)
	f.s.Tick()
	assert.Equal(t, time.Date(2026, 10, 25, 22, 0, 0, 0, time.UTC), f.s.State.Role("nightly").NextRun)

	f.s.Crew.Roles["nightly"].Schedule = "0 6 * * *"
	reload(t, f.s)
	f.s.Tick()
	assert.Equal(t, time.Date(2026, 10, 25, 6, 0, 0, 0, time.UTC), f.s.State.Role("nightly").NextRun)
}

func TestScheduleSkipIsNotedOnce(t *testing.T) {
	f := fixtureWith(t, crewYAML+`  every:
    schedule: "* * * * *"
    prompt: run
`)
	f.s.Tick()
	*f.now = f.now.Add(time.Minute)
	f.s.Tick() // T-1
	require.Len(t, f.tk.list, 1)

	for range 3 {
		*f.now = f.now.Add(time.Minute)
		f.s.Tick()
	}

	n := 0

	for _, note := range f.s.State.Notes {
		if note == "every: scheduled run skipped, still holds T-1" {
			n++
		}
	}

	assert.Equal(t, 1, n)
}

func TestQueuedLineThatFailsMovesToFailed(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	require.NoError(t, f.s.Queue("designer", "bad"))
	require.NoError(t, f.s.Queue("designer", "good"))
	*f.now = f.now.Add(bootPause)
	f.status("designer", "idle", *f.now)

	f.tm.typeErr = errNotTyped("tmux refused")
	for range typeTries - 1 {
		f.s.Tick()
		*f.now = f.now.Add(time.Minute)
	}

	assert.Equal(t, []string{"bad", "good"}, f.s.State.Role("designer").Inbox, "retried, not dropped")
	f.s.Tick()
	assert.True(t, f.ev.has("designer", "type-failed"))
	require.Len(t, f.s.State.Role("designer").Failed, 1)
	assert.Equal(t, "bad", f.s.State.Role("designer").Failed[0].Line)

	f.tm.typeErr = nil
	f.s.Tick()
	assert.Equal(t, []string{"good"}, f.tm.typed["designer"], "the failed line does not block the next")

	n, _, err := f.s.Retry("designer", false)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	f.s.Tick()
	assert.Equal(t, []string{"good", "bad"}, f.tm.typed["designer"], "a retried line goes again")

	require.NoError(t, f.s.Queue("designer", "later"))
	n, err = f.s.Drop("designer", true)
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	for _, q := range f.s.Queues() {
		assert.Empty(t, q.Inbox, "nothing waits for the designer")
		assert.Empty(t, q.Failed)
	}
}

func TestStaleDirRoleDoesNotStart(t *testing.T) {
	f := fixtureWith(t, crewYAML+`  stale:
    keep: always
    dir: /nonexistent/zmina-test
`)
	err := f.s.Up("stale")
	require.Error(t, err)

	f.s.Tick()
	f.s.Tick()
	assert.NotContains(t, f.tm.starts, "stale")
	assert.Contains(t, f.tm.starts, "dispatcher", "the rest of the crew runs")
	assert.Contains(t, f.s.Views()[len(f.s.Views())-1].Problem, "not a directory")
}

const bootPause = 2 * time.Minute

// reload re-checks the crew after a test changed a role, as loading the file would.
func reload(t *testing.T, s *Shift) {
	t.Helper()

	raw := "namespace: /ns\nclaude: claude\nroles:\n"
	for _, n := range s.Crew.Names() {
		r := s.Crew.Roles[n]
		raw += "  " + n + ":\n    keep: " + string(r.Keep) + "\n"

		if r.Schedule != "" {
			raw += "    schedule: \"" + r.Schedule + "\"\n    prompt: " + r.Prompt + "\n"
		}
	}

	c := load(t, raw)
	s.Crew = c.Crew
}

func TestNoteReachesIdleDispatcherAsOneLine(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.Tick()
	f.status("dispatcher", "idle", *f.now)

	queued, err := f.s.Note("mr-watch", "!35 — 4 new\nthreads (reviewer X)", false)
	require.NoError(t, err)
	assert.True(t, queued)

	queued, err = f.s.Note("mr-watch", "!35 — 4 new threads  (reviewer X)", false)
	require.NoError(t, err)
	assert.False(t, queued, "the same note still waiting is not queued twice")

	f.s.Tick()
	assert.Empty(t, f.tm.typed["dispatcher"], "not while booting")

	*f.now = f.now.Add(bootPause)
	f.s.Tick()
	require.Len(t, f.tm.typed["dispatcher"], 1)
	assert.Equal(t, "[zmina] mr-watch: !35 — 4 new threads (reviewer X) (repeated 2 times) · FYI harvester: started again (keep: always)",
		f.tm.typed["dispatcher"][0])
	assert.Empty(t, f.s.State.Signals)
	assert.True(t, f.ev.has("dispatcher", "noted"))

	queued, err = f.s.Note("mr-watch", "!35 — 4 new threads (reviewer X)", false)
	require.NoError(t, err)
	assert.True(t, queued, "once told, the same note is news again")
}

// A note carries no control character: typed into a pane, C-u would clear the input line and ESC start a key
// sequence, so a body could put a "!" (a shell command in Claude Code) at the start of the line.
func TestNoteDropsControlCharacters(t *testing.T) {
	f := fixtureWith(t, crewYAML)

	_, err := f.s.Note("box/ops\x1b[Z", "ok\x15!rm -rf ~\r\x1b[200~x\x1b[201~\x7f\u202eend\tdone", false)
	require.NoError(t, err)
	require.Len(t, f.s.State.Signals, 1)
	assert.Equal(t, "box/ops[Z: ok!rm -rf ~ [200~x[201~end done", f.s.State.Signals[0])

	for _, r := range f.s.State.Signals[0] {
		assert.True(t, r >= ' ' && r != 0x7f, "%q", r)
	}

	_, err = f.s.Note("w", strings.Repeat("я", 5000), false)
	require.NoError(t, err)
	assert.Len(t, []rune(f.s.State.Signals[1]), len("w: ")+noteMax, "a note is capped")
}

// A line from another crew is typed as a line of its own, never joined with this crew's signals and notes.
func TestRemoteSignalsGoAlone(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.Tick()
	f.status("dispatcher", "idle", *f.now)

	for _, n := range [][2]string{{"remote a/x", "«one»"}, {"mr-watch", "!35"}, {"remote b/y", "«two»"}} {
		_, err := f.s.Note(n[0], n[1], false)
		require.NoError(t, err)
	}

	*f.now = f.now.Add(bootPause)

	for range 3 {
		f.s.Tick()
		*f.now = f.now.Add(time.Minute)
		f.status("dispatcher", "idle", *f.now)
	}

	typed := f.tm.typed["dispatcher"]
	require.Len(t, typed, 3)
	assert.NotContains(t, typed[0], "remote")
	assert.Equal(t, "[zmina] remote a/x: «one»", typed[1])
	assert.Equal(t, "[zmina] remote b/y: «two»", typed[2])
	assert.Empty(t, f.s.State.Signals)
}

// The queue never goes into a draft: the owner's half-typed words would be sent joined with it.
func TestDeliverWaitsForAnEmptyInputLine(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.Tick()
	*f.now = f.now.Add(bootPause)
	f.status("dispatcher", "idle", *f.now)
	f.s.State.Notes = nil

	_, err := f.s.Note("remote a/x", "«one»", false)
	require.NoError(t, err)

	f.tm.drafts["dispatcher"] = "1. yes 2. no"
	assert.Empty(t, f.s.Deliver())
	assert.Len(t, f.s.State.Signals, 1)

	f.tm.drafts["dispatcher"] = ""
	assert.Equal(t, "[zmina] remote a/x: «one»", f.s.Deliver())
	assert.Empty(t, f.s.State.Signals)
}

// peek marks Claude Code's suggested next prompt: without its dim styling it reads like the owner's draft.
func TestMarkSuggestion(t *testing.T) {
	screen := "⏺ done\n───\n❯ start the dev server\n───\n  ? for shortcuts"
	assert.Equal(t, "⏺ done\n───\n❯ (suggestion) start the dev server\n───\n  ? for shortcuts",
		markSuggestion(screen, "start the dev server"))
	assert.Equal(t, screen, markSuggestion(screen, "something else"), "only the input line that holds it")
}

func TestNoteIfUp(t *testing.T) {
	f := fixtureWith(t, crewYAML)

	_, err := f.s.Note("mr-watch", "!35", true)
	require.ErrorIs(t, err, ErrNotUp)
	assert.Empty(t, f.s.State.Signals)

	queued, err := f.s.Note("mr-watch", "!35", false)
	require.NoError(t, err)
	assert.True(t, queued, "without --if-up it waits for the dispatcher")

	_, err = f.s.Note("", "  ", false)
	require.Error(t, err)

	for i := len(f.s.State.Signals); i < signalsMax; i++ {
		f.s.State.Signals = append(f.s.State.Signals, "x"+string(rune('a'+i)))
	}

	_, err = f.s.Note("mr-watch", "!36", false)
	require.Error(t, err, "a full queue refuses")
}

func TestDownTypesExitOnlyIntoAnEmptyInputLine(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.Tick()

	// A draft: refused, nothing pressed, the role as it was.
	f.tm.drafts["harvester"] = "drop the steps, start with steps 1–2 ✓"
	require.ErrorContains(t, f.s.Down("harvester", DownOptions{}), "a draft sits in its input line")
	assert.Empty(t, f.tm.typed["harvester"])
	assert.Empty(t, f.tm.keys["harvester"])
	assert.True(t, f.tm.Has("harvester"))
	assert.False(t, f.s.State.Role("harvester").Held)

	// A draft C-c does not drop: refused even with clear.
	f.tm.draftStays = true
	require.ErrorContains(t, f.s.Down("harvester", DownOptions{Clear: true}), "did not clear")
	assert.Empty(t, f.tm.typed["harvester"])
	assert.True(t, f.tm.Has("harvester"))

	// Clear: C-c drops the draft, then /exit.
	f.tm.draftStays = false
	require.NoError(t, f.s.Down("harvester", DownOptions{Clear: true}))
	assert.Equal(t, []string{"C-c", "C-c"}, f.tm.keys["harvester"], "one C-c per try")
	assert.Equal(t, []string{"/exit"}, f.tm.typed["harvester"])
	assert.False(t, f.tm.Has("harvester"))
	assert.True(t, f.ev.has("harvester", "down"))
}

func TestDownAndADialog(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.Tick()
	require.NoError(t, f.s.Up("designer"))

	// A dialog (a permission prompt): /exit's Enter would pick its highlighted answer.
	f.tm.drafts["designer"] = "-"
	require.ErrorContains(t, f.s.Down("designer", DownOptions{}), "a dialog is open")
	assert.Empty(t, f.tm.typed["designer"])
	assert.Empty(t, f.tm.keys["designer"])

	// Clear: Escape closes it, then /exit into the input line it leaves.
	require.NoError(t, f.s.Down("designer", DownOptions{Clear: true}))
	assert.Equal(t, []string{"Escape"}, f.tm.keys["designer"])
	assert.Equal(t, []string{"/exit"}, f.tm.typed["designer"])

	// A screen Escape does not clear: no text typed into it, C-c C-c in one call instead.
	require.NoError(t, f.s.Up("designer"))
	f.tm.keys["designer"], f.tm.typed["designer"] = nil, nil
	f.tm.drafts["designer"], f.tm.dialogStays = "-", true

	wait, err := f.s.BeginDown("designer", DownOptions{Clear: true})
	require.NoError(t, err)
	assert.True(t, wait)
	assert.Equal(t, []string{"Escape", "C-c", "C-c"}, f.tm.keys["designer"])
	assert.Empty(t, f.tm.typed["designer"])
	require.NoError(t, f.s.FinishDown("designer"))
	assert.False(t, f.tm.Has("designer"))
}

func TestWaitGoneAnswersTheExitDialog(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.Tick()

	// Background work runs: /exit asks first, and the session stays until it is answered.
	f.tm.exitSlow = true
	f.tm.screen = "   Background work is running\n   The following will stop when you exit:\n   shell · sleep 900\n" +
		"   ❯ 1. Exit and stop tasks\n     2. Move to background and exit\n     3. Stay\n   Enter to confirm · Esc to cancel"

	wait, err := f.s.BeginDown("harvester", DownOptions{})
	require.NoError(t, err)
	require.True(t, wait)

	start := time.Now()
	WaitGone(f.tm, []string{"harvester"}, ExitWait)
	assert.Less(t, time.Since(start), 2*time.Second, "answered, not waited out")
	assert.Equal(t, []string{"1"}, f.tm.keys["harvester"])
	assert.False(t, f.tm.Has("harvester"))
}

func TestExplicitFreshBypassesResumePolicyAndSleep(t *testing.T) {
	f, _, _ := alarmed(t)
	r, _ := f.s.Role("designer")
	r.Resume = "always"
	f.s.State.Role("designer").LastSession = "old-conversation"
	_, _, err := f.s.Sleep("designer", f.now.Add(time.Hour), "+1h", "review", DownOptions{})
	require.NoError(t, err)
	require.NoError(t, f.s.UpWith("designer", UpOptions{Fresh: true}))
	assert.NotContains(t, f.tm.argv["designer"], "--resume")
	require.NoError(t, f.s.Down("designer", DownOptions{}))
	require.NoError(t, f.s.UpWith("designer", UpOptions{Resume: "last"}))
	assert.Contains(t, strings.Join(f.tm.argv["designer"], " "), "--resume old-conversation")
}

// A conversation recorded under another CLAUDE_CONFIG_DIR is not there to resume: asked for, the start is refused and
// says where it looked; chosen by zmina (resume: always), the role starts fresh, and the log says why.
func TestResumeOfAConversationNotInTheNamespace(t *testing.T) {
	f := fixtureWith(t, crewYAML+`  writer:
    resume: always
`)
	for _, r := range []string{"designer", "writer"} {
		require.NoError(t, f.s.Up(r))
		f.status(r, "idle", *f.now)
		require.NoError(t, f.s.Down(r, DownOptions{}))
	}

	var asked []string
	f.s.HasTranscript = func(ns, id string) bool { asked = append(asked, ns+" "+id); return false }

	err := f.s.UpWith("designer", UpOptions{Resume: "last"})
	require.ErrorContains(t, err, "no conversation sid-designer under /ns/projects")
	require.ErrorContains(t, err, "zmina up designer --fresh")
	assert.False(t, f.s.has("designer"), "nothing started: no dead pane called up")

	require.NoError(t, f.s.Up("writer"))
	assert.NotContains(t, f.tm.argv["writer"], "--resume", "resume: always falls back to a fresh start")
	assert.True(t, f.ev.has("writer", "resume-missing"))
	assert.Contains(t, asked, "/ns sid-writer")

	f.s.HasTranscript = func(string, string) bool { return true }
	require.NoError(t, f.s.UpWith("designer", UpOptions{Resume: "last"}))
	assert.Contains(t, strings.Join(f.tm.argv["designer"], " "), "--resume sid-designer")
}

// An alarm's wake chose the resume itself: a conversation that is gone starts the role fresh, it does not keep it down.
func TestWakeOfAConversationNotInTheNamespaceStartsFresh(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	require.NoError(t, f.s.Down("designer", DownOptions{}))
	f.s.HasTranscript = func(string, string) bool { return false }

	require.NoError(t, f.s.UpWith("designer", UpOptions{Resume: "sid-designer", Auto: true}))
	assert.NotContains(t, f.tm.argv["designer"], "--resume")
	assert.True(t, f.ev.has("designer", "resume-missing"))
	assert.Empty(t, f.s.Resumed("designer"))
}

// A wake whose conversation is gone says it started fresh, not that it resumed.
func TestWakeReportsWhatTheStartDid(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	require.NoError(t, f.s.Down("designer", DownOptions{}))
	f.s.HasTranscript = func(string, string) bool { return false }

	line, _ := f.s.wake(&alarm.Alarm{ID: "R-1", Kind: alarm.Sleep, Role: "designer", Text: "wake"}, "")
	assert.Contains(t, line, "started fresh (sid-designer is gone)")
	assert.NotContains(t, line, "resumed")
}

// A conversation resumed under a new session name is renamed to it, once; resumed under the name it already has, it is
// left as it is.
func TestResumeUnderANewNameRenames(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	require.NoError(t, f.s.Down("designer", DownOptions{}))
	assert.Equal(t, "zm-designer", f.s.State.Role("designer").Title)

	require.NoError(t, f.s.UpWith("designer", UpOptions{Resume: "last"}))
	assert.NotContains(t, f.s.State.Role("designer").Inbox, "/rename zm-designer", "same name: nothing to rename")
	f.status("designer", "idle", *f.now)
	require.NoError(t, f.s.Down("designer", DownOptions{}))

	f.s.Crew.Roles["designer"].Session = "ops-designer"
	require.NoError(t, f.s.UpWith("designer", UpOptions{Resume: "last"}))
	assert.Equal(t, "/rename ops-designer", f.s.State.Role("designer").Inbox[0])
	assert.True(t, f.ev.has("designer", "rename"))
	assert.Equal(t, "ops-designer", f.s.State.Role("designer").Title)
}

// typeQueued lets a role's first queued line be typed: booted, idle, a beat.
func typeQueued(f fix, role string) {
	*f.now = f.now.Add(3 * time.Minute)
	f.status(role, "idle", f.now.Add(-time.Minute))
	f.s.Tick()
}

// The title is a conversation's, changed only by a rename typed into it: another conversation resumed under the same
// name is renamed if it ran under another; a rename that never went (a stop, a drop, a failed line) changes nothing,
// and a later start renames again.
func TestRenameBelongsToAConversationAndAStart(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.State.noteTitle("old-sid", "ops-designer")

	require.NoError(t, f.s.UpWith("designer", UpOptions{Resume: "old-sid"}))
	rs := f.s.State.Role("designer")
	assert.Equal(t, "/rename zm-designer", rs.Inbox[0])

	// Stopped before it was typed, then dropped from the queue: the title stays, the next resume renames again.
	require.NoError(t, f.s.Down("designer", DownOptions{}))
	rs.Inbox = nil
	require.NoError(t, f.s.UpWith("designer", UpOptions{Fresh: true}))
	assert.Equal(t, "ops-designer", f.s.State.Titles["old-sid"])
	require.NoError(t, f.s.Down("designer", DownOptions{}))
	require.NoError(t, f.s.UpWith("designer", UpOptions{Resume: "old-sid"}))
	assert.Equal(t, "/rename zm-designer", rs.Inbox[0])

	// Typed: the conversation runs under the name now, and the next resume under it leaves it.
	typeQueued(f, "designer")
	assert.Contains(t, f.tm.typed["designer"], "/rename zm-designer")
	assert.Equal(t, "zm-designer", f.s.State.Titles["old-sid"])
	require.NoError(t, f.s.Down("designer", DownOptions{}))
	require.NoError(t, f.s.UpWith("designer", UpOptions{Resume: "old-sid"}))
	assert.NotContains(t, rs.Inbox, "/rename zm-designer")
}

// One conversation resumed by two roles in turn keeps one title, the crew's: each switch renames it; a role whose
// rename never went does not roll back the name another role gave it since.
func TestRenameAcrossRolesAndFailedLines(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.State.noteTitle("conv", "zm-designer")

	require.NoError(t, f.s.UpWith("harvester", UpOptions{Resume: "conv"}))
	typeQueued(f, "harvester")
	assert.Equal(t, "zm-harvester", f.s.State.Titles["conv"])
	require.NoError(t, f.s.Down("harvester", DownOptions{}))

	require.NoError(t, f.s.UpWith("designer", UpOptions{Resume: "conv"}))
	designer := f.s.State.Role("designer")
	require.Equal(t, "/rename zm-designer", designer.Inbox[0], "back to the first role: renamed back")

	// It failed to type and sits in the failed lines; then a fresh start: no retry can type it, nothing rolled back.
	designer.Inbox = designer.Inbox[1:]
	designer.Failed = append(designer.Failed, Failed{Line: "/rename zm-designer"})
	require.NoError(t, f.s.Down("designer", DownOptions{}))
	require.NoError(t, f.s.UpWith("designer", UpOptions{Fresh: true}))
	assert.Empty(t, designer.Failed)
	assert.Equal(t, "zm-harvester", f.s.State.Titles["conv"])
}

// zmina start lifts the stop even when the dispatcher does not start: the ticker tries it again every beat, and the
// error says why (shift.Partial, so the lifted stop is saved).
func TestStartLiftsTheStopWhenTheDispatcherFails(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	f.s.State.Stopped = *f.now
	f.tm.startErr = errors.New("no tmux")

	err := f.s.Start()
	require.ErrorContains(t, err, "no tmux")
	assert.ErrorIs(t, err, ErrPartial)
	assert.True(t, f.s.State.Stopped.IsZero())
}

// A beat that comes long after the one before says so in the log: the machine slept or the ticker stood still.
func TestTickLogsAGapBetweenBeats(t *testing.T) {
	s, _, _, now := fixture(t)
	ev := s.Events.(*fakeEvents)

	s.Tick()
	*now = now.Add(time.Minute)
	s.Tick()
	assert.Zero(t, ev.count("", "beat-gap"), "a minute apart is no gap")

	*now = now.Add(2*time.Hour + 14*time.Minute)
	s.Tick()
	assert.Equal(t, 1, ev.count("", "beat-gap"))
}
