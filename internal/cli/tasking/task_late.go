package tasking

import (
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/delivery"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// closer is the caller of a change to state st: a close (done, dropped) ends the work, and is the close a worker's filer makes
// (ledger.Caller.Close).
func (a *area) closer(s *shift.Shift, handoff string, st task.State) *ledger.Caller {
	c := delivery.Caller(s, handoff, st == task.Done || st == task.Dropped)
	c.Close = c.Work

	return c
}

// closeWhat is the word a late close or change is told by.
func closeWhat(st task.State) string {
	switch st {
	case task.Done:
		return "done"
	case task.Dropped:
		return "drop"
	default:
		return "set"
	}
}

// printLate says the late reports of a task: the newest five, all with full.
func (a *area) printLate(t task.Task, full bool) {
	late := t.Late
	if !full && len(late) > 5 {
		late = late[len(late)-5:]
	}

	revs := false

	for _, l := range late {
		line := fmt.Sprintf("late: %s", l.What)
		if l.Revision != "" {
			revs = true
			line += " " + record.Short(nil, l.Revision)
		}

		line += fmt.Sprintf(" · %s · %s", cli.OneLine(l.By), l.At.Local().Format(time.DateTime))
		if l.Session != "" {
			line += " · session " + txt.Clip(cli.OneLine(l.Session), 12)
		}

		line += fmt.Sprintf(" · hand-out %d was current", l.Gen)

		switch {
		case l.Revision == "":
			line += " · refused"
		case l.Taken:
			line += " · the same was saved as the task's " + l.What + " since"
		case sameRevision(t, l):
			line += " · the same as the task's " + l.What
		default:
			line += " · kept, not the task's " + l.What
		}

		if l.Other {
			line += " · its role is not the task's"
		}

		fmt.Fprintln(a.Out, line)
	}

	if revs {
		fmt.Fprintf(a.Out, "late: read one with zmina task result|checkpoint %s --revision <revision>\n", t.ID)
	}
}

// sameRevision reports whether the late report kept the revision that is the task's own now.
func sameRevision(t task.Task, l task.Late) bool {
	ref := t.Result
	if l.What == "checkpoint" {
		ref = t.Checkpoint
	}

	return ref != nil && ref.Revision == l.Revision
}

// printClosedGen says the hand-out a closed task was closed under, and that no identity tied the closing to it (Unbound).
func (a *area) printClosedGen(t task.Task) {
	k := t.Closed
	if k == nil || k.Gen == 0 {
		return
	}

	line := fmt.Sprintf("closed: by %s under hand-out %d", cli.OneLine(k.By), k.Gen)
	if k.Unbound {
		line += " · unbound: the closing showed no session or packet to tie it to that hand-out"
	}

	fmt.Fprintln(a.Out, line)
}
