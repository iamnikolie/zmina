package cmd

import (
	"fmt"

	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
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
