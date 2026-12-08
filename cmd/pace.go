package cmd

import (
	"fmt"

	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// loopWaits reports whether loop work for a role waits now, and why in words: its plan is spent ahead of the weekly pace (zmina task new
// --loop). A role the crew does not know is left to the command that makes the task, which says so.
func (a *app) loopWaits(s *shift.Shift, role string) (string, bool) {
	r, err := s.Role(role)
	if err != nil {
		return "", false
	}

	rep, err := limits.Collect(s.Crew.Layout().Limits(), s.Crew.CodexHomes(), s.Crew.LimitsPolicy(), s.Now())
	if err != nil {
		fmt.Fprintln(a.err, "zmina: warning:", err)
	}

	p, waits := shift.LoopWaits(r, &rep)
	if !waits {
		return "", false
	}

	return fmt.Sprintf("loop work for %s waits while %s (zmina limits)", role, p), true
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
