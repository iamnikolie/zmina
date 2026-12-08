package cmd

import (
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// loopWaits reports whether loop work of a class (background unless --class says otherwise) for a role waits now, and why in words:
// its plan is spent ahead of the weekly pace (zmina task new --loop).
func (a *app) loopWaits(s *shift.Shift, role string, class task.Class) (string, bool) {
	p, waits := a.classWaits(s, role, class)
	if !waits {
		return "", false
	}

	return fmt.Sprintf("loop work for %s waits while %s (zmina limits)", role, p), true
}

// classWaits reports whether work of a class for a role waits now for its plan's pace (shift.ClassWaits), with the pace it read. A
// role the crew does not know is left to the command that makes the task, which says so.
func (a *app) classWaits(s *shift.Shift, role string, class task.Class) (limits.Pace, bool) {
	r, err := s.Role(role)
	if err != nil {
		return limits.Pace{}, false
	}

	rep, err := limits.Collect(s.Crew.Layout().Limits(), s.Crew.CodexHomes(), s.Crew.LimitsPolicy(), s.Now())
	if err != nil {
		fmt.Fprintln(a.err, "zmina: warning:", err)
	}

	return shift.ClassWaits(r, &rep, class)
}

// pacedFor is the wait a task of a class for a role is made with while its class waits for the plan's pace (ledger.NewTask.Paced);
// nil when it goes now.
func (a *app) pacedFor(s *shift.Shift, role string, class task.Class) *task.Paced {
	p, waits := a.classWaits(s, role, class)
	if !waits {
		return nil
	}

	return &task.Paced{Since: s.Now(), Why: fmt.Sprintf("%s work waits while %s", class, p)}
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
