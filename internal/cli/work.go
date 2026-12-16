package cli

import (
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/execution"
	"github.com/iamnikolie/zmina/internal/mesh"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
)

// WorkBook is the crew's works with its tasks, ready to say what each work is.
func (a *App) WorkBook(s *shift.Shift) (*work.Book, error) {
	works, problems, err := WorkStore(s.Crew).Scan()
	if err != nil {
		return nil, err
	}

	for _, p := range problems {
		fmt.Fprintln(a.Err, "zmina: warning:", p)
	}

	tasks, taskProblems, err := TaskStore(s.Crew).Scan()
	if err != nil {
		return nil, err
	}

	b := workops.Book(s.Crew, NodeHere(), a.CrewKey(), works, tasks)
	b.Incomplete = b.Incomplete || len(problems) > 0 || len(taskProblems) > 0
	return b, nil
}

// TaskWorks is the works a new task is a step of: those given with --work (checked; - for none), else those of the task
// its filer holds, so a step a role files while it works on a work's step is a step of that work too. It says where
// they came from when they were taken from the filer's task.
func (a *App) TaskWorks(s *shift.Shift, given []string) ([]string, string, error) {
	if len(given) == 1 && given[0] == "-" {
		return nil, "", nil
	}

	node, key := NodeHere(), a.CrewKey()

	if len(given) > 0 {
		var out []string

		for _, g := range given {
			r, err := work.ParseRef(g)
			if err != nil {
				return nil, "", err
			}

			if r.Local(node, key) {
				w, err := WorkStore(s.Crew).Get(r.ID)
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

	for _, t := range TaskStore(s.Crew).Active() {
		if t.Role == s.By && len(t.Works) > 0 {
			held = append(held, t)
		}
	}

	if len(held) != 1 {
		return nil, "", nil
	}

	return append([]string(nil), held[0].Works...), held[0].ID, nil
}

// AskWork checks the work an ask is about (todo add --work), or takes it from the ask's task when that is a step of one work
// of this crew.
func (a *App) AskWork(s *shift.Shift, ask *asks.Ask) error {
	if ask.Work != "" {
		// A work of another crew is taken as written: this crew cannot look it up, and its write (work done <node>/<crew>/W-n
		// --yes) names it so.
		r, err := work.ParseRef(ask.Work)
		if err != nil {
			return err
		}

		if !r.Local(NodeHere(), a.CrewKey()) {
			ask.Work = r.String()

			return nil
		}

		w, err := WorkStore(s.Crew).Get(r.ID)
		if err != nil {
			return err
		}

		ask.Work = w.ID

		return nil
	}

	if ask.Task == "" {
		return nil
	}

	t, err := TaskStore(s.Crew).Get(ask.Task)
	if err != nil || len(t.Works) != 1 {
		return nil
	}

	if r, err := work.ParseRef(t.Works[0]); err == nil && r.Local(NodeHere(), a.CrewKey()) {
		ask.Work = r.ID
	}

	return nil
}

// LocalWorkAct is this node's side of the owner's write to a work of one of its crews from another node (work/act): done, drop
// or reopen, as the local verbs do, with who asked and from where kept in the work's closure and in its event. The mesh has checked
// that the owner signed the request for this node, that the node it names sent it, and its fields. Every check here comes before
// the one write, so a refusal leaves the crew as it was; the same verb on a work already in that state is a no-op, so a retry is safe.
func (a *App) LocalWorkAct(call mesh.WorkCall) (mesh.WorkActResult, error) {
	if err := mesh.CheckWorkCall(call); err != nil {
		return mesh.WorkActResult{}, err
	}

	path, keys := "", []string{}

	// By exact key among this node's own crews, as a push finds them: "" is no crew, and no name names the default by leaving it out.
	for _, c := range LocalCrews("") {
		keys = append(keys, c.Key)

		if c.Key == call.Crew {
			path = c.Path
		}
	}

	if path == "" {
		return mesh.WorkActResult{}, fmt.Errorf("no crew %q on this node (crews: %s)", call.Crew, strings.Join(keys, ", "))
	}

	c := a.Aimed(path)

	var res mesh.WorkActResult

	err := c.WithState(func(s *shift.Shift) error {
		s.By = "owner via " + call.From

		var err error

		res, err = workops.FarWorkAct(s, call)

		return err
	})

	return res, err
}

// Canonicalize an explicit name for this ledger to the same T-ID the
// existing local waiter and the cycle guard recognize. Leave people alone.
func (a *App) CoordWait(on string) string {
	here := a.CoordHere()
	ref, ok := coord.Ref(here, on)
	if ok && strings.HasPrefix(ref, here+"/") && task.ValidID(strings.TrimPrefix(ref, here+"/")) {
		return strings.TrimPrefix(ref, here+"/")
	}
	return on
}

func ExecInputs(s *shift.Shift) execution.Inputs {
	return execution.Inputs{Crew: s.Crew, Task: s.Tasks.Get}
}

// WorkLimitAsk puts a task's works before the owner when a limit stops it (kind: review, budget, outside): one decision for
// each of its works, about that work.
func (a *App) WorkLimitAsk(s *shift.Shift, t task.Task, kind, title, text string) {
	for _, ref := range t.Works {
		r, err := work.ParseRef(ref)
		if err != nil || !r.Local(NodeHere(), a.CrewKey()) {
			continue
		}

		w, err := WorkStore(s.Crew).Get(r.ID)
		if err != nil || !w.State.Open() {
			continue
		}

		workops.LimitAskFor(s, w, kind, title, text)
	}
}
