package tasking

import (
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// closedCost prints a closed task's cost line, nothing when no turn is found for it.
func (a *area) closedCost(t task.Task) {
	_ = a.ReadState(func(s *shift.Shift) error {
		if line := budget.TaskCost(a.CrewKey(), t, s); !strings.HasSuffix(line, budget.NoTurns) {
			fmt.Fprintln(a.Out, line)
		}

		return nil
	})
}

// loopWaits reports whether loop work of a class (background unless --class says otherwise) for a role waits now, and why in words:
// its plan is spent ahead of the weekly pace (zmina task new --loop).
func (a *area) loopWaits(s *shift.Shift, role string, class task.Class) (string, bool) {
	p, waits := budget.ClassWaits(a.Err, s, role, class)
	if !waits {
		return "", false
	}

	return fmt.Sprintf("loop work for %s waits while %s (zmina limits)", role, p), true
}

// pacedLine is what task show says of a task that waits for its plan's pace: `since 2030-01-08 14:02: background work waits while …`.
func pacedLine(t task.Task, loc *time.Location) string {
	if !t.WaitsForPace() {
		return ""
	}

	return "since " + t.Paced.Since.In(loc).Format("2006-01-02 15:04") + ": " + t.Paced.Why
}

// classLine is a task's class as task show says it: `urgent`, `background (its default)`; empty for a task that is normal by
// default, which says nothing.
func classLine(t task.Task) string {
	switch {
	case t.Class != "" && t.Class == t.ClassOf():
		return string(t.Class)
	case t.ClassOf() != task.Normal:
		return string(t.ClassOf()) + " (its default)"
	}

	return ""
}
