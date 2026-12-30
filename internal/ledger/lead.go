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

// ErrNotFiler is a worker's task closed, done or dropped, by someone other than whoever filed it or the owner (refuseClose).
var ErrNotFiler = errors.New("not who filed it")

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
// hand, his cockpit: ui, or a source, which orders as he does): the dispatcher, the routes, a parked item taken up and any other role go through the lead. An ordinary role's
// tasks are filed as before.
func (l *Ledger) RefuseFiler(role, by string) error {
	lead := l.lead(role)
	if lead == "" || by == Hand || by == "ui" || strings.HasPrefix(by, sourceBy) || ByLead(by, lead) {
		return nil
	}

	return fmt.Errorf("%s works under %s, and %s is %w: only %s (or the owner) files its tasks: zmina send %s \"<the work>\"", baseOf(role),
		lead, by, ErrNotLead, lead, lead)
}

// mayClose reports whether by may close task t of a worker (a role with a lead) as done or dropped: whoever filed it (its By,
// compared whole, so another copy of the lead or the lead on another node did not file it), the owner (his hand, his cockpit:
// ui), zmina's own machinery, and, for work the owner filed or a task that does not say who filed it, the worker's lead. The
// worker itself never does (refuseClose says so first).
func (l *Ledger) mayClose(t task.Task, by string) bool {
	lead := l.lead(t.Role)

	switch {
	case lead == "", by == "", by == Hand, by == "ui", by == "zmina":
		return true
	case baseOf(by) == baseOf(t.Role):
		return false
	case strings.HasPrefix(by, sourceBy):
		return by == t.By // it called its own item off
	case filerCloses(t.By):
		return by == t.By
	}

	return ByLead(by, lead)
}

// filerCloses reports whether whoever filed a worker's task under by is the one who closes it: a role does; the owner leaves it to
// the lead, and so does a source, which is a plugin and closes nothing.
func filerCloses(by string) bool {
	return by != "" && by != Hand && by != "ui" && !strings.HasPrefix(by, sourceBy)
}

// closerOf is who closes worker task t, as a refusal names it: its filer, else its lead.
func (l *Ledger) closerOf(t task.Task) string {
	if filerCloses(t.By) {
		return t.By
	}

	return l.lead(t.Role)
}

// refuseClose refuses closing a worker's task as done or dropped by anyone but whoever filed the work, or the owner
// (mayClose): the worker saves its result (zmina task result), and the filer, its lead, accepts it (task done) or sends it
// back (task set open --note). The dispatcher, another role and another copy of the lead are refused as well.
func (l *Ledger) refuseClose(t task.Task, c Change) error {
	if (c.State != task.Done && c.State != task.Dropped) || l.mayClose(t, c.By) {
		return nil
	}

	lead, closer, base := l.lead(t.Role), l.closerOf(t), baseOf(t.Role)
	if baseOf(c.By) == base {
		return fmt.Errorf("%s is %s's to close (%s works under %s): save your result, zmina task result %s --file <file>; %s "+
			"accepts it with task done or sends it back", t.ID, closer, base, lead, t.ID, closer)
	}

	return fmt.Errorf("%s is %s's to close (%s works under %s), and %s is %w: only %s or the owner closes it: zmina send %s "+
		"\"<what you want of %s>\"", t.ID, closer, base, lead, c.By, ErrNotFiler, closer, closer, t.ID)
}
