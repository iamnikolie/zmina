package shift

import (
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/limits"
)

// LoopWaits reports whether a role's scheduled or loop work waits by the report: its plan is spent ahead of the weekly pace and the
// crew file paces it, and the role does not say pace: off. A nil report (the beat read none) keeps nothing back.
func LoopWaits(r *crew.Role, rep *limits.Report) (limits.Pace, bool) {
	if r == nil || rep == nil || r.Unpaced() {
		return limits.Pace{}, false
	}

	return rep.LoopWaits(PlanOf(r))
}
