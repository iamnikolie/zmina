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
	"github.com/iamnikolie/zmina/internal/crew"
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

// farRef is a task or an ask named on another node of the crew: <node>/T-<n>, <node>/A-<n>. here says the node is this one: id is
// then the local one.
type farRef struct {
	node, id string
	here     bool
}

// farIDRe is <node>/<id>: a node's name, a slash, and the rest.
var farIDRe = regexp.MustCompile(`^([^/\s]+)/(\S+)$`)

// farTaskRe is a task's id as a far id may write it: T-14, t14 (an address <node>/<crew> is not one).
var farTaskRe = regexp.MustCompile(`^(?i)t-?[0-9]{1,9}$`)

// farNumRe is the number of a far id.
var farNumRe = regexp.MustCompile(`^[0-9]{1,9}$`)

// farID reads id as <node>/<prefix><n> (T- or A-): ok is false for an id with no node, which is this node's as before. A node the
// crew file does not list is refused.
func (a *app) farID(id, prefix string) (farRef, bool, error) {
	m := farIDRe.FindStringSubmatch(strings.TrimSpace(id))
	if m == nil {
		return farRef{}, false, nil
	}

	c, err := crew.Load(a.CrewPath())
	if err != nil {
		return farRef{}, false, err
	}

	local := task.Normalize(m[2])
	if prefix == "A-" {
		local = asks.Normalize(m[2])
	}

	if !strings.HasPrefix(local, prefix) || !farNumRe.MatchString(strings.TrimPrefix(local, prefix)) {
		return farRef{}, false, fmt.Errorf("%s: an id on another node is <node>/%s<n>", id, prefix)
	}

	switch {
	case !c.Spread():
		return farRef{}, false, fmt.Errorf("%s: this crew file declares no nodes:, so nothing of it is kept on another node", id)
	case !c.HasNode(m[1]):
		return farRef{}, false, fmt.Errorf("%s: %s is not one of nodes: (%s)", id, m[1], strings.Join(c.NodeNames(), ", "))
	}

	return farRef{node: m[1], id: local, here: m[1] == c.Here}, true, nil
}

// closeAcross sends a close, drop or reopen of task ref.id kept on ref.node, from the calling role: only --note goes with it;
// the node there checks the caller filed it.
func (a *app) closeAcross(ref farRef, st task.State, o taskChange) error {
	if st != task.Done && st != task.Dropped && st != task.Open {
		return fmt.Errorf("%s/%s is kept on %s: from here it is closed (done, dropped) or opened again (open), nothing else",
			ref.node, ref.id, ref.node)
	}

	if o.role != "" || o.on != "" || o.title != "" || o.project != "" || o.url != "" ||
		len(o.refs) > 0 || len(o.unrefs) > 0 || o.budget != "" || o.force ||
		o.verdict != "" || o.noReview || o.findings != nil || o.setCriteria != nil || o.check != nil || o.clearCheck ||
		o.handoff != "" {
		return fmt.Errorf("%s/%s is kept on %s: a close of it from here carries only --note", ref.node, ref.id, ref.node)
	}

	head := string(st) + " " + ref.id
	if o.note != "" {
		head += ": " + o.note
	}

	return a.farSend(ref, "a close of it", mesh.KindTaskClose, mesh.TaskClose{TaskID: ref.id, State: string(st), Note: o.note}, head)
}

// replyAcross sends an answer to, or a lift of, ask ref.id kept on ref.node, from the calling role: the node there checks the
// ask is addressed to it. A park is the owner's list's: a lead lifts what it cannot settle.
func (a *app) replyAcross(ref farRef, action, words string) error {
	switch {
	case action == "park":
		return fmt.Errorf("%s/%s waits on you, not on the owner: answer it, or lift it to him (zmina todo lift %s/%s)",
			ref.node, ref.id, ref.node, ref.id)
	case action == "answer" && strings.TrimSpace(words) == "":
		return errors.New("an answer needs words")
	}

	head := action + " " + ref.id
	if words != "" {
		head += ": " + words
	}

	return a.farSend(ref, "an answer to it", mesh.KindAskReply, mesh.AskReply{AskID: ref.id, Action: action, Answer: words}, head)
}

// farSend queues a typed body of kind for ref's node from the calling role, under the crew's lock, then hands it over at once
// when that node is reachable.
func (a *app) farSend(ref farRef, what, kind string, payload any, head string) error {
	var line *acrossLine

	err := a.WithState(func(s *shift.Shift) error {
		x, err := a.acrossFromHere(s, ref.node, ref.node+"/"+ref.id+" is kept on "+ref.node, what)
		if err != nil {
			return err
		}

		if line, err = a.queueAcross(s, x, "", kind, payload, head, ref.id); err != nil {
			return err
		}

		s.Log(x.from, kind+"-across", "", fmt.Sprintf("%s to %s: %s", line.rec.RequestID, ref.node, line.rec.Head))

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
	c, err := localCrew(key)
	if err != nil {
		return refusedf("no crew %s here", key)
	}

	var p mesh.TaskClose
	if err := json.Unmarshal(b.Payload, &p); err != nil {
		return refusedf("task-close payload: %v", err)
	}

	st, err := task.ParseState(p.State)
	if err != nil {
		return refusedf("task close: %v", err)
	}

	by := b.FromRole + "@" + from.Node
	taken := false

	err = a.forCrew(c.Path).WithState(func(s *shift.Shift) error {
		if why := crewWriterRefusal(s, from, b, "a close"); why != "" {
			return refusedf("%s", why)
		}

		here := txt.IfEmpty(s.Crew.Here, s.Node)

		t, err := s.Tasks.Get(p.TaskID)

		switch {
		case errors.Is(err, task.ErrNotFound):
			return refusedf("no task %s on %s", p.TaskID, here)
		case err != nil:
			return err
		case s.Crew.LeadOf(t.Role) == "":
			return refusedf("%s on %s is %s's, which works under no lead: it is closed on %s", t.ID, here, t.Role, here)
		case !filedBy(t.By, b.FromRole, from.Node):
			return refusedf("%s on %s was filed by %s: only who filed a worker's task closes or reopens it from another node, "+
				"and %s did not", t.ID, here, txt.IfEmpty(t.By, "the owner"), by)
		}

		// A copy of a request taken before comes to what it came to then.
		if f, ok := t.FarClose(b.RequestID); ok {
			if f.Outcome == task.FarRefused {
				return refusedf("%s on %s: %s", t.ID, here, f.Why)
			}

			taken = true

			return nil
		}

		if why := lateFarClose(t, by, sent); why != "" {
			return refusedf("%s on %s: %s", t.ID, here, why)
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
			return refusedf("%s on %s: %v", p.TaskID, here, err)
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
			return refusedf("%s on %s: %v", p.TaskID, here, err)
		}

		s.Log(t.Role, "task-close-across", t.ID, fmt.Sprintf("%s from %s: %s", b.RequestID, by, t.Status()))

		// A drop from the filer's node does to the seat here what a drop made here does: its packet that waits is taken out, a
		// seat that has it is told once; a dropped task reopened is handed to it again.
		a.afterDrop(s, was, t)

		if was.State == task.Dropped && t.State == task.Open && !a.queuesBehind(s, t) {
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
	c, err := localCrew(key)
	if err != nil {
		return refusedf("no crew %s here", key)
	}

	var p mesh.AskReply
	if err := json.Unmarshal(b.Payload, &p); err != nil {
		return refusedf("ask-reply payload: %v", err)
	}

	by := b.FromRole + "@" + from.Node
	taken := false

	err = a.forCrew(c.Path).WithState(func(s *shift.Shift) error {
		if why := crewWriterRefusal(s, from, b, "an answer"); why != "" {
			return refusedf("%s", why)
		}

		here := txt.IfEmpty(s.Crew.Here, s.Node)

		ask, err := cli.AskStore(s.Crew).Get(p.AskID)
		if err != nil {
			return refusedf("%v on %s", err, here)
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

			return refusedf("%s on %s is %s already, by your earlier reply%s: this one changed nothing", ask.ID, here, ask.State, was)
		case !ask.Open():
			return refusedf("%s on %s is %s already", ask.ID, here, ask.State)
		case to == "" && p.Action == "lift":
			return refusedf("%s on %s is on the owner's list already (lifted, or asked of him): nothing changed", ask.ID, here)
		case to == "":
			return refusedf("%s on %s is on the owner's list: he answers it", ask.ID, here)
		case to != todoflow.BaseRole(s.Crew.Canonical(b.FromRole)):
			return refusedf("%s on %s is addressed to %s: %s answers it or lifts it to the owner, and %s did not", ask.ID, here,
				to, to, by)
		}

		prev := s.By
		s.By = by

		defer func() { s.By = prev }()

		if p.Action == "lift" {
			_, err = a.liftAsk(s, ask.ID)
		} else {
			_, err = todoanswer.FarLeadAnswer(s, by, p.Action, ask, p.Answer)
		}

		if err != nil {
			return refusedf("%s on %s: %v", ask.ID, here, err)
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
	me, err := openNode()
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	_, err = me.QueueReceipt(key, from, &b, mesh.Receipt{Envelope: id, Track: mesh.TrackDelivery, Stage: "read", At: now}, now)

	return err
}

// farLead is the lead role works under when that lead runs on another node of the crew, with the way a line to it goes from here:
// "" and nil when role has no lead, its lead runs here or is moving, the caller is not role itself, or no line to it can go from
// here (the question then goes to the owner, as it did before).
func (a *app) farLead(s *shift.Shift, role string) (string, *acrossFrom) {
	r, err := s.Role(role)
	if err != nil || r.Lead == "" || todoflow.BaseRole(s.By) != todoflow.BaseRole(role) {
		return "", nil
	}

	lr, err := s.Role(r.Lead)
	if err != nil || s.Crew.PlacedHere(lr) || s.MovingLine(r.Lead) != "" {
		return "", nil
	}

	x, err := a.acrossOf(s, r.Lead, "", "a question to it")
	if err != nil || x == nil {
		return "", nil
	}

	return r.Lead, x
}

// tellFarLead sends a worker's lead on another node a line of the question ask (on its list, or on the owner's for security), as
// tellLead says it to a lead here, with the ask named <node>/A-n. A line that cannot be queued leaves the question on the owner's
// list. It returns what the asker is told on stderr.
func (a *app) tellFarLead(s *shift.Shift, x *acrossFrom, lead string, ask asks.Ask) string {
	ref := txt.IfEmpty(s.Crew.Here, s.Node) + "/" + ask.ID

	var text string

	if ask.ForOwner() {
		text = "your worker asked the owner " + ref + " «" + todoflow.Quoted(todoflow.CmpTitle(ask), todoflow.TurnHeadMax) + "»: a question about " +
			"security goes to him at once; his answer goes to " + ask.Role + "."
	} else {
		text = "asks you " + ref + " " + farQuestion(ask) + ": answer it with zmina todo yes|done|answer " + ref +
			", or lift it to the owner with zmina todo lift " + ref + " (it is kept there; this line is all of it that reaches you)."
	}

	about := ""
	if ask.Task != "" {
		about = x.me.Name + " " + ask.Task
	}

	where := ask.ID + " is on the list of your lead " + lead + " on " + x.node + ", who"
	if ask.ForOwner() {
		where = ask.ID + " is on the owner's list (security), and your lead " + lead + " on " + x.node
	}

	line, err := a.queueAcross(s, x, lead, mesh.KindCrewLine, mesh.CrewLine{Text: text, Task: about}, text, about)
	if err != nil {
		if ask.ForOwner() {
			return where + " could not be told: " + err.Error()
		}

		// Its lead never hears of it: the owner's list has it, as it would have before leads.
		ask.To, ask.Updated = "", s.Now()
		if perr := cli.AskStore(s.Crew).Put(ask); perr != nil {
			return ask.ID + ": its lead " + lead + " on " + x.node + " could not be told (" + err.Error() + "), and it stays on its list: " +
				perr.Error()
		}

		return ask.ID + " is on the owner's list: its lead " + lead + " on " + x.node + " could not be told: " + err.Error()
	}

	s.Log(x.from, "line-across", ask.Task, fmt.Sprintf("%s to %s on %s: %s", line.rec.RequestID, lead, x.node, ask.ID))

	return where + " is sent it (zmina lines receipts show " + line.rec.RequestID + "; it goes with the next sync)"
}

// farQuestionMax bounds farQuestion, as its line's body encodes it: the rest of the line and its envelope fit with it into what a
// node that has not said it takes more takes (mesh.OldBodyMax), so a long question is cut rather than its line refused.
const farQuestionMax = 2400

// farQuestionLeast is the fewest characters farQuestion cuts each part to: twelve options of it still fit.
const farQuestionLeast = 16

// farQuestion is a worker's question as its lead on another node reads it, whole: the line is all of it that crosses (no read of an
// ask kept on another node is built), so it carries the question, not only its title, with the options and the recommendation and
// its reason, each bounded as a line quotes them, and cut shorter while the whole is over farQuestionMax.
func farQuestion(ask asks.Ask) string {
	n := todoflow.TurnAnswerMax
	for {
		q := farQuestionCut(ask, n)
		if b, err := json.Marshal(q); err != nil || len(b) <= farQuestionMax || n <= farQuestionLeast {
			return q
		}

		n = n * 3 / 4
	}
}

// farQuestionCut is farQuestion with the question, the recommendation and its reason each cut to n characters.
func farQuestionCut(ask asks.Ask, n int) string {
	head := min(n, todoflow.TurnHeadMax)

	q := "«" + todoflow.Quoted(ask.Text, n) + "»"
	if t := strings.TrimSpace(ask.Title); t != "" && t != strings.TrimSpace(ask.Text) {
		q = "«" + todoflow.Quoted(t, head) + "»: " + q
	}

	if len(ask.Options) > 0 {
		opts := make([]string, 0, len(ask.Options))
		for _, o := range ask.Options {
			opts = append(opts, "«"+todoflow.Quoted(o, head)+"»")
		}

		q += " · options: " + strings.Join(opts, " | ")
	}

	if ask.Rec != "" {
		q += " · recommended: «" + todoflow.Quoted(ask.Rec, n) + "»"
		if ask.Reason != "" {
			q += ", because «" + todoflow.Quoted(ask.Reason, n) + "»"
		}
	}

	return q
}
