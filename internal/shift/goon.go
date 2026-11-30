package shift

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/task"
)

const (
	// goOnOpening opens the line that tells a role to go on with its open task once the ticker's act on its conversation is
	// over (a restart called off, a compaction it typed): a line for that conversation only (sessionBoundOpenings).
	goOnOpening = "[zmina] go on: "
	// goOnStall is how long a role told to go on may sit idle with the task still open before the dispatcher hears of it.
	goOnStall = 10 * time.Minute
)

// GoOn is the line a role was told to go on with (goOn): when it was queued, in which conversation, for which open tasks
// and why. Turn is the end of the first turn seen after it, the one the line began; a later turn is work going on. Kept
// until the role goes on, the tasks are no longer open there, or the dispatcher was told it sat (stalled).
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
// there, another conversation, the role down or going down.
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

	sess := s.session(name)
	if sess == nil {
		return ""
	}

	s.State.Role(name).GoOnDue = &GoOnDue{Since: since, Session: sess.SessionID, Why: why}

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
// error is a transcript that could not be read: nothing is decided.
func (s *Shift) goOnVoid(name string, d *GoOnDue) ([]string, string, error) {
	rs := s.State.Role(name)

	sess := s.session(name)

	switch {
	case !rs.Downing.IsZero() || !rs.Releasing.IsZero():
		return nil, "the role is going down", nil
	case sess == nil:
		return nil, "the role is down", nil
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

	ids := openIDs(s.heldTasks(name))
	if len(ids) == 0 {
		return nil, "no open task", nil
	}

	return ids, "", nil
}

// isGoOnLine reports whether a line is the go-on line (goOnLine).
func isGoOnLine(line string) bool { return strings.HasPrefix(line, goOnOpening) }

// pruneGoOn retires a go-on line that no longer holds where it waits, in the queue or on the failed list, at every delivery
// pass and beat (pruneTaskInbox): the line is bound to its conversation and to the tasks it names (GoOn), and one that
// would tell a role to go on with a task it no longer holds open, or in another conversation, is dropped with its card. When
// only some of its tasks are still open the queued line is written anew for those. A go-on line zmina no longer tracks is
// dropped too: nothing says what it is for.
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
// for the tasks of it still open; "" when it no longer holds and the tracking is dropped), and why it changed.
func (s *Shift) goOnHolds(name string) (old, line, why string) {
	rs := s.State.Role(name)

	g := rs.GoOn
	if g == nil {
		return "", "", "zmina tracks none"
	}

	old = goOnLine(g.Why, g.Tasks)

	sess := s.session(name)

	switch {
	case !rs.Downing.IsZero() || !rs.Releasing.IsZero():
		why = "the role is going down"
	case sess == nil:
		why = "the role is down"
	case sess.SessionID != g.Session:
		why = "another conversation"
	}

	if why != "" {
		rs.GoOn = nil

		return "", "", why
	}

	var open []string

	for _, id := range openIDs(s.heldTasks(name)) {
		if slices.Contains(g.Tasks, id) {
			open = append(open, id)
		}
	}

	if len(open) == 0 {
		rs.GoOn = nil

		return "", "", "its tasks are no longer open there"
	}

	if len(open) == len(g.Tasks) {
		return old, old, ""
	}

	g.Tasks = open

	return old, goOnLine(g.Why, open), "some of its tasks are no longer open there"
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
// on, or it is no longer the case, and nothing is said. A role of a held plan waits: its lines do. It returns the note.
func (s *Shift) stalled(name string, now time.Time) string {
	rs := s.State.Role(name)

	g := rs.GoOn
	if g == nil {
		return ""
	}

	sess := s.session(name)
	if sess == nil || sess.SessionID != g.Session || !rs.Downing.IsZero() || !rs.Releasing.IsZero() {
		rs.GoOn = nil

		return ""
	}

	var open []string

	for _, id := range openIDs(s.heldTasks(name)) {
		if slices.Contains(g.Tasks, id) {
			open = append(open, id)
		}
	}

	if len(open) == 0 {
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
