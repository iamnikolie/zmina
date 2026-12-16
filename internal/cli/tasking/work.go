package tasking

import (
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/orgview"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
)

// taskWorks is the works a new task is a step of: those given with --work (checked; - for none), else those of the task
// its filer holds, so a step a role files while it works on a work's step is a step of that work too. It says where
// they came from when they were taken from the filer's task.
func (a *area) taskWorks(s *shift.Shift, given []string) ([]string, string, error) {
	if len(given) == 1 && given[0] == "-" {
		return nil, "", nil
	}

	node, key := localnode.NodeHere(), a.CrewKey()

	if len(given) > 0 {
		var out []string

		for _, g := range given {
			r, err := work.ParseRef(g)
			if err != nil {
				return nil, "", err
			}

			if r.Local(node, key) {
				w, err := worklist.WorkStore(s.Crew).Get(r.ID)
				if err != nil {
					return nil, "", err
				}

				if !w.State.Open() {
					return nil, "", fmt.Errorf("%s is %s: reopen it (zmina work reopen %s) before it takes a step", w.ID, w.State, w.ID)
				}

				g = r.ID
			}

			out = append(out, g)
		}

		return out, "", nil
	}

	if s.By == "" || s.By == crew.ByHand || s.By == s.Crew.Dispatcher {
		return nil, "", nil
	}

	var held []task.Task

	for _, t := range cli.TaskStore(s.Crew).Active() {
		if t.Role == s.By && len(t.Works) > 0 {
			held = append(held, t)
		}
	}

	if len(held) != 1 {
		return nil, "", nil
	}

	return append([]string(nil), held[0].Works...), held[0].ID, nil
}

// Canonicalize an explicit name for this ledger to the same T-ID the
// existing local waiter and the cycle guard recognize. Leave people alone.
func (a *area) coordWait(on string) string {
	here := orgview.CoordHere(a.CrewKey())
	ref, ok := coord.Ref(here, on)
	if ok && strings.HasPrefix(ref, here+"/") && task.ValidID(strings.TrimPrefix(ref, here+"/")) {
		return strings.TrimPrefix(ref, here+"/")
	}
	return on
}

// workLimitAsk puts a task's works before the owner when a limit stops it (kind: review, budget, outside): one decision for
// each of its works, about that work.
func (a *area) workLimitAsk(s *shift.Shift, t task.Task, kind, title, text string) {
	for _, ref := range t.Works {
		r, err := work.ParseRef(ref)
		if err != nil || !r.Local(localnode.NodeHere(), a.CrewKey()) {
			continue
		}

		w, err := worklist.WorkStore(s.Crew).Get(r.ID)
		if err != nil || !w.State.Open() {
			continue
		}

		workops.LimitAskFor(s, w, kind, title, text)
	}
}
