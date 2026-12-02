package shift

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
)

const (
	// goOnOpening opens the line that tells a role to go on with its open task once the ticker's act on its conversation is
	// over (a restart called off, a compaction it typed): a line for that conversation only (sessionBoundOpenings).
	goOnOpening = "[zmina] go on: "
	// goOnStall is how long a role told to go on may sit idle with the task still open before the dispatcher hears of it.
	goOnStall = 10 * time.Minute
)

// GoOn is the line a role was told to go on with (goOn): when it was queued, in which conversation, for which open tasks
// and why. Turn is the end of the first turn seen after it was delivered, the one the line began; a later turn is work going
// on. While the line waits undelivered, a turn that ends is other work, and retires it (goOnHolds). Kept until the role goes
// on, the tasks are no longer open there, or the dispatcher was told it sat (stalled).
type GoOn struct {
	At      time.Time `json:"at"`
	Session string    `json:"session"`
	Tasks   []string  `json:"tasks"`
	Why     string    `json:"why"`
	Turn    time.Time `json:"turn,omitzero"`
}

// GoOnDue is a go-on line owed to a role (goOn): the ticker's act on its conversation is over (Since: the compaction, the
// restart called off), in conversation Session, and why. It is kept, so that a role that cannot be told at once (its status
// still busy with background work, a line or a draft in the way, the owner's talk) is told once it can (goOnDue), and
// dropped once that is no longer the case: a turn ended after Since (the role is at work again), its tasks no longer open
// there, another conversation, the role down or going down. Session is "" when the act's end found the role's conversation
// not to be read (tmux did not answer, the registry did not read): the first look that reads it binds the debt to it.
type GoOnDue struct {
	Since   time.Time `json:"since"`
	Session string    `json:"session"`
	Why     string    `json:"why"`
}

// goOn records, once the ticker's act on a role's conversation is over (why: a restart called off, a compaction it typed;
// since: when it was over), that the role is owed the line telling it to go on with the open tasks it holds: the act left it
// on an empty prompt, and nothing else would start its next turn. The line is queued at once when the role can take it,
// else at a later beat (goOnDue). Never to the dispatcher. It returns a line for the log when the line was queued.
func (s *Shift) goOn(name, why string, since time.Time) string {
	if name == s.Crew.Dispatcher {
		return ""
	}

	sess, down := s.observe(name)
	if down {
		return ""
	}

	// A conversation not read this time is no proof the role is gone: the debt is kept unbound, for the next look (goOnVoid).
	id := ""
	if sess != nil {
		id = sess.SessionID
	}

	s.State.Role(name).GoOnDue = &GoOnDue{Since: since, Session: id, Why: why}

	return s.goOnDue(name, s.Now())
}

// goOnDue queues the go-on line a role is owed (GoOnDue), when it can take it: a seat that sits idle at its prompt, its
// input line empty, with nothing queued, posted or typed for it (a line that waits starts its turn anyway), and not while
// the owner talks with it (restartOwnerQuiet). Until then the debt is kept for the next beat; it is dropped when it no
// longer holds (goOnVoid). The line is a queued line like any other: it goes when the role is idle. It returns a line for
// the log.
func (s *Shift) goOnDue(name string, now time.Time) string {
	rs := s.State.Role(name)

	d := rs.GoOnDue
	if d == nil {
		return ""
	}

	ids, void, err := s.goOnVoid(name, d)
	if err != nil {
		return ""
	}

	if void != "" {
		rs.GoOnDue = nil
		s.log(name, "go-on-void", "", d.Why+": "+void)

		return ""
	}

	// A line its conversation showed (the note's request) is settled first, as a beat or a turn's end settles it.
	s.followPosted(name, now)

	if len(rs.Inbox) > 0 || len(rs.Posted) > 0 || rs.Sent != nil || !s.ready(name, now) {
		return ""
	}

	if now.Sub(s.OwnerLine(name)) < restartOwnerQuiet {
		return ""
	}

	if draft, _, ok, err := s.Tmux.Input(name); err != nil || !ok || draft != "" {
		return ""
	}

	rs.GoOnDue = nil
	s.enqueue(name, goOnLine(d.Why, ids), Facts{From: "zmina", Task: ids[0]})
	rs.GoOn = &GoOn{At: now, Session: d.Session, Tasks: ids, Why: d.Why}
	s.log(name, "go-on", strings.Join(ids, ","), d.Why)

	return name + ": told to go on with " + strings.Join(ids, ", ") + " (" + d.Why + ")"
}

// goOnVoid says why a go-on line owed to a role no longer holds ("" when it does, with the open tasks it is for): the role
// is down or going down, in another conversation, at work again (a turn ended after the act), or holds no open task. An
// error is what could not be read (tmux, the registry, the transcript, the ledger): nothing is decided, the debt is kept.
// A debt not yet bound to a conversation is bound to the one read now.
func (s *Shift) goOnVoid(name string, d *GoOnDue) ([]string, string, error) {
	rs := s.State.Role(name)

	if !rs.Downing.IsZero() || !rs.Releasing.IsZero() {
		return nil, "the role is going down", nil
	}

	sess, down := s.observe(name)

	switch {
	case down:
		return nil, "the role is down", nil
	case sess == nil:
		return nil, "", errUnseen
	case d.Session == "":
		d.Session = sess.SessionID
	case sess.SessionID != d.Session:
		return nil, "another conversation", nil
	}

	turn, err := s.registryFor(name).Last(sess.SessionID)
	if err != nil {
		return nil, "", err
	}

	if turn.Ended && turn.At.After(d.Since) {
		return nil, "a turn ended since: it went on", nil
	}

	ids, err := s.openHeld(name)
	if err != nil {
		return nil, "", err
	}

	if len(ids) == 0 {
		return nil, "no open task", nil
	}

	return ids, "", nil
}

// errUnseen is a role's conversation that could not be read: tmux did not answer, the registry did not read, or the
// process has not written its entry yet. It is neither up nor down, and nothing is decided on it.
var errUnseen = errors.New("the role's conversation could not be read")

// observe is what can be told now of a role's conversation: the session it is up in, or down when that is established
// (zmina put it down, or tmux answered that its process is not running). Neither (nil, false) is a look that told nothing
// (errUnseen): a tmux that did not answer, a registry that did not read, an entry not yet written. session reads the
// same look as nil either way; what retires or drops on a role being down asks observe.
func (s *Shift) observe(name string) (sess *registry.Session, down bool) {
	if !s.State.Role(name).Up {
		return nil, true
	}

	p, err := s.probe(name)
	if err != nil {
		return nil, false
	}

	if p.State != tmux.Up {
		return nil, true
	}

	sess, err = s.registryFor(name).ByPID(p.PID)
	if err != nil || sess == nil || sess.SessionID == "" {
		return nil, false
	}

	return sess, false
}

// openHeld are the ids of the open tasks the role's session holds (heldTasks), from a ledger read whole: one that could not
// be listed, or a task file in it that did not read (it may be this role's open task), is an error, not a role that holds
// nothing.
func (s *Shift) openHeld(name string) ([]string, error) {
	if s.Tasks == nil {
		return nil, nil
	}

	all, err := s.wholeLedger()
	if err != nil {
		return nil, err
	}

	var mine []task.Task

	for _, t := range all {
		if t.State.Active() && t.Role == name {
			mine = append(mine, t)
		}
	}

	return openIDs(s.sessionHeld(name, mine, all)), nil
}

// scanningStore is a ledger that names the task files it could not read beside the ones it read (task.Store).
type scanningStore interface {
	ScanFiles() ([]task.Task, map[string]string, error)
}

// errPartialLedger is a ledger read in part: a task file in it did not read, so what it does not list may still be open.
var errPartialLedger = errors.New("a task file does not read")

// wholeLedger is every task, from a read that left none out: a store that names the files it could not read (All skips
// them) gives an error while one does not read. A store that cannot tell is taken at its All.
func (s *Shift) wholeLedger() ([]task.Task, error) {
	sc, ok := s.Tasks.(scanningStore)
	if !ok {
		return s.Tasks.All()
	}

	all, bad, err := sc.ScanFiles()
	if err != nil {
		return nil, err
	}

	if len(bad) > 0 {
		return nil, fmt.Errorf("%w: %s", errPartialLedger, strings.Join(slices.Sorted(maps.Keys(bad)), ", "))
	}

	return all, nil
}

// isGoOnLine reports whether a line is the go-on line (goOnLine).
func isGoOnLine(line string) bool { return strings.HasPrefix(line, goOnOpening) }

// pruneGoOn retires a go-on line that no longer holds where it waits, in the queue or on the failed list, at every delivery
// pass and beat (pruneTaskInbox): the line is bound to its conversation and to the tasks it names (GoOn), and one that
// would tell a role to go on with a task it no longer holds open, in another conversation, or after it went on by other
// work (a turn ended since it was queued), is dropped with its card. When only some of its tasks are still open the queued
// line is written anew for those. A go-on line zmina no longer tracks is dropped too: nothing says what it is for. A look
// that told nothing (observe, a transcript or ledger that did not read) keeps it as it is.
func (s *Shift) pruneGoOn(name string) {
	rs := s.State.Role(name)

	if !slices.ContainsFunc(rs.Inbox, isGoOnLine) &&
		!slices.ContainsFunc(rs.Failed, func(f Failed) bool { return isGoOnLine(f.Line) }) {
		return
	}

	old, line, why := s.goOnHolds(name)
	before := len(rs.Inbox) + len(rs.Failed)

	head := ""
	if len(rs.Inbox) > 0 {
		head = rs.Inbox[0]
	}

	kept := false
	s.trimInbox(name, func(l string) bool {
		if !isGoOnLine(l) {
			return false
		}

		if l != old || kept {
			return true
		}

		kept = true

		return false
	}, ClosedDropped, "zmina's go-on line no longer holds: "+why)

	s.trimFailed(name, func(f Failed) bool { return isGoOnLine(f.Line) && (f.Line != old || line != old) },
		ClosedDropped, "zmina's go-on line no longer holds: "+why)

	if removed := before - len(rs.Inbox) - len(rs.Failed); removed > 0 {
		s.log(name, "go-on-retired", "", fmt.Sprintf("%d lines: %s", removed, why))
	}

	if kept && line != old {
		if i := slices.Index(rs.Inbox, old); i >= 0 {
			s.replaceQueued(name, i, line, Facts{From: "zmina", Task: rs.GoOn.Tasks[0]}, ClosedDropped,
				"zmina's go-on line names fewer tasks: "+why)
			s.log(name, "go-on-renewed", strings.Join(rs.GoOn.Tasks, ","), why)
		}
	}

	if len(rs.Inbox) == 0 || rs.Inbox[0] != head {
		rs.clearTries()
	}
}

// goOnHolds is the go-on line queued for a role as zmina tracks it (old), the line it is to be now (line: old, or written
// for the tasks of it still open; "" when it no longer holds and the tracking is dropped), and why it changed. The line waits
// undelivered: a turn that ended after it was queued is work the role went on with some other way (a line sent at once, the
// owner's), as goOnVoid reads a debt, and retires it. What could not be read keeps it as it is.
func (s *Shift) goOnHolds(name string) (old, line, why string) {
	rs := s.State.Role(name)

	g := rs.GoOn
	if g == nil {
		return "", "", "zmina tracks none"
	}

	old = goOnLine(g.Why, g.Tasks)

	sess, open, why, known := s.goOnOpen(name, g)
	if known && why == "" {
		turn, err := s.registryFor(name).Last(sess.SessionID)
		switch {
		case err != nil:
			known = false
		case turn.Ended && turn.At.After(g.At):
			why = "a turn ended since it was queued: it went on"
		}
	}

	switch {
	case !known:
		return old, old, ""
	case why != "":
		rs.GoOn = nil

		return "", "", why
	case len(open) == len(g.Tasks):
		return old, old, ""
	}

	g.Tasks = open

	return old, goOnLine(g.Why, open), "some of its tasks are no longer open there"
}

// goOnOpen reads what the go-on line a role was told (g) is still for: the conversation it is up in and the tasks of g still
// open there; why when it no longer holds (the role down or going down, another conversation, none of its tasks open). known
// is false when that could not be read (observe, the ledger): nothing is decided on it.
func (s *Shift) goOnOpen(name string, g *GoOn) (sess *registry.Session, open []string, why string, known bool) {
	rs := s.State.Role(name)

	if !rs.Downing.IsZero() || !rs.Releasing.IsZero() {
		return nil, nil, "the role is going down", true
	}

	sess, down := s.observe(name)

	switch {
	case down:
		return nil, nil, "the role is down", true
	case sess == nil:
		return nil, nil, "", false
	case sess.SessionID != g.Session:
		return nil, nil, "another conversation", true
	}

	ids, err := s.openHeld(name)
	if err != nil {
		return nil, nil, "", false
	}

	for _, id := range ids {
		if slices.Contains(g.Tasks, id) {
			open = append(open, id)
		}
	}

	if len(open) == 0 {
		return nil, nil, "its tasks are no longer open there", true
	}

	return sess, open, "", true
}

// goOnWaits reports a go-on line that waits for a role undelivered, in its queue or on its failed list.
func (s *Shift) goOnWaits(name string) bool {
	rs := s.State.Role(name)

	return slices.ContainsFunc(rs.Inbox, isGoOnLine) ||
		slices.ContainsFunc(rs.Failed, func(f Failed) bool { return isGoOnLine(f.Line) })
}

// openIDs are the ids of the tasks that are open, in their order: a waiting one waits on someone else.
func openIDs(tasks []task.Task) []string {
	var ids []string

	for _, t := range tasks {
		if t.State == task.Open {
			ids = append(ids, t.ID)
		}
	}

	return ids
}

// goOnLine is the line goOn queues: why, the open tasks and where the role reads each and its last checkpoint.
func goOnLine(why string, ids []string) string {
	id := ids[0]
	if len(ids) > 1 {
		id = "<id>"
	}

	return fmt.Sprintf("%s%s; go on with %s (zmina task show %s; your last checkpoint: zmina task checkpoint %s).",
		goOnOpening, why, strings.Join(ids, ", "), id, id)
}

// stalled tells the dispatcher, once, of a role told to go on (goOn) that sat plainly idle goOnStall since with a task it
// was told of still open and no turn after the one the line began: the line did not get it going, and nothing else will.
// A turn after that one, another conversation, the role down or released, the tasks no longer open there: the role went
// on, or it is no longer the case, and nothing is said. A role of a held plan waits: its lines do. Until the line is
// delivered it is the queue's (pruneGoOn), and a look that told nothing (goOnOpen) decides nothing. It returns the note.
func (s *Shift) stalled(name string, now time.Time) string {
	rs := s.State.Role(name)

	g := rs.GoOn
	if g == nil || s.goOnWaits(name) {
		return ""
	}

	sess, open, why, known := s.goOnOpen(name, g)
	if !known {
		return ""
	}

	if why != "" {
		rs.GoOn = nil

		return ""
	}

	turn, err := s.registryFor(name).Last(sess.SessionID)
	if err != nil {
		return ""
	}

	if turn.Ended && turn.At.After(g.At) {
		switch {
		case g.Turn.IsZero():
			g.Turn = turn.At
		case turn.At.After(g.Turn):
			// Another turn after the one the line began: it went on.
			rs.GoOn = nil

			return ""
		}
	}

	if s.planHeld(name, now) || !s.ready(name, now) || len(rs.Inbox) > 0 || s.followPosted(name, now) || rs.Sent != nil {
		return ""
	}

	idle := now.Sub(latest(g.At, quietSince(sess, turn)))
	if idle < goOnStall {
		return ""
	}

	// Someone is typing to it: not sitting.
	if draft, _, ok, err := s.Tmux.Input(name); err != nil || !ok || draft != "" {
		return ""
	}

	rs.GoOn = nil
	note := fmt.Sprintf("%s: holds %s open and sat idle %s after zmina told it to go on (%s); "+
		"look at it: zmina --crew %s peek %s", name, strings.Join(open, ", "), idleFor(idle), g.Why,
		shellWord(s.Crew.Path), shellWord(name))
	s.log(name, "stalled", strings.Join(open, ","), note)

	return note
}
