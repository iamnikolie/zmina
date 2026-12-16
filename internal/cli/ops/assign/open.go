package assign

import (
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// OpenTask records a task for the role picked, as task new does: the role must exist and tmux must answer about it, the
// task is made and, when the crew has routes, the route event is logged. n names the rest of the task; its role, asked
// text, author and route are the pick's. The task exists on the ledger even when the error says something went wrong after
// it was made (a worktree that could not be made: its id is in the error and the task, dropped, is on the ledger).
func OpenTask(a *cli.App, s *shift.Shift, pick RolePick, n ledger.NewTask) (task.Task, tmux.Pane, error) {
	if _, err := s.Role(pick.Role); err != nil {
		return task.Task{}, tmux.Pane{}, err
	}

	// A task for a role the crew file places on another node is that node's ledger's: asked of it there (taskAcross), never here.
	if line := s.PlacedAway(pick.Role); line != "" {
		return task.Task{}, tmux.Pane{}, errors.New(line)
	}

	// Nor to one that is being moved: what is given to a role that is going down would be left behind.
	if line := s.MovingLine(pick.Role); line != "" {
		return task.Task{}, tmux.Pane{}, errors.New(line)
	}

	pane, err := s.Tmux.Probe(pick.Role)
	if err != nil {
		return task.Task{}, pane, err
	}

	n.Role, n.Asked, n.By, n.Route = pick.Role, pick.Asked, s.By, pick.Record()

	t, err := a.Ledger(s).New(n)
	if t.ID != "" {
		pick.Log(s, t)
		TellFull(a.Err, s, pick, t)
	}

	return t, pane, err
}

// TellFull tells the dispatcher that a task for a role with instances: queues at its least loaded instance because every
// one of them is busy; the dispatcher that made the task reads it in the command's answer.
func TellFull(errw io.Writer, s *shift.Shift, pick RolePick, t task.Task) {
	// A worker's task is filed by its lead or the owner, who read it in the command's answer.
	if !pick.Full || s.By == s.Crew.Dispatcher || s.Crew.LeadOf(t.Role) != "" {
		return
	}

	text := fmt.Sprintf("%s queues at %s: every instance of %s is busy (instances: %s)", t.ID, t.Role, route.Base(t.Role), instancesOf(s, t.Role))
	if _, err := s.Note("zmina", text, false); err != nil {
		fmt.Fprintln(errw, "zmina: warning:", err)
	}
}

// instancesOf is the instances: key of a seat's role, as a word.
func instancesOf(s *shift.Shift, name string) string {
	if r, err := s.Role(name); err == nil {
		return strconv.Itoa(r.Instances)
	}

	return "?"
}
