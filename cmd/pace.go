package cmd

import (
	"fmt"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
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

// paceBeat is the ticker's step that lets paced tasks go: each task waiting on the pace whose class (task.PacedAs) goes again at its
// role's plan is opened and handed as task new hands one (a seat that is down is started on it only with reconcile: assign, else
// it holds the open task as any other), the most valuable class first, then the one waiting longest. The plans are read once a beat,
// and only when a task waits on the pace; a stopped shift lets none go.
func (a *app) paceBeat() {
	waiting := false

	if a.readState(func(s *shift.Shift) error {
		if s.Tasks == nil || !s.State.Stopped.IsZero() {
			return nil
		}

		waiting = slices.ContainsFunc(s.Tasks.Active(), task.Task.WaitsForPace)

		return nil
	}) != nil || !waiting {
		return
	}

	if err := a.withState(a.unpace); err != nil {
		fmt.Fprintln(a.err, "zmina: pace:", err)
	}
}

// unpace is paceBeat's work under the lock.
func (a *app) unpace(s *shift.Shift) error {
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
		fmt.Fprintln(a.err, "zmina: warning:", err)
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
			fmt.Fprintln(a.err, "zmina: pace:", t.ID+":", err)
		}
	}

	return nil
}

// startBlocked reports whether a role is a seat here that is down, would be started on a task given to it (reconcile: assign), and
// may not be started now (shift.StartBlock).
func (a *app) startBlocked(s *shift.Shift, role string) bool {
	pane, err := s.Tmux.Probe(role)
	if err != nil || pane.State == tmux.Up || !assignStart(s, role) {
		return false
	}

	return s.StartBlock(role, s.Now()) != ""
}

// letGo opens a paced task again and hands it to its role: a seat that is down is started on it with reconcile: assign (the tasks
// still waiting on the pace do not stand in the way: shift.StartOnTask), and the next one let go in the same beat is handed to it.
func (a *app) letGo(s *shift.Shift, t task.Task) error {
	why := t.Paced.Why

	// Opened, it keeps no wait for the pace (ledger.Set clears it).
	open, err := a.ledger(s).Set(t.ID, ledger.Change{State: task.Open, By: "zmina"})
	if err != nil {
		return err
	}

	s.Log(open.Role, "task-unpaced", open.ID, "its "+string(t.PacedAs())+" work goes again (waited: "+why+")")

	// A role that is no seat here (gone from the file, placed away) is not handed it: the open task waits for the dispatcher.
	if pane, perr := s.Tmux.Probe(open.Role); perr == nil {
		if pane.State == tmux.Up {
			_, err = a.handOut(s, open)

			return err
		}

		a.assignTo(s, open, pane)
	}

	return nil
}
