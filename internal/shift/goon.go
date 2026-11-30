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

// goOn queues, once the ticker's act on a role's conversation is over (why: a restart called off, a compaction it typed),
// the line that tells it to go on with the open tasks it holds: the act left it on an empty prompt, and nothing else
// would start its next turn. Only to a seat that sits idle at its prompt, its input line empty, with nothing queued, posted
// or typed for it (a line that waits starts its turn anyway), and not while the owner talks with it (restartOwnerQuiet); never for a task
// that is waiting, nor to the dispatcher. The line is a queued line like any other: it goes when the role is idle. It
// returns a line for the log.
func (s *Shift) goOn(name, why string) string {
	rs := s.State.Role(name)
	if name == s.Crew.Dispatcher || !rs.Downing.IsZero() || !rs.Releasing.IsZero() {
		return ""
	}

	// A line its conversation showed (the note's request) is settled first, as a beat or a turn's end settles it.
	now := s.Now()
	s.followPosted(name, now)

	if len(rs.Inbox) > 0 || len(rs.Posted) > 0 || rs.Sent != nil || !s.ready(name, now) {
		return ""
	}

	sess := s.session(name)
	if sess == nil || now.Sub(s.OwnerLine(name)) < restartOwnerQuiet {
		return ""
	}

	if draft, _, ok, err := s.Tmux.Input(name); err != nil || !ok || draft != "" {
		return ""
	}

	ids := openIDs(s.heldTasks(name))
	if len(ids) == 0 {
		return ""
	}

	s.enqueue(name, goOnLine(why, ids), Facts{From: "zmina", Task: ids[0]})
	rs.GoOn = &GoOn{At: now, Session: sess.SessionID, Tasks: ids, Why: why}
	s.log(name, "go-on", strings.Join(ids, ","), why)

	return name + ": told to go on with " + strings.Join(ids, ", ") + " (" + why + ")"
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
