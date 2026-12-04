package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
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

// farNumRe is the number of a far id.
var farNumRe = regexp.MustCompile(`^[0-9]{1,9}$`)

// farID reads id as <node>/<prefix><n> (T- or A-): ok is false for an id with no node, which is this node's as before. A node the
// crew file does not list is refused.
func (a *app) farID(id, prefix string) (farRef, bool, error) {
	m := farIDRe.FindStringSubmatch(strings.TrimSpace(id))
	if m == nil {
		return farRef{}, false, nil
	}

	c, err := crew.Load(a.crewPath())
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

	if o.role != "" || o.on != "" || o.title != "" || o.project != "" || o.url != "" || o.budget != "" || o.force ||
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

	err := a.withState(func(s *shift.Shift) error {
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
// writer is placed there, the task is of a role that works under a lead, and the writer filed it (its By); a change the ledger
// refuses (a dirty worktree, criteria with no result, a check not run) is refused with why. Applied as it is taken, as the filer
// here would; a read receipt goes back.
func (a *app) takeTaskClose(key string, from mesh.Address, id string, b mesh.CrewBody) error {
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

	err = a.forCrew(c.Path).withState(func(s *shift.Shift) error {
		if why := crewWriterRefusal(s, from, b, "a close"); why != "" {
			return refusedf("%s", why)
		}

		here := or(s.Crew.Here, s.Node)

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
				"and %s did not", t.ID, here, or(t.By, "the owner"), by)
		}

		// Its move is open: it stays with its writer and comes once the move ended, to the node that holds it then.
		if line := s.MovingLine(t.Role); line != "" {
			return fmt.Errorf("%s; it waits on %s until the move ends", line, from.Node)
		}

		prev := s.By
		s.By = by

		defer func() { s.By = prev }()

		t, err = a.ledger(s).Set(t.ID, ledger.Change{State: st, Note: p.Note, By: by})

		switch {
		case errors.Is(err, ledger.ErrAlreadyDone):
			taken = true

			return nil
		case err != nil:
			return refusedf("%s on %s: %v", p.TaskID, here, err)
		}

		s.Log(t.Role, "task-close-across", t.ID, fmt.Sprintf("%s from %s: %s", b.RequestID, by, t.Status()))

		if !t.State.Active() {
			s.NotifyClosed()
			s.Deliver()
		}

		taken = true

		return nil
	})
	if err != nil || !taken {
		return err
	}

	return takenReceipt(key, from, id, b)
}

// takeAskReply takes an answer to, or a lift of, an ask here from a role on another node of the crew: refused for good unless the
// writer is placed there and the ask is open and addressed to its role (a worker's question to its lead). Applied as the lead here
// would (leadAnswer, liftAsk): the worker is told; a read receipt goes back. A copy of an answer already taken is taken again
// with nothing done.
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

	err = a.forCrew(c.Path).withState(func(s *shift.Shift) error {
		if why := crewWriterRefusal(s, from, b, "an answer"); why != "" {
			return refusedf("%s", why)
		}

		here := or(s.Crew.Here, s.Node)

		ask, err := askStore(s.Crew).Get(p.AskID)
		if err != nil {
			return refusedf("%v on %s", err, here)
		}

		to := ask.Addressee()

		switch {
		case !ask.Open() && ask.ClosedBy == answeredBy(s, by, ""):
			taken = true

			return nil
		case !ask.Open():
			return refusedf("%s on %s is %s already", ask.ID, here, ask.State)
		case to == "":
			return refusedf("%s on %s is on the owner's list: he answers it", ask.ID, here)
		case to != baseRole(s.Crew.Canonical(b.FromRole)):
			return refusedf("%s on %s is addressed to %s: %s answers it or lifts it to the owner, and %s did not", ask.ID, here,
				to, to, by)
		}

		prev := s.By
		s.By = by

		defer func() { s.By = prev }()

		if p.Action == "lift" {
			_, err = a.liftAsk(s, ask.ID)
		} else {
			_, err = leadAnswer(s, by, p.Action, ask, p.Answer, "")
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
	if err != nil || r.Lead == "" || baseRole(s.By) != baseRole(role) {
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
	ref := or(s.Crew.Here, s.Node) + "/" + ask.ID
	head := "«" + quoted(cmpTitle(ask), turnHeadMax) + "»"

	var text string

	if ask.ForOwner() {
		text = "your worker asked the owner " + ref + " " + head + ": a question about security goes to him at once; " +
			"his answer goes to " + ask.Role + "."
	} else {
		text = "asks you " + ref + " " + head
		if ask.Rec != "" {
			text += " · recommended: «" + quoted(ask.Rec, turnAnswerMax) + "»"
		}

		text += ": answer it with zmina todo yes|done|answer " + ref + ", or lift it to the owner with zmina todo lift " + ref +
			" (it is kept there)."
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
		if perr := askStore(s.Crew).Put(ask); perr != nil {
			return ask.ID + ": its lead " + lead + " on " + x.node + " could not be told (" + err.Error() + "), and it stays on its list: " +
				perr.Error()
		}

		return ask.ID + " is on the owner's list: its lead " + lead + " on " + x.node + " could not be told: " + err.Error()
	}

	s.Log(x.from, "line-across", ask.Task, fmt.Sprintf("%s to %s on %s: %s", line.rec.RequestID, lead, x.node, ask.ID))

	return where + " is sent it (zmina message show " + line.rec.RequestID + "; it goes with the next sync)"
}
