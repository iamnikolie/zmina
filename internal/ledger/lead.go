package ledger

import (
	"errors"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/task"
)

// ErrNotLead is work for a worker role (one with a lead:) filed or closed by someone other than its lead: the lead files a
// worker's tasks and closes them, the owner's hand may too.
var ErrNotLead = errors.New("not its lead")

// lead is the lead the role works under, empty for an ordinary role and for a ledger that is told of no leads.
func (l *Ledger) lead(role string) string {
	if l.Lead == nil {
		return ""
	}

	return l.Lead(role)
}

// baseOf is the role a copy is of: dev for dev#2, the name itself for a role.
func baseOf(name string) string {
	base, _, _ := strings.Cut(name, "#")

	return base
}

// ByLead reports whether by acts as lead: the lead itself, a copy of it (lead#2), or the lead on another node of the crew
// (lead@node, as a task asked over the mesh records who asked).
func ByLead(by, lead string) bool {
	who, _, _ := strings.Cut(by, "@")

	return lead != "" && baseOf(who) == lead
}

// RefuseFiler refuses by filing a task for role when role works under a lead and by is neither that lead nor the owner (his
// hand, or his cockpit: ui): the dispatcher, the routes, a parked item taken up and any other role go through the lead. An ordinary role's
// tasks are filed as before.
func (l *Ledger) RefuseFiler(role, by string) error {
	lead := l.lead(role)
	if lead == "" || by == Hand || by == "ui" || ByLead(by, lead) {
		return nil
	}

	return fmt.Errorf("%s works under %s, and %s is %w: only %s (or the owner) files its tasks: zmina send %s \"<the work>\"", baseOf(role),
		lead, by, ErrNotLead, lead, lead)
}

// refuseWorkerClose refuses a worker closing its own task as done or dropped: whoever filed the work closes it. The worker
// saves its result (zmina task result), and its lead accepts it (task done) or sends it back (task set open --note).
func (l *Ledger) refuseWorkerClose(t task.Task, c Change) error {
	lead := l.lead(t.Role)
	if lead == "" || c.By == "" || c.By == Hand || (c.State != task.Done && c.State != task.Dropped) {
		return nil
	}

	base := baseOf(t.Role)
	if baseOf(c.By) != base {
		return nil
	}

	return fmt.Errorf("%s is %s's to close (%s works under it): save your result, zmina task result %s --file <file>; %s "+
		"accepts it with task done or sends it back", t.ID, lead, base, t.ID, lead)
}
