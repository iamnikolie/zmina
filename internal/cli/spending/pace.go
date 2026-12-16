package spending

import (
	"fmt"
	"slices"

	"github.com/iamnikolie/zmina/internal/cli/ops/assign"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// paceBeat is the ticker's step that lets paced tasks go: each task waiting on the pace whose class (task.PacedAs) goes again at its
// role's plan is opened and handed as task new hands one (a seat that is down is started on it only with reconcile: assign, else
// it holds the open task as any other), the most valuable class first, then the one waiting longest. The plans are read once a beat,
// and only when a task waits on the pace; a stopped shift lets none go.
func (a *area) paceBeat() {
	waiting := false

	if a.ReadState(func(s *shift.Shift) error {
		if s.Tasks == nil || !s.State.Stopped.IsZero() {
			return nil
		}

		waiting = slices.ContainsFunc(s.Tasks.Active(), task.Task.WaitsForPace)

		return nil
	}) != nil || !waiting {
		return
	}

	if err := a.WithState(a.unpace); err != nil {
		fmt.Fprintln(a.Err, "zmina: pace:", err)
	}
}

// unpace is paceBeat's work under the lock.
func (a *area) unpace(s *shift.Shift) error {
	if s.Tasks == nil || !s.State.Stopped.IsZero() {
		return nil
	}

	var paced []task.Task

	for _, t := range s.Tasks.Active() {
		if t.WaitsForPace() {
			paced = append(paced, t)
		}
	}

	if len(paced) == 0 {
		return nil
	}

	slices.SortFunc(paced, task.PacedOrder)

	rep, err := limits.Collect(s.Crew.Layout().Limits(), s.Crew.CodexHomes(), s.Crew.LimitsPolicy(), s.Now())
	if err != nil {
		fmt.Fprintln(a.Err, "zmina: warning:", err)
	}

	s.By = "ticker"

	for _, t := range paced {
		r, err := s.Role(t.Role)
		if err == nil {
			if _, waits := shift.ClassWaits(r, &rep, t.PacedAs()); waits {
				continue
			}
		}

		// A seat that is down and would be started on it, but may not be started now (its plan held, a restart too recent, broken, put
		// down by hand), keeps its tasks waiting on the pace: the next beat tries again, and no task is left open with no hand-out.
		if a.startBlocked(s, t.Role) {
			continue
		}

		// A task whose role is gone from the crew file goes too: it is open again, for the dispatcher to hand on as any other.
		if err := a.letGo(s, t); err != nil {
			fmt.Fprintln(a.Err, "zmina: pace:", t.ID+":", err)
		}
	}

	return nil
}

// startBlocked reports whether a role is a seat here that is down, would be started on a task given to it (reconcile: assign), and
// may not be started now (shift.StartBlock).
func (a *area) startBlocked(s *shift.Shift, role string) bool {
	pane, err := s.Tmux.Probe(role)
	if err != nil || pane.State == tmux.Up || !assign.AssignStart(s, role) {
		return false
	}

	return s.StartBlock(role, s.Now()) != ""
}

// letGo opens a paced task again and hands it to its role: a seat that is down is started on it with reconcile: assign (the tasks
// still waiting on the pace do not stand in the way: shift.StartOnTask), and the next one let go in the same beat is handed to it.
func (a *area) letGo(s *shift.Shift, t task.Task) error {
	why := t.Paced.Why

	// Opened, it keeps no wait for the pace (ledger.Set clears it).
	open, err := a.Ledger(s).Set(t.ID, ledger.Change{State: task.Open, By: "zmina"})
	if err != nil {
		return err
	}

	s.Log(open.Role, "task-unpaced", open.ID, "its "+string(t.PacedAs())+" work goes again (waited: "+why+")")

	// A role that is no seat here (gone from the file, placed away) is not handed it: the open task waits for the dispatcher.
	if pane, perr := s.Tmux.Probe(open.Role); perr == nil {
		if pane.State == tmux.Up {
			_, err = assign.HandOut(a.Err, s, open)

			return err
		}

		assign.AssignTo(a.Err, s, open, pane)
	}

	return nil
}
