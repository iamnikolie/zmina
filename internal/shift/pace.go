package shift

import (
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/task"
)

// LoopWaits reports whether a role's scheduled or loop work waits by the report: it is background work (ClassWaits).
func LoopWaits(r *crew.Role, rep *limits.Report) (limits.Pace, bool) {
	return ClassWaits(r, rep, task.Background)
}

// ClassWaits reports whether work of a class for a role waits by the report: background work while its plan is spent ahead of the
// weekly pace, normal work while it is pace_normal points or more ahead, urgent work never; and nothing when the crew file does not
// pace the plan or the role says pace: off. A nil report (the beat read none) keeps nothing back.
func ClassWaits(r *crew.Role, rep *limits.Report, class task.Class) (limits.Pace, bool) {
	if r == nil || rep == nil || r.Unpaced() {
		return limits.Pace{}, false
	}

	p, w := rep.PaceWaits(PlanOf(r))

	switch class {
	case task.Urgent:
		return p, false
	case task.Background:
		return p, w.Background
	}

	return p, w.Normal
}
