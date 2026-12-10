package shift

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/stretchr/testify/require"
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
