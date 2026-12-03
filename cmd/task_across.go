package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/remotereq"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// Tasks for a role of the crew placed on another node. zmina task new to such a role, from a role placed here, writes a
// typed request (mesh.KindTaskRequest) with only the fields a task there takes, keeps its record next to the crew lines
// (crewlines/out, kind task) and queues it for that node; the command prints queued <request id> at once. The node that
// takes it checks it as a line is checked (same crew, the writer's node listed, the writing role placed there, the role it
// is for placed here) and only keeps it (internal/remotereq), under the mesh lock. Its ticker makes the task from the record
// after, one step at a time (reserved id, task, worktree, receipt), each step re-entrant after a crash, and sends back the
// task's id as a created receipt, or why it was refused as a rejected one. The request never acts as the owner's hand, the
// ticker or the dispatcher there: the task is by <role>@<node>, and a role that is down is not started for it.

// taskAcrossFlags are the flags a task for a role on another node carries; any other is that node's dispatcher's to set.
var taskAcrossFlags = []string{"title", "project", "repo", "worktree", "criteria", "note"}

// taskAcross checks and queues a task for role, which the crew file places on another node, from the calling role: the
// flags it may carry, its repo named as the crew there names it, then the record and the envelope. nil, nil when the task
// is not one that crosses (acrossOf): the caller refuses it as before. away is PlacedAway's line for role.
func (a *app) taskAcross(s *shift.Shift, cmd *cobra.Command, role, asked, away string, n ledger.NewTask) (*acrossLine, error) {
	x, err := a.acrossOf(s, role, "a task for it")

	// The owner's hand, or a role not placed here: the way it had, its dispatcher there, is said with why this one is not.
	if fr, rerr := s.Role(s.By); err != nil && (rerr != nil || !s.Crew.PlacedHere(fr)) {
		return nil, fmt.Errorf("%s; a task for it from here goes from a role of this crew placed here, as itself ($ZMINA_ROLE), "+
			"and %q is none", away, s.By)
	}

	if x == nil || err != nil {
		return nil, err
	}

	var others []string

	// The command's own flags set on its line; the root's (--crew) say where it runs, not what the task is.
	cmd.LocalFlags().VisitAll(func(f *pflag.Flag) {
		if f.Changed && !slices.Contains(taskAcrossFlags, f.Name) {
			others = append(others, "--"+f.Name)
		}
	})

	if len(others) > 0 {
		return nil, fmt.Errorf("%s is placed on %s: a task for it carries only --%s; for %s ask the dispatcher on %s",
			role, x.node, strings.Join(taskAcrossFlags, ", --"), strings.Join(others, ", "), x.node)
	}

	p := mesh.TaskRequest{Asked: asked, Title: n.Title, Project: n.Project, Repo: n.Repo, Worktree: n.Worktree, Note: n.Note}
	if err := checkTaskRequest(&p, n.Criteria); err != nil {
		return nil, fmt.Errorf("%s is placed on %s: %w", role, x.node, err)
	}

	head := asked
	if p.Title != "" {
		head = p.Title
	}

	line, err := a.queueAcross(s, x, role, mesh.KindTaskRequest, p, head, "")
	if err != nil {
		return nil, err
	}

	s.Log(x.from, "task-across", "", fmt.Sprintf("%s for %s on %s: %s", line.rec.RequestID, role, x.node, line.rec.Head))

	return line, nil
}

// checkTaskRequest checks a task request as both ends do: something asked, criteria that clean, a worktree only with a repo,
// and the repo named as the crew there names it, never a path. criteria are set on p cleaned.
func checkTaskRequest(p *mesh.TaskRequest, criteria []string) error {
	if strings.TrimSpace(p.Asked) == "" {
		return errors.New("nothing asked")
	}

	clean, err := task.CleanCriteria(criteria)
	if err != nil {
		return err
	}

	p.Criteria = clean

	if p.Worktree && p.Repo == "" {
		return errors.New("a worktree needs a repo")
	}

	if p.Repo != "" {
		return ledger.RepoName(p.Repo)
	}

	return nil
}

// remoteRequests is the crew's store of task requests from its roles on other nodes.
func remoteRequests(c *crew.Crew) *remotereq.Store {
	return &remotereq.Store{Dir: c.Layout().RemoteRequests()}
}

// takeTaskRequest checks a request for a task from a role on another node and keeps it, durably, for the ticker to make;
// nothing else is done for it here. A copy handed again finds its record and is taken as it is; the same id with another
// payload is refused.
func (a *app) takeTaskRequest(key string, from mesh.Address, id string, b mesh.CrewBody) error {
	if from.Crew != key {
		return refusedf("a task from crew %s to crew %s: a role asks only a role of its own crew", from.Crew, key)
	}

	c, err := localCrew(key)
	if err != nil {
		return refusedf("no crew %s here", key)
	}

	var p mesh.TaskRequest
	if err := json.Unmarshal(b.Payload, &p); err != nil {
		return refusedf("task-request payload: %v", err)
	}

	if err := checkTaskRequest(&p, slices.Clone(p.Criteria)); err != nil {
		return refusedf("task request: %v", err)
	}

	return a.forCrew(c.Path).withState(func(s *shift.Shift) error {
		if why := crewLineRefusal(s, from, b, "a task"); why != "" {
			return refusedf("%s", why)
		}

		// Its move is open: it stays with its writer and comes once the move ended, to the node that holds it then.
		if line := s.MovingLine(b.ToRole); line != "" {
			return fmt.Errorf("%s; it waits on %s until the move ends", line, from.Node)
		}

		r, fresh, err := remoteRequests(s.Crew).Enqueue(remotereq.Request{ID: b.RequestID, Envelope: id,
			From: task.RemoteFrom{Node: from.Node, Crew: from.Crew, Role: b.FromRole}, To: b.ToRole, Payload: b.Payload}, s.Now().UTC())

		switch {
		case errors.Is(err, remotereq.ErrConflict):
			return refusedf("%v", err)
		case err != nil:
			return err
		}

		if fresh {
			s.Log(b.ToRole, "task-across-in", "", fmt.Sprintf("%s from %s@%s: %s", r.ID, b.FromRole, from.Node, tellHead(p.Asked)))
		}

		return nil
	})
}

// taskRequestBeat is the ticker's part of the task requests from other nodes: each one not answered yet is taken up where it
// is, and the answered ones past remotereq.Keep go.
func (a *app) taskRequestBeat(now time.Time) {
	c, err := crew.Load(a.crewPath())
	if err != nil || !c.Spread() {
		return
	}

	store := remoteRequests(c)

	pending, unreadable, err := store.Pending()
	if err != nil {
		a.printTick([]string{"task requests: " + err.Error()})

		return
	}

	for name, why := range unreadable {
		a.printTick([]string{"task request " + name + " does not read, left as it is: " + why})
	}

	if len(pending) > 0 {
		if err := a.withState(func(s *shift.Shift) error { return a.takeUpRequests(s, store, pending) }); err != nil {
			a.printTick([]string{"task requests: " + err.Error()})
		}
	}

	if _, err := store.Prune(now); err != nil {
		a.printTick([]string{"task requests: " + err.Error()})
	}
}

// takeUpRequests takes each request up where its record is, under the state lock. A request that cannot go on now (its role
// is mid-move, a step failed) is left for the next beat.
func (a *app) takeUpRequests(s *shift.Shift, store *remotereq.Store, pending []remotereq.Record) error {
	var me *mesh.Node

	var errs []error

	by := s.By
	defer func() { s.By = by }()

	for _, r := range pending {
		if me == nil {
			var err error
			if me, err = openNode(); err != nil {
				return err
			}
		}

		// Whatever is done for it is done as the role that asked, there: never as the owner's hand, the ticker or the dispatcher.
		s.By = r.From.Role + "@" + r.From.Node

		if err := a.takeUpRequest(s, store, me, r); err != nil && !errors.Is(err, remotereq.ErrStale) {
			errs = append(errs, fmt.Errorf("%s from %s: %w", r.ID, r.From.String(), err))
		}
	}

	return errors.Join(errs...)
}

// takeUpRequest moves one request through its steps as far as it goes now: reserve and make the task, or reject it; its
// worktree; the receipt back; then the task is handed to its role when that is up. Each step is written to the record once
// done, so a beat cut short does the step again and not one done.
func (a *app) takeUpRequest(s *shift.Shift, store *remotereq.Store, me *mesh.Node, r remotereq.Record) error {
	now := s.Now().UTC()
	origin := mesh.Address{Node: r.From.Node, Crew: r.From.Crew}
	of := mesh.CrewBody{RequestID: r.ID, FromRole: r.From.Role, ToRole: r.To}

	var p mesh.TaskRequest
	if err := json.Unmarshal(r.Payload, &p); err != nil {
		return fmt.Errorf("payload: %w", err)
	}

	var err error

	for range len(remotereq.Steps) + 1 {
		switch r.Step {
		case remotereq.Received, remotereq.Reserved:
			why := crewLineRefusal(s, origin, of, "a task")

			// Mid-move: it waits here, and goes to the role where the move leaves it.
			if why == "" && s.MovingLine(r.To) != "" {
				return nil
			}

			var t task.Task
			if why == "" {
				t, why = a.requestedTask(s, r, p)
			}

			if why != "" {
				r, err = store.Reject(r, why, now)

				break
			}

			if r, t, err = store.Make(r, taskStore(s.Crew), t, now); err == nil {
				s.Log(t.Role, "task", t.ID, fmt.Sprintf("new, asked by %s@%s (%s): %s", r.From.Role, r.From.Node, r.ID, t.Asked))
			}
		case remotereq.Created:
			if err = a.requestedTree(s, r, p); err == nil {
				r, err = store.Advance(r, remotereq.Worktree, now)
			}
		case remotereq.Worktree:
			if r.Envelope != "" {
				if _, err = me.QueueReceipt(r.From.Crew, origin, &of, mesh.Receipt{Envelope: r.Envelope, Track: mesh.TrackOutcome,
					Stage: "created", At: now, TaskID: r.Task}, now); err != nil {
					return err
				}
			}

			if r, err = store.Advance(r, remotereq.Answered, now); err == nil {
				a.handRequested(s, r)
			}
		case remotereq.Rejected:
			if r.Envelope != "" {
				if _, err = me.QueueReceipt(r.From.Crew, origin, &of, mesh.Receipt{Envelope: r.Envelope, Track: mesh.TrackOutcome,
					Stage: "rejected", At: now, Reason: r.Reason}, now); err != nil {
					return err
				}
			}

			if r, err = store.Advance(r, remotereq.Answered, now); err == nil {
				s.Log(r.To, "task-across-refused", "", fmt.Sprintf("%s from %s@%s: %s", r.ID, r.From.Role, r.From.Node, r.Reason))
			}
		case remotereq.Answered:
			return nil
		}

		if err != nil {
			return err
		}
	}

	return nil
}

// requestedTask is the task a request asks for, as this node's ledger would record it, or why it is refused: its repo is one
// under this crew's dir, its worktree's base the repo's current branch.
func (a *app) requestedTask(s *shift.Shift, r remotereq.Record, p mesh.TaskRequest) (task.Task, string) {
	if err := checkTaskRequest(&p, slices.Clone(p.Criteria)); err != nil {
		return task.Task{}, "task request: " + err.Error()
	}

	by := r.From.Role + "@" + r.From.Node
	t := task.Task{Role: r.To, Asked: p.Asked, Title: p.Title, Project: p.Project, Note: p.Note, By: by, Criteria: p.Criteria}

	if len(t.Criteria) > 0 {
		t.CriteriaBy = by
	}

	if p.Repo == "" {
		return t, ""
	}

	l := a.ledger(s)

	repo, err := l.CrewRepo(p.Repo)
	if err != nil {
		return t, fmt.Sprintf("no repository %s of crew %s on %s: %v", p.Repo, r.From.Crew, s.Crew.Here, err)
	}

	t.Repo = repo

	if p.Worktree {
		if t.Base, err = l.Trees.ResolveBase(repo, ""); err != nil {
			return t, fmt.Sprintf("repository %s on %s: no base for a worktree: %v", p.Repo, s.Crew.Here, err)
		}
	}

	return t, ""
}

// requestedTree makes the worktree of a request's task when it asked for one. A worktree git cannot make leaves the task
// dropped with why (ledger.AddWorktree), and the request goes on: its task is made, and closed.
func (a *app) requestedTree(s *shift.Shift, r remotereq.Record, p mesh.TaskRequest) error {
	if !p.Worktree {
		return nil
	}

	t, err := s.Tasks.Get(r.Task)
	if err != nil {
		return err
	}

	if t.State == task.Dropped {
		return nil
	}

	if _, err := a.ledger(s).AddWorktree(t); err != nil {
		if again, gerr := s.Tasks.Get(r.Task); gerr == nil && again.State == task.Dropped {
			return nil
		}

		return err
	}

	return nil
}

// handRequested hands a request's task to its role when the role is up, as task new does; a role that is down is not
// started for it (a peer's request starts no seat): it finds the task when it comes up.
func (a *app) handRequested(s *shift.Shift, r remotereq.Record) {
	t, err := s.Tasks.Get(r.Task)
	if err != nil || !t.State.Active() {
		return
	}

	s.Log(t.Role, "task-across-created", t.ID, fmt.Sprintf("%s from %s@%s", r.ID, r.From.Role, r.From.Node))

	if pane, err := s.Tmux.Probe(t.Role); err == nil && pane.State == tmux.Up {
		if _, err := a.handOut(s, t); err != nil && s.Warn != nil {
			s.Warn(err)
		}
	}
}
