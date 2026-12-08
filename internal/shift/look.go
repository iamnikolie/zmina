package shift

import (
	"fmt"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// LookFresh is how old a look taken before the lock may be when the beat starts (its tmux look's At, when it was done): an
// older one is not used, and the caller takes another before it takes the lock again. Age is not all: a role another
// command changed since the look was taken is read live whatever the look's age (BeatLook.Roles).
const LookFresh = 5 * time.Second

// paneInput is a tmux that reads a pane's input line by the pane's id, without looking its session up first
// (tmux.Client.InputPane).
type paneInput interface {
	InputPane(id string) (draft, suggestion string, ok bool, err error)
}

// lookTmux is the beat's tmux: a role's pane and its screen are read from the look taken at the beat's start, until the
// beat does something to that role (starts, kills, types, presses keys); from then on each read of it asks tmux. What
// an action is decided on is never the look's: the input line and whether a terminal is attached are always read live
// (the input line by the pane's id the look gave), a dead pane whose exit status tmux did not say yet is asked again, and
// what a key answers on screen (trust) is read through liveTmux. The first act on a role read from the look asks for its
// pane first (recheck), so a look seconds old never has zmina type into, press keys in or kill another pane.
type lookTmux struct {
	Tmux
	look    *tmux.Look
	touched map[string]bool
}

// lookLister is lookTmux over a tmux that lists its sessions (reconcile: orphans).
type lookLister struct {
	*lookTmux
	sessionLister
}

// newLookTmux is the beat's tmux over its look; the roles in changed (changed since the look, changedSince) are read live
// from the start, as if the beat had touched them.
func newLookTmux(inner Tmux, look *tmux.Look, changed map[string]bool) (Tmux, *lookTmux) {
	l := &lookTmux{Tmux: inner, look: look, touched: map[string]bool{}}
	for name := range changed {
		l.touched[name] = true
	}

	if sl, ok := inner.(sessionLister); ok {
		return lookLister{lookTmux: l, sessionLister: sl}, l
	}

	return l, l
}

// seen is the role's session as the look saw it, when the look still stands for it.
func (l *lookTmux) seen(name string) (tmux.Seen, bool) {
	if l.touched[name] {
		return tmux.Seen{}, false
	}

	s, ok := l.look.Panes[name]

	return s, ok
}

func (l *lookTmux) touch(name string) { l.touched[name] = true }

// Probe is the pane the look saw; a session the look did not see was not on the server.
func (l *lookTmux) Probe(name string) (tmux.Pane, error) {
	if l.touched[name] {
		return l.Tmux.Probe(name)
	}

	s, ok := l.look.Panes[name]
	if !ok {
		return tmux.Pane{State: tmux.Absent}, nil
	}

	// tmux 3.4 marks a pane dead before it has reaped its process and knows the status: exitOf asks until it says.
	if s.Pane.State == tmux.Dead && s.Pane.Exit == "" {
		return l.Tmux.Probe(name)
	}

	return s.Pane, nil
}

// Attached is always asked of tmux: it guards a down, a release, a clear and a restart, and a terminal attached since the
// look is the owner at the keyboard.
func (l *lookTmux) Attached(name string) (bool, error) { return l.Tmux.Attached(name) }

func (l *lookTmux) Capture(name string, lines int) (string, error) {
	if s, ok := l.seen(name); ok {
		if text, ok := s.Capture(lines); ok {
			return text, nil
		}
	}

	return l.Tmux.Capture(name, lines)
}

func (l *lookTmux) Prompt(name string) (string, bool, error) {
	draft, _, ok, err := l.Input(name)

	return draft, ok, err
}

func (l *lookTmux) Input(name string) (string, string, bool, error) {
	if s, ok := l.seen(name); ok && s.Pane.State == tmux.Up {
		if pi, ok := l.Tmux.(paneInput); ok {
			return pi.InputPane(s.Pane.ID)
		}
	}

	return l.Tmux.Input(name)
}

func (l *lookTmux) Start(name, dir string, env []string, argv []string) error {
	l.touch(name)

	return l.Tmux.Start(name, dir, env, argv)
}

// errPaneChanged is a write the beat would have made on what its look saw of a pane that is no longer so: it is not made,
// and nothing reached the pane (tmux.ErrNotTyped); the next beat looks again.
var errPaneChanged = fmt.Errorf("%w: the pane changed since the beat's look", tmux.ErrNotTyped)

// recheck is the pane asked for again right before the beat first acts on a role it read from the look: one that is not
// the pane the look saw (another, or no longer up or dead as it was) is not acted on. From then on the role is touched and
// every read of it asks tmux.
func (l *lookTmux) recheck(name string) error {
	seen, ok := l.seen(name)
	l.touch(name)

	if !ok {
		return nil
	}

	p, err := l.Tmux.Probe(name)
	if err != nil {
		return err
	}

	if p.ID != seen.Pane.ID || p.State != seen.Pane.State {
		return errPaneChanged
	}

	return nil
}

func (l *lookTmux) Kill(name string) error {
	if err := l.recheck(name); err != nil {
		return err
	}

	return l.Tmux.Kill(name)
}

func (l *lookTmux) Type(name, text string) error {
	if err := l.recheck(name); err != nil {
		return err
	}

	return l.Tmux.Type(name, text)
}

func (l *lookTmux) TypeLines(name, text string) error {
	if err := l.recheck(name); err != nil {
		return err
	}

	return l.Tmux.TypeLines(name, text)
}

func (l *lookTmux) Keys(name string, keys ...string) error {
	if err := l.recheck(name); err != nil {
		return err
	}

	return l.Tmux.Keys(name, keys...)
}

func (l *lookTmux) KeepScreens(name string) error {
	if err := l.recheck(name); err != nil {
		return err
	}

	return l.Tmux.KeepScreens(name)
}

// beatLook is the look the beat reads tmux and the registry from: the caller's, while fresh; nil (the beat asks for each
// read) when there is none. The caller's look is used once.
func (s *Shift) beatLook() *BeatLook {
	look := s.Looked
	s.Looked = nil

	if look == nil || look.Tmux == nil || s.Now().Sub(look.Tmux.At) > LookFresh {
		return nil
	}

	return look
}

// useLook makes the beat's tmux and registry read from its look (beatLook); it returns what puts them back.
func (s *Shift) useLook() func() {
	tm, reg := s.Tmux, s.Reg

	look := s.beatLook()
	if look == nil {
		return func() {}
	}

	wrapped, lt := newLookTmux(tm, look.Tmux, changedSince(s.State, look.Roles))
	s.Tmux = wrapped

	if reg != nil {
		s.Reg = newLookRegistry(reg, look, lt)
	}

	return func() { s.Tmux, s.Reg = tm, reg }
}

// liveTmux is the tmux behind the beat's look: what a key is chosen on is read from it, never from the look.
func (s *Shift) liveTmux() Tmux {
	switch l := s.Tmux.(type) {
	case *lookTmux:
		return l.Tmux
	case lookLister:
		return l.Tmux
	}

	return s.Tmux
}

// beatLedger is the beat's ledger: the task files are read once a beat, not once for every role that asks, and again
// only after the beat writes a task.
type beatLedger struct {
	Tasks
	all, active         []task.Task
	allErr              error
	bad                 map[string]string
	haveAll, haveActive bool
	scanned             bool
}

// scanningLedger is beatLedger over a store that names the files it could not read (wholeLedger); unreadableLedger over one
// that says them (reportUnreadable), asked as it is, once a beat; scanningUnreadable over one that does both (task.Store).
type (
	scanningLedger struct {
		*beatLedger
	}
	unreadableLedger struct {
		*beatLedger
		unreadableStore
	}
	scanningUnreadable struct {
		scanningLedger
		unreadableStore
	}
)

func newBeatLedger(inner Tasks) Tasks {
	b := &beatLedger{Tasks: inner}
	_, scans := inner.(scanningStore)
	u, says := inner.(unreadableStore)

	switch {
	case scans && says:
		return scanningUnreadable{scanningLedger{b}, u}
	case scans:
		return scanningLedger{b}
	case says:
		return unreadableLedger{b, u}
	default:
		return b
	}
}

// scan reads a scanning store once, which answers All, Active and ScanFiles as task.Store does from its one read.
func (b *beatLedger) scan() bool {
	sc, ok := b.Tasks.(scanningStore)
	if !ok {
		return false
	}

	if !b.scanned {
		b.all, b.bad, b.allErr = sc.ScanFiles()
		b.active = nil

		for _, t := range b.all {
			if t.State.Active() {
				b.active = append(b.active, t)
			}
		}

		b.scanned, b.haveAll, b.haveActive = true, true, true
	}

	return true
}

func (b *beatLedger) All() ([]task.Task, error) {
	if !b.scan() && !b.haveAll {
		b.all, b.allErr = b.Tasks.All()
		b.haveAll = true
	}

	if b.allErr != nil {
		return nil, b.allErr
	}

	return slices.Clone(b.all), nil
}

func (b *beatLedger) Active() []task.Task {
	if !b.scan() && !b.haveActive {
		b.active = b.Tasks.Active()
		b.haveActive = true
	}

	return slices.Clone(b.active)
}

func (s scanningLedger) ScanFiles() ([]task.Task, map[string]string, error) {
	s.scan()

	if s.allErr != nil {
		return nil, nil, s.allErr
	}

	return slices.Clone(s.all), s.bad, nil
}

func (b *beatLedger) forget() {
	b.all, b.active, b.allErr, b.bad = nil, nil, nil, nil
	b.haveAll, b.haveActive, b.scanned = false, false, false
}

func (b *beatLedger) Add(t task.Task, now time.Time) (task.Task, error) {
	b.forget()

	return b.Tasks.Add(t, now)
}

func (b *beatLedger) Put(t task.Task) error {
	b.forget()

	return b.Tasks.Put(t)
}
