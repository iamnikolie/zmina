// Package assign selects a seat, opens the task and hands it to the selected role.
package assign

import (
	"fmt"
	"io"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
)

// QueuesBehind reports whether a task recorded for an instance of a role with instances: waits behind another: the instance
// holds another active task, or closed one and goes down. Its packet is then not handed (an instance takes one task to a
// session): the instance starts on it in a fresh session once it is down (reconcile: assign, else the dispatcher is told of it
// with the command that starts it). The line that says so goes to stderr.
func QueuesBehind(errw io.Writer, s *shift.Shift, t task.Task) bool {
	r, err := s.Role(t.Role)
	if err != nil || r.Instances == 0 || s.Tasks == nil {
		return false
	}

	behind := ""

	for _, o := range s.Tasks.Active() {
		if o.Role == t.Role && o.ID != t.ID {
			behind = o.ID

			break
		}
	}

	id := s.Spent()[t.Role]

	switch {
	case behind == "" && id == t.ID:
		// The instance runs another conversation, idle: the task waits for it to go down and resumes in a session of its own.
		text := fmt.Sprintf("%s waits at %s, idle in another conversation: %s goes down at its prompt and resumes %s in its own; "+
			"with reconcile: assign zmina starts it, else %s", t.ID, t.Role, t.Role, t.ID, UpTaskLine(s, t))
		fmt.Fprintln(errw, "zmina: "+text)

		if _, err := s.NoteOnce("instance-waits/"+t.ID+"/"+t.Updated.Format(time.RFC3339Nano), "zmina", text, false); err != nil {
			fmt.Fprintln(errw, "zmina: warning:", err)
		}

		return true
	case behind == "":
		behind = id
	}

	if behind == "" {
		return false
	}

	fmt.Fprintf(errw, "zmina: %s queues behind %s on %s: it is handed in a fresh session once %s is done and %s is down\n",
		t.ID, behind, t.Role, behind, t.Role)

	return true
}

// StartsSeats reports whether whoever runs this command may have a seat started by what it gives it: the owner's hand, the cockpit
// (ui), the ticker (the later sweep), and the dispatcher. A seat that starts others by giving them work would let one start another in
// a chain, so no other role does: what it gives a seat that is down waits, as with the key off.
func StartsSeats(s *shift.Shift) bool {
	switch by := s.By; by {
	case "hand", "ui", "ticker":
		return true
	default:
		return by != "" && by == s.Crew.Dispatcher
	}
}

// AssignStart reports whether a task given to a role that is down starts it: the crew file's reconcile: assign is on, whoever gives it
// may start a seat (startsSeats), and the role is not the dispatcher, which the ticker opens itself on its own resume policy (a fresh
// start for a task would lose it).
func AssignStart(s *shift.Shift, role string) bool {
	return s.Crew.Reconcile.Assign && role != s.Crew.Dispatcher && StartsSeats(s)
}

// AssignTo is what a task just recorded for a role does to a role that is down (pane): with reconcile: assign the role is started
// on it, handed as up --task does (shift.StartOnTask). It reports whether it was, and a reason: why not when it was refused, or why
// its packet was not handed when it was started but not handed; with the key off, or for a role that is up, it does nothing, as before.
func AssignTo(errw io.Writer, s *shift.Shift, t task.Task, pane tmux.Pane) (started bool, why string) {
	if pane.State == tmux.Up || !AssignStart(s, t.Role) {
		return false, ""
	}

	why, started = HandTo(errw, s, t, pane, true)

	switch {
	case started && why != "":
		s.Log(t.Role, "assign-started", t.ID, "up for the task it was given (reconcile: assign); its packet was not handed: "+why)
	case started:
		s.Log(t.Role, "assign-started", t.ID, "up for the task it was given (reconcile: assign)")
	case why != "":
		s.Log(t.Role, "assign-refused", t.ID, why)
	}

	return started, why
}

// Give gives a task zmina's own machinery just made (a scout's news, an item of a source) to its seat: handed at once when the seat
// is up; one that is down is started on it with reconcile: assign, else the task waits for it, as any task does.
func Give(errw io.Writer, s *shift.Shift, t task.Task, pane tmux.Pane) (task.Task, error) {
	if pane.State == tmux.Up {
		return HandOut(errw, s, t)
	}

	if started, _ := AssignTo(errw, s, t, pane); started {
		if again, err := s.Tasks.Get(t.ID); err == nil {
			t = again
		}
	}

	return t, nil
}

// HandOut gives a task recorded for a role that is up its handoff packet: the line is queued, and goes now when the role can
// take it, else with the beat. It returns the task as the hand-out left it.
func HandOut(errw io.Writer, s *shift.Shift, t task.Task) (task.Task, error) {
	if QueuesBehind(errw, s, t) {
		return t, nil
	}

	if _, err := s.HandTask(t.Role, t); err != nil {
		return t, fmt.Errorf("%s recorded, but handoff failed: %w", t.ID, err)
	}

	s.DeliverTo(t.Role)

	return s.Tasks.Get(t.ID)
}

// UpTaskLine is the command that starts a role on a task recorded for it: a copy (dev#2) is started as its role.
func UpTaskLine(s *shift.Shift, t task.Task) string {
	crewArg := "zmina --crew " + txt.QuoteArg(s.Crew.Path)

	if base, num, ok := shift.SplitInstance(t.Role); ok {
		return fmt.Sprintf("%s up %s --as %d --task %s", crewArg, txt.QuoteArg(base), num, t.ID)
	}

	return fmt.Sprintf("%s up %s --task %s", crewArg, txt.QuoteArg(t.Role), t.ID)
}

// HandTo gives task t to its role: the hand-out when the role is up, else, with start, the role is started on it (StartOnTask). It
// says why the role is not up on the task when it is not: a start that was refused or failed, or a hand-out that failed; started is
// true when it started the role. A role that was started and not handed its packet is started with a why, which is the hand-out's
// error: up, not "not started". Without start a role that is down is left down, with no reason and not started: the caller says how
// it is started.
func HandTo(errw io.Writer, s *shift.Shift, t task.Task, pane tmux.Pane, start bool) (why string, started bool) {
	if pane.State != tmux.Up {
		if !start {
			return "", false
		}

		started, why = s.StartOnTask(t)

		return why, started
	}

	if _, err := HandOut(errw, s, t); err != nil {
		return cli.RefusalReason(err), false
	}

	return "", false
}

// ThroughLead is the role zmina's own machinery (a failed check after merge, a scout's news) files work of role for, with what it
// asks: a worker (a role with lead:) takes work only through its lead, so the task is the lead's, told whose work it is and to
// hand it on; any other role, and asked, as they are.
func ThroughLead(s *shift.Shift, role, asked string) (string, string) {
	lead := s.Crew.LeadOf(role)
	if lead == "" {
		return role, asked
	}

	return lead, asked + "\n\n(This is work for " + route.Base(role) + ", which works under you: hand it on with zmina task new " +
		route.Base(role) + ", or do it yourself.)"
}
