package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todoanswer"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
)

// A lead and its worker on two nodes of one crew. The lead files the worker's task there as any task for a role on another
// node (task_across.go), and its result and closure come back as that task's outcomes (task_outcome.go). Here: the lead closes,
// drops or reopens that task (task done|drop <node>/T-n, task set <node>/T-n open), a typed task close (mesh.KindTaskClose)
// the worker's node takes only from the task's filer, and only for a role that works under a lead; and a worker's question
// reaches its lead on another node as a line, kept on the worker's node addressed to the lead, whose answer or lift (todo
// yes|done|answer|ignore|lift <node>/A-n) goes back as a typed reply (mesh.KindAskReply) that node takes only from the ask's
// addressee. Each is applied as the node takes it, and a read receipt says so; a refusal goes back with why.

// farTaskRe is a task's id as a far id may write it: T-14, t14 (an address <node>/<crew> is not one).
var farTaskRe = regexp.MustCompile(`^(?i)t-?[0-9]{1,9}$`)

// closeAcross sends a close, drop or reopen of task ref.id kept on ref.node, from the calling role: only --note goes with it;
// the node there checks the caller filed it.
func (a *app) closeAcross(ref cli.FarRef, st task.State, o taskChange) error {
	if st != task.Done && st != task.Dropped && st != task.Open {
		return fmt.Errorf("%s/%s is kept on %s: from here it is closed (done, dropped) or opened again (open), nothing else",
			ref.Node, ref.ID, ref.Node)
	}

	if o.role != "" || o.on != "" || o.title != "" || o.project != "" || o.url != "" ||
		len(o.refs) > 0 || len(o.unrefs) > 0 || o.budget != "" || o.force ||
		o.verdict != "" || o.noReview || o.findings != nil || o.setCriteria != nil || o.check != nil || o.clearCheck ||
		o.handoff != "" {
		return fmt.Errorf("%s/%s is kept on %s: a close of it from here carries only --note", ref.Node, ref.ID, ref.Node)
	}

	head := string(st) + " " + ref.ID
	if o.note != "" {
		head += ": " + o.note
	}

	return a.farSend(ref, "a close of it", mesh.KindTaskClose, mesh.TaskClose{TaskID: ref.ID, State: string(st), Note: o.note}, head)
}

// farSend queues a typed body of kind for ref's node from the calling role, under the crew's lock, then hands it over at once
// when that node is reachable.
func (a *app) farSend(ref cli.FarRef, what, kind string, payload any, head string) error {
	var line *cli.AcrossLine

	err := a.WithState(func(s *shift.Shift) error {
		x, err := a.AcrossFromHere(s, ref.Node, ref.Node+"/"+ref.ID+" is kept on "+ref.Node, what)
		if err != nil {
			return err
		}

		if line, err = a.QueueAcross(s, x, "", kind, payload, head, ref.ID); err != nil {
			return err
		}

		s.Log(x.From, kind+"-across", "", fmt.Sprintf("%s to %s: %s", line.Rec.RequestID, ref.Node, line.Rec.Head))

		return nil
	})
	if err != nil {
		return err
	}

	a.handAcross(context.Background(), line)

	return nil
}

// filedBy reports whether by (a task's By: role@node for a task asked from another node) is role on node, compared whole: another
// copy of the lead did not file it, as the ledger's closing rule holds here.
func filedBy(by, role, node string) bool {
	who, at, ok := strings.Cut(by, "@")

	return ok && at == node && who == role
}

// takeTaskClose takes a close, drop or reopen of a task here from a role on another node of the crew: refused for good unless the
// writer is placed there, the task is of a role that works under a lead, and the writer filed it (its By, whole); a change the
// ledger refuses (a dirty worktree, criteria with no result) is refused with why. Each request is taken once and kept in the task
// (Task.FarCloses) in the same write as what it changed: a copy of it taken again, after a crash or a lost receipt, changes nothing
// and comes to what it came to the first time; one written before a newer request of its filer was taken, or before the task's
// state last changed here, is late and refused (lateFarClose). A close as done that needs the task's check is kept as pending and
// the ticker runs the check with no lock held (farCloseBeat): its closure comes back as the task's outcome, a refusal as a rejected
// receipt. A read receipt goes back for what is taken.
func (a *app) takeTaskClose(key string, from mesh.Address, id string, b mesh.CrewBody, sent time.Time) error {
	c, err := cli.LocalCrew(key)
	if err != nil {
		return cli.Refusedf("no crew %s here", key)
	}

	var p mesh.TaskClose
	if err := json.Unmarshal(b.Payload, &p); err != nil {
		return cli.Refusedf("task-close payload: %v", err)
	}

	st, err := task.ParseState(p.State)
	if err != nil {
		return cli.Refusedf("task close: %v", err)
	}

	by := b.FromRole + "@" + from.Node
	taken := false

	err = a.ForCrew(c.Path).WithState(func(s *shift.Shift) error {
		if why := crewWriterRefusal(s, from, b, "a close"); why != "" {
			return cli.Refusedf("%s", why)
		}

		here := txt.IfEmpty(s.Crew.Here, s.Node)

		t, err := s.Tasks.Get(p.TaskID)

		switch {
		case errors.Is(err, task.ErrNotFound):
			return cli.Refusedf("no task %s on %s", p.TaskID, here)
		case err != nil:
			return err
		case s.Crew.LeadOf(t.Role) == "":
			return cli.Refusedf("%s on %s is %s's, which works under no lead: it is closed on %s", t.ID, here, t.Role, here)
		case !filedBy(t.By, b.FromRole, from.Node):
			return cli.Refusedf("%s on %s was filed by %s: only who filed a worker's task closes or reopens it from another node, "+
				"and %s did not", t.ID, here, txt.IfEmpty(t.By, "the owner"), by)
		}

		// A copy of a request taken before comes to what it came to then.
		if f, ok := t.FarClose(b.RequestID); ok {
			if f.Outcome == task.FarRefused {
				return cli.Refusedf("%s on %s: %s", t.ID, here, f.Why)
			}

			taken = true

			return nil
		}

		if why := lateFarClose(t, by, sent); why != "" {
			return cli.Refusedf("%s on %s: %s", t.ID, here, why)
		}

		// Its move is open: it stays with its writer and comes once the move ended, to the node that holds it then.
		if line := s.MovingLine(t.Role); line != "" {
			return fmt.Errorf("%s; it waits on %s until the move ends", line, from.Node)
		}

		prev := s.By
		s.By = by

		defer func() { s.By = prev }()

		far := task.FarClose{Request: b.RequestID, Envelope: id, By: by, Crew: from.Crew, To: b.ToRole, State: st, Note: p.Note,
			Sent: sent.UTC()}

		l := a.Ledger(s)
		change := ledger.Change{State: st, Note: p.Note, By: by, Far: &far}

		// A close as done that has a check to run waits for the ticker, which runs it with no lock held: kept now, so that it is
		// taken once whatever comes after.
		plan, err := l.PlanCheck(t.ID, change)
		if err != nil {
			return cli.Refusedf("%s on %s: %v", p.TaskID, here, err)
		}

		if plan != nil {
			return a.keepFarClose(s, t, far)
		}

		was := t

		t, err = l.Set(t.ID, change)

		switch {
		case errors.Is(err, ledger.ErrAlreadyDone):
			taken = true

			return nil
		case err != nil:
			return cli.Refusedf("%s on %s: %v", p.TaskID, here, err)
		}

		s.Log(t.Role, "task-close-across", t.ID, fmt.Sprintf("%s from %s: %s", b.RequestID, by, t.Status()))

		// A drop from the filer's node does to the seat here what a drop made here does: its packet that waits is taken out, a
		// seat that has it is told once; a dropped task reopened is handed to it again.
		a.afterDrop(s, was, t)

		if was.State == task.Dropped && t.State == task.Open && !a.QueuesBehind(s, t) {
			if _, err := s.HandTask(t.Role, t); err != nil {
				s.Log(t.Role, "task-close-across", t.ID, "reopened, not handed: "+err.Error())
			} else {
				s.DeliverTo(t.Role)
			}
		}

		if !t.State.Active() {
			s.NotifyClosed()
			s.ReleaseWaiters()
			s.Deliver()
		}

		taken = true

		return nil
	})

	switch {
	case errors.Is(err, errFarPending):
	case err != nil || !taken:
		return err
	}

	return takenReceipt(key, from, id, b)
}

// errFarPending is a close as done kept to wait on its check: taken, and the read receipt goes back.
var errFarPending = errors.New("its check runs on the next beat")

// keepFarClose keeps far in task t as a close as done that waits on its check, bound to the task as it is now (Task.Bound: a
// newer change of its state, role or hand-out supersedes it), and the mark that has the ticker look for it (farCloseBeat): the
// mark first, so a kept close is never without it.
func (a *app) keepFarClose(s *shift.Shift, t task.Task, far task.FarClose) error {
	if err := os.WriteFile(s.Crew.Layout().FarClose(), nil, 0o600); err != nil {
		return err
	}

	far.At, far.Outcome, far.Taken = s.Now(), task.FarPending, t.Bound()
	t.KeepFarClose(far)

	if err := s.Tasks.Put(t); err != nil {
		return err
	}

	s.Log(t.Role, "task-close-across", t.ID, fmt.Sprintf("%s from %s: done, once its check passes (the next beat runs it)",
		far.Request, far.By))

	return errFarPending
}

// lateFarClose says why a close of task t from its filer by, written at sent on the filer's node, is late, "" when it is not: a
// newer request of by's was taken already (both times are by's node's), or the task's state changed here after sent by anything
// but a close of by's (the two nodes' clocks are compared then).
func lateFarClose(t task.Task, by string, sent time.Time) string {
	if sent.IsZero() {
		return ""
	}

	for _, f := range t.FarCloses {
		if f.By == by && f.Sent.After(sent) {
			return fmt.Sprintf("this close was written at %s, before %s (%s, written at %s), which was taken already: nothing "+
				"changed; look at the task again", stamp(sent), f.Request, f.State, stamp(f.Sent))
		}
	}

	if t.StateAt.IsZero() || !sent.Before(t.StateAt) {
		return ""
	}

	own := slices.ContainsFunc(t.FarCloses, func(f task.FarClose) bool {
		return f.By == by && f.Outcome == task.FarApplied && f.At.Equal(t.StateAt)
	})
	if own {
		return ""
	}

	return fmt.Sprintf("this close was written at %s, and the task became %s here at %s, after it: nothing changed; look at "+
		"the task again", stamp(sent), t.State, stamp(t.StateAt))
}

// stamp is a time as a close's refusal says it.
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// takeAskReply takes an answer to, or a lift of, an ask here from a role on another node of the crew: refused for good unless the
// writer is placed there and the ask is open and addressed to its role (a worker's question to its lead). Applied as the lead here
// would (liftAsk), but an answer owes the worker its line in the ask's own file (farLeadAnswer): one that is down reads it when it
// is next up, one whose queue is full is told by a later beat; a read receipt goes back. A copy of an answer already taken is
// taken again with nothing done.
func (a *app) takeAskReply(key string, from mesh.Address, id string, b mesh.CrewBody) error {
	c, err := cli.LocalCrew(key)
	if err != nil {
		return cli.Refusedf("no crew %s here", key)
	}

	var p mesh.AskReply
	if err := json.Unmarshal(b.Payload, &p); err != nil {
		return cli.Refusedf("ask-reply payload: %v", err)
	}

	by := b.FromRole + "@" + from.Node
	taken := false

	err = a.ForCrew(c.Path).WithState(func(s *shift.Shift) error {
		if why := crewWriterRefusal(s, from, b, "an answer"); why != "" {
			return cli.Refusedf("%s", why)
		}

		here := txt.IfEmpty(s.Crew.Here, s.Node)

		ask, err := cli.AskStore(s.Crew).Get(p.AskID)
		if err != nil {
			return cli.Refusedf("%v on %s", err, here)
		}

		to := ask.Addressee()

		switch {
		case !ask.Open() && ask.ClosedBy == todoflow.AnsweredBy(s, by, "") && sameReply(ask, p):
			taken = true

			return nil
		case !ask.Open() && ask.ClosedBy == todoflow.AnsweredBy(s, by, ""):
			was := ""
			if ask.Answer != "" {
				was = " «" + todoflow.Quoted(ask.Answer, todoflow.TurnHeadMax) + "»"
			}

			return cli.Refusedf("%s on %s is %s already, by your earlier reply%s: this one changed nothing", ask.ID, here, ask.State, was)
		case !ask.Open():
			return cli.Refusedf("%s on %s is %s already", ask.ID, here, ask.State)
		case to == "" && p.Action == "lift":
			return cli.Refusedf("%s on %s is on the owner's list already (lifted, or asked of him): nothing changed", ask.ID, here)
		case to == "":
			return cli.Refusedf("%s on %s is on the owner's list: he answers it", ask.ID, here)
		case to != todoflow.BaseRole(s.Crew.Canonical(b.FromRole)):
			return cli.Refusedf("%s on %s is addressed to %s: %s answers it or lifts it to the owner, and %s did not", ask.ID, here,
				to, to, by)
		}

		prev := s.By
		s.By = by

		defer func() { s.By = prev }()

		if p.Action == "lift" {
			_, err = a.LiftAsk(s, ask.ID)
		} else {
			_, err = todoanswer.FarLeadAnswer(s, by, p.Action, ask, p.Answer)
		}

		if err != nil {
			return cli.Refusedf("%s on %s: %v", ask.ID, here, err)
		}

		taken = true

		return nil
	})
	if err != nil || !taken {
		return err
	}

	return takenReceipt(key, from, id, b)
}

// sameReply reports whether closed ask is what reply p made of it: a copy of that reply, taken again with nothing done. Another
// reply of the same lead (a different answer, or a lift) did not happen, and is refused as the ask stands.
func sameReply(ask asks.Ask, p mesh.AskReply) bool {
	st, ok := map[string]asks.State{"yes": asks.Yes, "done": asks.Done, "answer": asks.Answered, "ignore": asks.Ignored}[p.Action]

	return ok && ask.State == st && ask.Answer == p.Answer
}

// takenReceipt queues the read receipt of a close or a reply taken here, back to its writer: its envelope id is fixed by the
// envelope and the stage, so a copy taken again queues the same one.
func takenReceipt(key string, from mesh.Address, id string, b mesh.CrewBody) error {
	me, err := cli.OpenNode()
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	_, err = me.QueueReceipt(key, from, &b, mesh.Receipt{Envelope: id, Track: mesh.TrackDelivery, Stage: "read", At: now}, now)

	return err
}
