package sim

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// errNoAnswer is a look that told nothing: a tmux that did not answer, a transcript that did not read.
var errNoAnswer = errors.New("sim: no answer this time")

// World is the machine the shift runs on, made up: the tmux panes of the roles, the Claude sessions in them and their
// conversations, and the clock. It is the shift's Tmux and Registry. Nothing in it runs a program; a line typed into a
// pane is a turn of a made-up seat (Seat), which the engine plays.
type World struct {
	now  time.Time
	woke time.Time

	panes    map[string]*pane
	sessions map[string]*session
	pids     int
	sids     int

	// blind are the roles whose next look tells nothing, by what does not answer: "probe", "registry", "transcript".
	blind map[string]map[string]bool

	// typed is every line that reached a pane in the current step, in order; the engine takes it after the step.
	typed []Delivery
	// onLine is called for a line a pane's seat took (the engine's seat model).
	onLine func(role, text string)
	// onStart is called when a pane starts, with the session it runs.
	onStart func(role, sid string)

	// plan is the Claude plan the seats share, as a status line shows it.
	plan plan
}

// plan is a subscription's two windows: the percent of each spent, and when each starts over. A window starts at the first use
// after the last one ended.
type plan struct {
	five, week             float64
	fiveResets, weekResets time.Time
}

// Delivery is one line that reached a role's input.
type Delivery struct {
	Role string `json:"role"`
	// Sid is the conversation it went to.
	Sid  string `json:"sid"`
	Text string `json:"text"`
}

type pane struct {
	pid  int
	up   bool
	dead bool
	sid  string
}

// session is a Claude conversation as the registry and its transcript show it.
type session struct {
	id     string
	role   string
	busy   bool
	status int64 // statusUpdatedAt, ms
	// context is how full the conversation is; ended and at the last turn's end; compacted the newest compaction.
	context   int
	ended     bool
	at        time.Time
	compacted time.Time
	// turns is every end of a turn, in order: what went on after a moment is read from it.
	turns []time.Time
}

func newWorld(start time.Time) *World {
	return &World{now: start, panes: map[string]*pane{}, sessions: map[string]*session{}, blind: map[string]map[string]bool{}}
}

// Now is the world's clock.
func (w *World) Now() time.Time { return w.now }

func (w *World) blinded(role, what string) bool { return w.blind[role][what] }

// --- tmux

// Probe is up, dead (the process ended, the screen kept) or absent.
func (w *World) Probe(name string) (tmux.Pane, error) {
	if w.blinded(name, "probe") {
		return tmux.Pane{}, errNoAnswer
	}

	p := w.panes[name]

	switch {
	case p == nil:
		return tmux.Pane{State: tmux.Absent}, nil
	case p.up:
		return tmux.Pane{State: tmux.Up, PID: p.pid, ID: "%" + name}, nil
	case p.dead:
		return tmux.Pane{State: tmux.Dead, ID: "%" + name}, nil
	}

	return tmux.Pane{State: tmux.Absent}, nil
}

// Start runs a made-up claude: a new conversation, or the one --resume names. Its boot turn begins at once.
func (w *World) Start(name, _ string, _ []string, argv []string) error {
	w.pids++
	sid := ""

	if i := slices.Index(argv, "--resume"); i >= 0 && i+1 < len(argv) {
		sid = argv[i+1]
	}

	if sid == "" || w.sessions[sid] == nil {
		w.sids++
		if sid == "" {
			sid = fmt.Sprintf("sid-%s-%d", strings.ReplaceAll(name, "#", "-"), w.sids)
		}

		w.sessions[sid] = &session{id: sid, role: name}
	}

	w.panes[name] = &pane{pid: 1000 + w.pids, up: true, sid: sid}

	if w.onStart != nil {
		w.onStart(name, sid)
	}

	return nil
}

func (w *World) Kill(name string) error {
	delete(w.panes, name)

	return nil
}

// Type types one line and Enter into the role's input: the seat takes it. "/exit" ends the process; "/clear" begins a
// new conversation.
func (w *World) Type(name, text string) error {
	p := w.panes[name]
	if p == nil || !p.up {
		return fmt.Errorf("sim: %s: no pane: %w", name, tmux.ErrNotTyped)
	}

	w.typed = append(w.typed, Delivery{Role: name, Sid: p.sid, Text: text})

	switch text {
	case "/exit":
		w.die(name)

		return nil
	case "/clear":
		w.sids++
		sid := fmt.Sprintf("sid-%s-%d", strings.ReplaceAll(name, "#", "-"), w.sids)
		w.sessions[sid] = &session{id: sid, role: name, ended: true, at: w.now}
		p.sid = sid
	}

	if w.onLine != nil {
		w.onLine(name, text)
	}

	return nil
}

func (w *World) TypeLines(name, text string) error {
	return w.Type(name, strings.ReplaceAll(text, "\n", " "))
}

// Keys: two C-c on an empty input end the process, as Claude Code does; the rest change nothing here.
func (w *World) Keys(name string, keys ...string) error {
	if p := w.panes[name]; p == nil || !p.up {
		return errors.New("sim: no pane")
	}

	if strings.Count(strings.Join(keys, " "), "C-c") >= 2 {
		w.die(name)
	}

	return nil
}

func (w *World) Capture(name string, _ int) (string, error) {
	if w.panes[name] == nil {
		return "", errors.New("sim: no pane")
	}

	return "", nil
}

func (w *World) KeepScreens(string) error      { return nil }
func (w *World) Attached(string) (bool, error) { return false, nil }

// Prompt is an empty input line on screen.
func (w *World) Prompt(name string) (string, bool, error) {
	if w.panes[name] == nil {
		return "", false, errors.New("sim: no pane")
	}

	return "", true, nil
}

func (w *World) Input(name string) (string, string, bool, error) {
	d, ok, err := w.Prompt(name)

	return d, "", ok, err
}

// die ends a role's process mid-turn or not: the screen stays, the conversation stops where it was.
func (w *World) die(name string) {
	if p := w.panes[name]; p != nil {
		p.up, p.dead = false, true
	}
}

// --- registry

// ByPID is the session a pane's process runs; a look that tells nothing is no session.
func (w *World) ByPID(pid int) (*registry.Session, error) {
	for name, p := range w.panes {
		if p.pid != pid || !p.up {
			continue
		}

		if w.blinded(name, "registry") {
			return nil, nil
		}

		s := w.sessions[p.sid]
		status := "idle"

		if s.busy {
			status = "busy"
		}

		return &registry.Session{PID: pid, SessionID: s.id, Name: name, Status: status, StatusUpdatedAt: s.status}, nil
	}

	return nil, nil
}

func (w *World) LiveByName(string) *registry.Session { return nil }

// Last is the end of a conversation's transcript.
func (w *World) Last(sid string) (registry.Turn, error) {
	s := w.sessions[sid]
	if s == nil {
		return registry.Turn{}, nil
	}

	if w.blinded(s.role, "transcript") {
		return registry.Turn{}, errNoAnswer
	}

	return registry.Turn{Context: s.context, Ended: s.ended, At: s.at, Compacted: s.compacted}, nil
}

// Activity: no background work, no owner's line.
func (w *World) Activity(string) (registry.Activity, error) { return registry.Activity{}, nil }

// --- what the engine does to the world

func (w *World) session(role string) *session {
	p := w.panes[role]
	if p == nil || !p.up {
		return nil
	}

	return w.sessions[p.sid]
}

// begin starts a turn in the role's conversation.
func (w *World) begin(role string) {
	if s := w.session(role); s != nil {
		s.busy, s.ended, s.status = true, false, w.now.UnixMilli()
	}
}

// end ends the turn in progress, the conversation grown by grow (a compaction leaves it at grow).
func (w *World) end(role string, grow int, compacted bool) {
	s := w.session(role)
	if s == nil {
		return
	}

	s.busy, s.ended, s.at, s.status = false, true, w.now, w.now.UnixMilli()
	s.turns = append(s.turns, w.now)

	if compacted {
		s.compacted, s.context = w.now, grow

		return
	}

	s.context += grow
}

// turnsAfter counts the ends of turns in a conversation after a moment.
func (w *World) turnsAfter(sid string, at time.Time) int {
	s := w.sessions[sid]
	if s == nil {
		return 0
	}

	n := 0

	for _, t := range s.turns {
		if t.After(at) {
			n++
		}
	}

	return n
}

// up reports whether the role's process runs, and in which conversation.
func (w *World) up(role string) (string, bool) {
	p := w.panes[role]
	if p == nil || !p.up {
		return "", false
	}

	return p.sid, true
}

// burn spends a percent of the five-hour window (and a tenth of it of the week's), each window started anew when it has ended.
func (w *World) burn(pct float64) {
	w.roll()

	if w.plan.fiveResets.IsZero() {
		w.plan.fiveResets = w.now.Add(5 * time.Hour)
	}

	if w.plan.weekResets.IsZero() {
		w.plan.weekResets = w.now.Add(7 * 24 * time.Hour)
	}

	w.plan.five = min(100, w.plan.five+pct)
	w.plan.week = min(100, w.plan.week+pct/10)
}

// roll ends the windows whose reset has come.
func (w *World) roll() {
	if !w.plan.fiveResets.IsZero() && !w.now.Before(w.plan.fiveResets) {
		w.plan.five, w.plan.fiveResets = 0, time.Time{}
	}

	if !w.plan.weekResets.IsZero() && !w.now.Before(w.plan.weekResets) {
		w.plan.week, w.plan.weekResets = 0, time.Time{}
	}
}

// fill spends the five-hour window up to pct, ending at resets: a plan limit hit.
func (w *World) fill(pct float64, resets time.Time) {
	w.roll()
	w.plan.five, w.plan.fiveResets = max(w.plan.five, pct), resets

	if w.plan.weekResets.IsZero() {
		w.plan.weekResets = w.now.Add(7 * 24 * time.Hour)
	}
}

// Statusline is the status-line JSON a Claude session draws now (what zmina's limits tap reads); nil when no session runs to
// draw one, or the plan has not been used since its windows ended.
func (w *World) Statusline() []byte {
	w.roll()

	if w.plan.fiveResets.IsZero() && w.plan.weekResets.IsZero() {
		return nil
	}

	up := false

	for _, p := range w.panes {
		up = up || p.up
	}

	if !up {
		return nil
	}

	window := func(used float64, resets time.Time) string {
		if resets.IsZero() {
			return fmt.Sprintf(`{"used_percentage":%g}`, used)
		}

		return fmt.Sprintf(`{"used_percentage":%g,"resets_at":%d}`, used, resets.Unix())
	}

	return fmt.Appendf(nil, `{"rate_limits":{"five_hour":%s,"seven_day":%s}}`, window(w.plan.five, w.plan.fiveResets),
		window(w.plan.week, w.plan.weekResets))
}

// Woke is when the machine last woke from a sleep (a clock jump); zero before the first.
func (w *World) Woke() time.Time { return w.woke }
