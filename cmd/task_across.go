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

	"github.com/iamnikolie/zmina/internal/cli"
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

// taskAcrossFlags are the flags a task for a role on another node carries; any other is set on that node, where the task is made.
var taskAcrossFlags = []string{"title", "project", "repo", "worktree", "criteria", "note", "wait"}

// routePickFlags are the flags task new --route reads to pick the seat; a review's own (--of, --branch, --rereview) are not among
// them: a review is filed on the node that holds what it reviews.
var routePickFlags = []string{"route", "kind", "after"}

// taskAcross checks and queues a task for role's copy on node ("" for the node the crew file places it on, another
// one), from the calling role: the flags it may carry, its repo named as the crew there names it, then the record and the
// envelope. nil, nil when the task is not one that crosses (acrossOf): the caller refuses it as before. away is the line
// that refuses it here (PlacedAway's, or AwayCopy's for role@node).
func (a *app) taskAcross(s *shift.Shift, cmd *cobra.Command, role, node, asked, away string, n ledger.NewTask) (*cli.AcrossLine, error) {
	x, err := a.AcrossOf(s, role, node, "a task for it")

	// The owner's hand, or a role not placed here: the way it had, its dispatcher there, is said with why this one is not.
	if fr, rerr := s.Role(s.By); err != nil && (rerr != nil || !s.Crew.PlacedHere(fr)) {
		return nil, fmt.Errorf("%s; a task for it from here goes from a role of this crew placed here, as itself ($ZMINA_ROLE), "+
			"and %q is none", away, s.By)
	}

	if x == nil || err != nil {
		return nil, err
	}

	var others []string

	// With --route the routes picked the seat: the flags they read are spent on the pick, and carry nothing there.
	routed, _ := cmd.Flags().GetBool("route")

	// The command's own flags set on its line; the root's (--crew) say where it runs, not what the task is.
	cmd.LocalFlags().VisitAll(func(f *pflag.Flag) {
		if routed && slices.Contains(routePickFlags, f.Name) {
			return
		}

		if f.Changed && !slices.Contains(taskAcrossFlags, f.Name) {
			others = append(others, "--"+f.Name)
		}
	})

	if len(others) > 0 {
		return nil, fmt.Errorf("%s is placed on %s: a task for it carries only --%s; drop %s here, or set them where the task is "+
			"made, on %s (zmina task new %s … %s, run there)", role, x.Node, strings.Join(taskAcrossFlags, ", --"),
			strings.Join(others, ", "), x.Node, role, strings.Join(others, " "))
	}

	// --wait: the closure's outcome carries the answer, which this node's command is holding for.
	wait, _ := cmd.Flags().GetDuration("wait")

	p := mesh.TaskRequest{Asked: asked, Title: n.Title, Project: n.Project, Repo: n.Repo, Worktree: n.Worktree, Note: n.Note, Wait: wait > 0}
	if err := checkTaskRequest(&p, n.Criteria); err != nil {
		return nil, fmt.Errorf("%s is placed on %s: %w", role, x.Node, err)
	}

	head := asked
	if p.Title != "" {
		head = p.Title
	}

	line, err := a.QueueAcross(s, x, role, mesh.KindTaskRequest, p, head, "")
	if err != nil {
		return nil, err
	}

	s.Log(x.From, "task-across", "", fmt.Sprintf("%s for %s on %s: %s", line.Rec.RequestID, role, x.Node, line.Rec.Head))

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
		return cli.Refusedf("a task from crew %s to crew %s: a role asks only a role of its own crew", from.Crew, key)
	}

	c, err := cli.LocalCrew(key)
	if err != nil {
		return cli.Refusedf("no crew %s here", key)
	}

	var p mesh.TaskRequest
	if err := json.Unmarshal(b.Payload, &p); err != nil {
		return cli.Refusedf("task-request payload: %v", err)
	}

	if err := checkTaskRequest(&p, slices.Clone(p.Criteria)); err != nil {
		return cli.Refusedf("task request: %v", err)
	}

	return a.ForCrew(c.Path).WithState(func(s *shift.Shift) error {
		if why := crewLineRefusal(s, from, b, "a task"); why != "" {
			return cli.Refusedf("%s", why)
		}

		// Its move is open: it stays with its writer and comes once the move ended, to the node that holds it then.
		if line := s.MovingLine(b.ToRole); line != "" {
			return fmt.Errorf("%s; it waits on %s until the move ends", line, from.Node)
		}

		r, fresh, err := remoteRequests(s.Crew).Enqueue(remotereq.Request{ID: b.RequestID, Envelope: id,
			From: task.RemoteFrom{Node: from.Node, Crew: from.Crew, Role: b.FromRole}, To: b.ToRole, Payload: b.Payload}, s.Now().UTC())

		switch {
		case errors.Is(err, remotereq.ErrConflict):
			return cli.Refusedf("%v", err)
		case err != nil:
			return err
		}

		if fresh {
			s.Log(b.ToRole, "task-across-in", "", fmt.Sprintf("%s from %s@%s: %s", r.ID, b.FromRole, from.Node, cli.TellHead(p.Asked)))
		}

		return nil
	})
}

// taskRequestBeat is the ticker's part of the task requests from other nodes: each one not answered yet is taken up where it
// is, each task they made that its role was never handed is handed when the role is up, what became of those tasks goes back to
// the role that asked (task_outcome.go), and the answered ones past remotereq.Keep go, but for one whose task is still active
// or has an outcome still to go back.
func (a *app) taskRequestBeat(now time.Time) {
	c, err := crew.Load(a.CrewPath())
	if err != nil || !c.Spread() {
		return
	}

	store := remoteRequests(c)

	records, unreadable, err := store.Scan()
	if err != nil {
		a.PrintTick([]string{"task requests: " + err.Error()})

		return
	}

	for name, why := range unreadable {
		a.PrintTick([]string{"task request " + name + " does not read, left as it is: " + why})
	}

	var pending []remotereq.Record

	for _, r := range records {
		if !r.Final() {
			pending = append(pending, r)
		}
	}

	if len(pending) > 0 || len(unhanded(c, records, savedHandOut(c))) > 0 || outcomesDue(c, records) {
		var lines []string

		// What one request could not do is said after, never returned: the state the others changed is saved.
		if err := a.WithState(func(s *shift.Shift) error {
			var err error
			if lines, err = a.takeUpRequests(s, store, pending); err != nil {
				lines = append(lines, "task requests: "+err.Error())
			}

			if records, _, err = store.Scan(); err != nil {
				lines = append(lines, "task requests: "+err.Error())

				return nil
			}

			lines = append(lines, a.handRequests(s, unhanded(s.Crew, records, s.HandedOut))...)
			lines = append(lines, a.reportOutcomes(s, store)...)

			return nil
		}); err != nil {
			lines = append(lines, "task requests: "+err.Error())
		}

		a.PrintTick(lines)
	}

	if _, err := store.Prune(now, heldRequest(c)); err != nil {
		a.PrintTick([]string{"task requests: " + err.Error()})
	}
}

// takeUpRequests takes each request up where its record is, under the state lock. A request that cannot go on now (its role
// is mid-move, a step failed) is left for the next beat, and what failed is a line of its own: one request's failure leaves
// what was done for the others to be saved. Only a node that does not open is an error, before anything is done.
func (a *app) takeUpRequests(s *shift.Shift, store *remotereq.Store, pending []remotereq.Record) ([]string, error) {
	if len(pending) == 0 {
		return nil, nil
	}

	me, err := cli.OpenNode()
	if err != nil {
		return nil, err
	}

	var lines []string

	by := s.By
	defer func() { s.By = by }()

	for _, r := range pending {
		// Whatever is done for it is done as the role that asked, there: never as the owner's hand, the ticker or the dispatcher.
		s.By = r.From.Role + "@" + r.From.Node

		if err := a.takeUpRequest(s, store, me, r); err != nil && !errors.Is(err, remotereq.ErrStale) {
			lines = append(lines, fmt.Sprintf("task request %s from %s: %v", r.ID, r.From.String(), err))
		}
	}

	return lines, nil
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
			// Reserved after a beat cut short may have its task written already: that one is resumed, whatever the crew file or
			// the repository say now. Only a task that is not there goes through the rules, and may be refused.
			made, resume, rerr := reservedTask(s, r)
			if rerr != nil {
				return rerr
			}

			if resume {
				if r, made, err = store.Make(r, cli.TaskStore(s.Crew), made, now); err == nil {
					s.Log(made.Role, "task", made.ID, fmt.Sprintf("new, asked by %s@%s (%s): %s", r.From.Role, r.From.Node, r.ID, made.Asked))
				}

				break
			}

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

			if r, t, err = store.Make(r, cli.TaskStore(s.Crew), t, now); err == nil {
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

			// Answered says the receipt is queued; the task is handed to its role after, by handRequests, from the ledger.
			if r, err = store.Advance(r, remotereq.Answered, now); err == nil {
				s.Log(r.To, "task-across-created", r.Task, fmt.Sprintf("%s from %s@%s", r.ID, r.From.Role, r.From.Node))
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

	// A worker's work is filed by its lead, here or on another node of the crew.
	if err := a.Ledger(s).RefuseFiler(r.To, by); err != nil {
		return task.Task{}, err.Error()
	}

	t := task.Task{Role: r.To, Asked: p.Asked, Title: p.Title, Project: p.Project, Note: p.Note, By: by, Criteria: p.Criteria}

	if len(t.Criteria) > 0 {
		t.CriteriaBy = by
	}

	if p.Repo == "" {
		return t, ""
	}

	l := a.Ledger(s)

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

	if _, err := a.Ledger(s).AddWorktree(t); err != nil {
		if again, gerr := s.Tasks.Get(r.Task); gerr == nil && again.State == task.Dropped {
			return nil
		}

		return err
	}

	return nil
}

// reservedTask is the task a Reserved record's id holds when it is the request's own (a beat cut short after the task was
// written): ok is false when there is none, or the id holds another task; a task file that does not read is an error, and the
// request waits.
func reservedTask(s *shift.Shift, r remotereq.Record) (t task.Task, ok bool, err error) {
	if r.Step != remotereq.Reserved || r.Task == "" {
		return t, false, nil
	}

	t, err = cli.TaskStore(s.Crew).Get(r.Task)

	switch {
	case errors.Is(err, task.ErrNotFound):
		return t, false, nil
	case err != nil:
		return t, false, fmt.Errorf("its reserved task %s does not read: %w", r.Task, err)
	}

	ref := r.Ref()

	return t, t.RemoteRequest != nil && t.RemoteRequest.ID == ref.ID && t.RemoteRequest.From == ref.From, nil
}

// unhanded are the tasks made for answered requests that were never handed to their role and are still active: the beat hands
// each when its role is up. A delivery alone is no hand-out: it is written before its line is queued, and one that nothing
// shows reached the role (handed, shift.HandedOut) is handed again. A request answered with created is past remotereq.Keep
// before its record goes.
func unhanded(c *crew.Crew, records []remotereq.Record, handed func(task.Task) bool) []task.Task {
	var out []task.Task

	for _, r := range records {
		if r.Step != remotereq.Answered || r.Task == "" || r.Reason != "" {
			continue
		}

		t, err := cli.TaskStore(c).Get(r.Task)
		if err != nil || !t.State.Active() || t.RemoteRequest == nil || t.RemoteRequest.ID != r.ID ||
			t.RemoteRequest.From != r.From || handed(t) {
			continue
		}

		out = append(out, t)
	}

	return out
}

// savedHandOut is shift.HandedOut on the state and cards as they were last saved, for the look the beat takes before the lock:
// a state that does not read shows nothing handed, and the look under the lock decides.
func savedHandOut(c *crew.Crew) func(task.Task) bool {
	st, err := shift.Read(c.StateDir())
	if err != nil {
		st = nil
	}

	return func(t task.Task) bool {
		if t.Delivery == nil {
			return false
		}

		return shift.HandedOut(st, shift.ReadCards(c.Layout(), t.Delivery.Role), t.Delivery)
	}
}

// handRequests hands each task a request made, never handed yet, to its role when that is up, as task new does; a role that is
// down is not started for it (a peer's request starts no seat): the next beat that finds it up hands it. A role with instances
// that holds another task or session gets it as such a role does (reconcile: assign, unstarted), not from here.
func (a *app) handRequests(s *shift.Shift, tasks []task.Task) []string {
	var lines []string

	for _, t := range tasks {
		// Read again under the state lock: a hand-out since the scan (task handoff, zmina up) is not made twice, and one that
		// waits in the queue, is on its way or was taken is not made again (HandTask queues no second line either).
		t, err := s.Tasks.Get(t.ID)
		if err != nil || s.HandedOut(t) || !t.State.Active() || a.instanceBusy(s, t) {
			continue
		}

		if pane, err := s.Tmux.Probe(t.Role); err != nil || pane.State != tmux.Up {
			continue
		}

		if _, err := a.HandOut(s, t); err != nil {
			lines = append(lines, "task request: "+err.Error())
		}
	}

	return lines
}

// instanceBusy reports whether t's role has instances and one holds another active task or session: queuesBehind would keep
// t back, and say so each beat.
func (a *app) instanceBusy(s *shift.Shift, t task.Task) bool {
	r, err := s.Role(t.Role)
	if err != nil || r.Instances == 0 {
		return false
	}

	if s.Spent()[t.Role] != "" {
		return true
	}

	for _, o := range s.Tasks.Active() {
		if o.Role == t.Role && o.ID != t.ID {
			return true
		}
	}

	return false
}
