package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/space"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
)

// Lines between roles of one crew on two nodes. zmina send to a role the crew file places on another node writes a
// typed body (mesh.KindCrewLine) from the calling role, keeps a record of it (crewlines/out, by request id) and queues
// it for that node. The node that takes it checks it (same crew, the sender's node listed, the sending role placed
// there, the role it is for placed here), queues it for the role as "from <role>@<node>: <text>" with an ack id, and
// marks it under shift.CrewPrefix; the shift adds submitted and read (the reader's own ack). From the committed
// stages, reconcileCrewLines sends each stage back once as a signed receipt; a refusal goes back as a rejected
// receipt with its reason (mesh). The sender's record takes them: zmina lines receipts.

func crewLineStore(c *crew.Crew) message.CrewLineStore {
	return message.CrewLineStore{Dir: filepath.Join(c.StateDir(), "crewlines")}
}

// transport is how this command reaches another node: the test's pipes when set, else the address book's ssh or command.
func (a *app) transport() mesh.Transport {
	if a.pushTransport != nil {
		return a.pushTransport
	}

	return mesh.Exec{}
}

// acrossLine is a line, or a request for a task, queued for a role on another node, to hand over once the crew lock is let
// go.
type acrossLine struct {
	me   *mesh.Node
	env  mesh.Envelope
	rec  message.CrewLineOut
	node string
	// space are the files of the organization's shared space a line between crews names, at their revisions.
	space []space.Ref
}

// acrossFrom is where a line or a task request to a role on another node goes from: this node, the role's node, the
// crew's name (here and there alike) and the calling role.
type acrossFrom struct {
	me              *mesh.Node
	node, key, from string
}

// acrossOf checks a line or a task (what: "a line to it", "a task for it") from the calling role to role's copy on node
// (role@node; "" for the node its bare name means, as the crew file places it on another node) may go. nil, nil when it is
// not one that crosses (a crew that is not spread, or that this machine runs nothing of, the dispatcher, a role the file
// does not have, a node that does not run it): the caller refuses it as before.
func (a *app) acrossOf(s *shift.Shift, role, node, what string) (*acrossFrom, error) {
	r, err := s.Role(role)
	if err != nil || !s.Crew.Spread() || !s.Crew.Runs() || r.Name == s.Crew.Dispatcher {
		return nil, nil
	}

	if node == "" {
		node = s.Crew.PlacementOf(r)
	}

	if !s.Crew.HasNode(node) || node == s.Crew.Here || !s.Crew.PlacedOn(r, node) {
		return nil, nil
	}

	// The owner's hand, or a role not placed here: refused with the command that does reach the seat there.
	if fr, err := s.Role(s.By); err != nil || !s.Crew.PlacedHere(fr) {
		return nil, fmt.Errorf("%s is placed on %s: %s goes from a role of this crew placed here, as itself ($ZMINA_ROLE), "+
			"and %q is none; the owner reaches it with zmina attach %s %s", role, node, what, s.By,
			mesh.Address{Node: node, Crew: a.CrewKey()}, role)
	}

	return a.acrossFromHere(s, node, role+" is placed on "+node, what)
}

// acrossFromHere is where a typed body to node goes from: the calling role, which has to be a role of this crew placed here, and
// this crew registered here under its name. head opens a refusal ("analyst is placed on beta").
func (a *app) acrossFromHere(s *shift.Shift, node, head, what string) (*acrossFrom, error) {
	// Only a role writes to a role: the receiver checks the role it is written by is placed on this node.
	from := s.By

	fr, err := s.Role(from)
	if err != nil || !s.Crew.PlacedHere(fr) {
		return nil, fmt.Errorf("%s: %s goes from a role of this crew placed here, as itself ($ZMINA_ROLE), "+
			"and %q is none; the owner talks to it through zmina attach there", head, what, from)
	}

	// The receipts and the answer come back to the crew the address names: that has to be this crew file, registered here
	// under that name, never a name taken from the file's own name or another crew's.
	key := a.CrewKey()
	if reg, err := localCrew(key); err != nil || !sameFile(reg.Path, s.Crew.Path) {
		return nil, fmt.Errorf("%s: %s goes from a crew registered on this node, and %s is not one "+
			"(its answer and receipts come back to the crew of that name here); register it as ~/.zmina/<name>/crew.yaml",
			head, what, s.Crew.Path)
	}

	me, err := openNode()
	if err != nil {
		return nil, err
	}

	return &acrossFrom{me: me, node: node, key: key, from: from}, nil
}

// queueAcross writes a typed body of kind with payload from x's role to role, keeps its record (head and about are what
// the record shows of it), then queues its envelope: the record first, so its receipts have one to land on.
func (a *app) queueAcross(s *shift.Shift, x *acrossFrom, role, kind string, payload any, head, about string) (*acrossLine, error) {
	me := x.me
	to := mesh.Address{Node: x.node, Crew: x.key}
	now := s.Now()

	rid, err := mesh.NewRequestID(me.Name, now)
	if err != nil {
		return nil, err
	}

	b, err := mesh.NewCrewBody(kind, rid, x.from, role, "", payload)
	if err != nil {
		return nil, err
	}

	b.Roam = roamOf(s.Crew, role)

	e, err := me.NewCrewEnvelope(x.key, to, b, now)
	if err != nil {
		return nil, err
	}

	if peer := peerOf(me, x.node); len(e.Body) > peer.Takes() {
		return nil, fmt.Errorf("%d bytes: %s takes at most %d%s", len(e.Body), x.node, peer.Takes(), olderPeer(peer))
	}

	rec := message.CrewLineOut{RequestID: rid, Envelope: e.ID, From: mesh.Address{Node: me.Name, Crew: x.key}.String(),
		FromRole: x.from, To: to.String(), ToRole: role, Task: about, Head: tellHead(head), Sent: now.UTC()}
	if kind != mesh.KindCrewLine {
		rec.Kind = kind
	}

	store := crewLineStore(s.Crew)
	if err := store.PruneOut(now, message.CrewLineKeep); err != nil {
		return nil, err
	}

	if err := store.SaveOut(rec); err != nil {
		return nil, err
	}

	if err := me.Queue(e); err != nil {
		return nil, err
	}

	return &acrossLine{me: me, env: e, rec: rec, node: x.node}, nil
}

// lineAcross writes and queues a line from the calling role to role's copy on node ("" for the node the crew file places
// it on, another one): the record first, then the envelope. nil, nil when the line is not one that crosses (acrossOf).
func (a *app) lineAcross(s *shift.Shift, role, node, text, taskID string) (*acrossLine, error) {
	x, err := a.acrossOf(s, role, node, "a line to it")
	if x == nil || err != nil {
		return nil, err
	}

	about := ""

	if taskID != "" {
		t, err := s.Tasks.Get(taskID)
		if err != nil {
			return nil, err
		}

		// Carried as text: there is no card of it there.
		about = x.me.Name + " " + t.ID
	}

	line, err := a.queueAcross(s, x, role, mesh.KindCrewLine, mesh.CrewLine{Text: text, Task: about}, text, about)
	if err != nil {
		return nil, err
	}

	s.Log(x.from, "line-across", taskID, fmt.Sprintf("%s to %s on %s: %s", line.rec.RequestID, role, x.node, line.rec.Head))

	return line, nil
}

// handAcross says the line or task request is queued, then hands it to its node now when that node is reachable (the ticker tries
// within a minute otherwise), and says where it is.
func (a *app) handAcross(ctx context.Context, x *acrossLine) {
	fmt.Fprintf(a.Out, "queued %s: a %s for %s on %s\n", x.rec.RequestID, crewRecordNoun(x.rec), crewLineTarget(x.rec), x.node)
	a.sayNames(x)

	me := x.me
	me.CrewLines = a.crewLinesFrom()
	me.OrgLines = true

	ok := false

	for _, s := range me.Sync(ctx, a.transport(), []mesh.Discovery{mesh.Book{Node: me}}, a.deliverFrom(), x.node,
		peerTimeout, 0, time.Now) {
		ok = ok || s.Err == nil
	}

	switch problem, _ := me.PendingError(x.env.ID); {
	case !queued(me, x.env.ID):
		fmt.Fprintf(a.Out, "handed over to %s: %s\n", x.node, a.crewLineWhere(x.rec))
	case problem != "":
		fmt.Fprintf(a.Out, "it waits here: %s\n", problem)
	case !ok:
		fmt.Fprintf(a.Out, "it goes with the next sync (the ticker, every minute) — zmina node ls\n")
	default:
		fmt.Fprintf(a.Out, "%s did not take it yet: it goes with the next sync\n", x.node)
	}

	if x.rec.IsTask() {
		fmt.Fprintf(a.Out, "receipts: zmina lines receipts show %s (created, with the task's id on %s, or refused, with why)\n",
			x.rec.RequestID, x.node)

		return
	}

	if x.rec.IsFar() {
		fmt.Fprintf(a.Out, "receipts: zmina lines receipts show %s (taken on %s, or refused, with why)\n", x.rec.RequestID, x.node)

		return
	}

	fmt.Fprintf(a.Out, "receipts: zmina lines receipts show %s (queued, submitted, read as %s takes it)\n", x.rec.RequestID, x.rec.ToRole)
}

// crewLineTarget is the role a sent line or task request is for, as its writer names it: the role, or <crew>/<role> for
// another crew's.
func crewLineTarget(t message.CrewLineOut) string {
	if t.IsFar() {
		return t.Task
	}

	if from, to := mustAddr(t.From), mustAddr(t.To); from.Crew != to.Crew {
		return to.Crew + "/" + t.ToRole
	}

	return t.ToRole
}

// crewLineTo is what a record went to on its node: the role, or for a close or a reply the task or ask it names there.
func crewLineTo(t message.CrewLineOut) string {
	if t.IsFar() {
		return t.Task
	}

	return t.ToRole
}

// crewRecordNoun is what a record sent to a role on another node is of: a line, a task, or a lead's close or reply.
func crewRecordNoun(t message.CrewLineOut) string {
	switch t.Kind {
	case mesh.KindTaskRequest:
		return "task"
	case mesh.KindTaskClose:
		return "close"
	case mesh.KindAskReply:
		return "reply"
	}

	return "line"
}

// crewLineWhere is the stage the record of a sent line holds now: a receipt may have come back in the same session.
func (a *app) crewLineWhere(rec message.CrewLineOut) string {
	c, err := localCrew(mustAddr(rec.From).Crew)
	if err != nil {
		return "no receipt yet"
	}

	cr, err := crew.Load(c.Path)
	if err != nil {
		return "no receipt yet"
	}

	if t, err := crewLineStore(cr).LoadOut(rec.RequestID); err == nil {
		return crewLineSummary(t)
	}

	return "no receipt yet"
}

// sameFile reports whether two paths name one file: the same path, or the same file through a link.
func sameFile(x, y string) bool {
	if cli.SamePath(x, y) {
		return true
	}

	fx, err1 := os.Stat(x)
	fy, err2 := os.Stat(y)

	return err1 == nil && err2 == nil && os.SameFile(fx, fy)
}

func mustAddr(s string) mesh.Address {
	a, _ := mesh.ParseAddress(s)

	return a
}

// crewLinesFrom is how typed bodies between roles reach this node's crews: a line for a role, a request for a task for a
// role, what became of a task a role here asked for, or a receipt for what a role here sent. A body this build does not take
// is left with its writer, with the reason, until this node is updated.
func (a *app) crewLinesFrom() mesh.CrewDeliver {
	return func(key string, from mesh.Address, id string, b mesh.CrewBody, sent time.Time) error {
		switch {
		case b.Kind == mesh.KindCrewLine:
			return a.takeCrewLine(key, from, id, b, sent)
		case b.Kind == mesh.KindReceipt:
			return a.takeCrewReceipt(key, from, b)
		case b.Kind == mesh.KindDispatch:
			return a.takeDispatch(key, from, b)
		case from.Crew != key:
			// Between the crews of an organization only lines and their receipts go: a task is its own crew's ledger's, and is
			// refused here whoever sent it; the role is reached by a line.
			return refusedf("a %s from crew %s to crew %s: between crews only a line and its receipts go, and a task is its own "+
				"crew's ledger's; the role is reached by a line: zmina send %s/%s", b.Kind, from.Crew, key, key, b.ToRole)
		case b.Kind == mesh.KindTaskRequest:
			return a.takeTaskRequest(key, from, id, b)
		case b.Kind == mesh.KindTaskOutcome:
			return a.takeTaskOutcome(key, from, b, sent)
		case b.Kind == mesh.KindTaskClose:
			return a.takeTaskClose(key, from, id, b, sent)
		case b.Kind == mesh.KindAskReply:
			return a.takeAskReply(key, from, id, b)
		}

		return fmt.Errorf("a %s is not taken by this zmina yet: it waits with its writer until this node is updated", b.Kind)
	}
}

// refusedf is a refusal for good: a rejected receipt with the reason goes back to the writer.
func refusedf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", mesh.ErrRefused, fmt.Sprintf(format, args...))
}

// takeCrewLine checks a line from a role on another node, or from a role of another crew of this crew's organization
// on this node, and queues it for its role here, durably, under the crew's lock: the line, its marker and the record of
// it go in one save, and a copy handed again is not queued twice.
func (a *app) takeCrewLine(key string, from mesh.Address, id string, b mesh.CrewBody, sent time.Time) error {
	c, err := localCrew(key)

	switch {
	case err != nil && from.Crew != key:
		// The declaration binds crew key to this node: where it stands is not known here, so the line waits with its writer.
		return fmt.Errorf("no crew %s is registered on this node, so a line between crews for it waits with its writer: %w", key, err)
	case err != nil:
		return refusedf("no crew %s here", key)
	}

	var p mesh.CrewLine
	if err := json.Unmarshal(b.Payload, &p); err != nil {
		return refusedf("crew-line payload: %v", err)
	}

	queuedNow := false

	err = a.forCrew(c.Path).WithState(func(s *shift.Shift) error {
		text, facts := crewLineText(b.FromRole, from.Node, p), shift.Facts{From: b.FromRole + "@" + from.Node}

		// The node the line was taken on: this crew's own, or, for a line from another crew, this node itself, whose crew may
		// declare no nodes.
		here := mesh.Address{Node: s.Crew.Here, Crew: key}

		if from.Crew != key {
			// Read on the organization and rev on the line itself: what this node cannot read on yet, the line waits with its giver.
			why, answer, node, hold := orgLineRefusal(s, key, from, b, p.Org, p.Rev)

			switch {
			case hold:
				return errors.New(why)
			case why != "":
				return refusedf("%s", why)
			}

			here.Node = node
			text, facts = orgLineText(b.FromRole, from, answer, p), shift.Facts{From: b.FromRole + "@" + from.String()}
		} else if why := crewLineRefusal(s, from, b, "a line"); why != "" {
			return refusedf("%s", why)
		}

		// Its move is open: it stays with its writer and comes once the move ended, to the node that holds it then.
		if line := s.MovingLine(b.ToRole); line != "" {
			return fmt.Errorf("%s; it waits on %s until the move ends", line, from.Node)
		}

		marker := shift.CrewPrefix + id
		store := crewLineStore(s.Crew)

		// The files of the shared space a line between crews names: it goes to its role once this node's copy has them.
		var files []string
		if from.Crew != key {
			files = orgops.SpaceNames(p)
		}

		if _, ok := s.State.MessageIDs[marker]; ok {
			return nil
		}

		if _, ok := s.State.MessageStages[marker]; ok {
			return nil
		}

		if t, err := store.LoadIn(id); err == nil && !t.Done.IsZero() {
			return nil
		}

		// Its receipts follow its ack id: a role that never acks is refused, one up from an earlier zmina makes it wait.
		switch now, ever := s.Acks(b.ToRole); {
		case !ever:
			return refusedf("%s on %s takes no acked lines (they are typed into its prompt), and a line across nodes is "+
				"tracked by its reader's ack", b.ToRole, s.Crew.Here)
		case !now:
			return fmt.Errorf("%s on %s runs from an earlier zmina that gives its lines no ack id; it waits on %s until %s "+
				"is restarted", b.ToRole, s.Crew.Here, from.Node, b.ToRole)
		}

		ack, err := s.QueueTrackedFrom(b.ToRole, text, facts)
		if err != nil {
			return err
		}

		if ack == "" {
			return fmt.Errorf("%s took the line with no ack id; it waits on %s", b.ToRole, from.Node)
		}

		s.BindMessage(marker, ack)
		s.MessageStage(marker, "queued")

		if err := store.SaveIn(message.CrewLineIn{Envelope: id, RequestID: b.RequestID, Origin: from.String(),
			Recipient: here.String(), FromRole: b.FromRole, ToRole: b.ToRole, Sent: sent.UTC(), At: s.Now().UTC(), Ack: ack,
			Org: p.Org, Rev: p.Rev, Space: files}); err != nil {
			return err
		}

		s.DeliverTo(b.ToRole)

		// A line from the role's own copy on another node (a new copy asking this one for a handover) wakes this copy when it is
		// down: the copy that holds the work is the only one that can answer it, and it would wait for a hand otherwise.
		if from.Crew == key && b.FromRole == b.ToRole && !s.IsUp(b.ToRole) {
			if why := s.StartForLine(b.ToRole); why != "" {
				s.Log(b.ToRole, "copy-wake-failed", "", "its copy on "+from.Node+" wrote to it, and it did not start: "+why)
			} else {
				s.Log(b.ToRole, "copy-woke", "", "started: its copy on "+from.Node+" wrote to it")
			}
		}

		queuedNow = true

		return nil
	})
	if err != nil {
		return err
	}

	// The queued stage is committed now: its receipt goes at once, so the writer's pull in this session takes it.
	if queuedNow {
		_ = a.forCrew(c.Path).WithState(a.reconcileMessages)
	}

	return nil
}

// crewLineRefusal says why what (a line, a task) from a role on another node is refused for good here, "" when it is
// taken: the crew here lists the writer's node, the writing role is placed on that node, and the role it is for is one of
// this crew's, not the dispatcher (each node runs its own), and placed here. A role's copy (dev#2) is placed where its
// role is.
func crewLineRefusal(s *shift.Shift, from mesh.Address, b mesh.CrewBody, what string) string {
	if why := crewWriterRefusal(s, from, b, what); why != "" {
		return why
	}

	c := s.Crew
	here := txt.IfEmpty(c.Here, s.Node)

	// The writer's record of a roaming role's holder, when later than this node's, is taken first: the line was sent here
	// because the writer's node knows of a hop this one has not heard of yet.
	if b.Roam != nil {
		_, _ = s.AdoptHolder(b.ToRole, from.Node, crew.Holder{Node: b.Roam.Holder, Epoch: b.Roam.Epoch, Hop: b.Roam.Hop})
	}

	tr, err := s.Role(b.ToRole)

	switch {
	case err != nil:
		return fmt.Sprintf("no role %s in crew %s on %s", b.ToRole, from.Crew, here)
	case tr.Name == c.Dispatcher:
		return fmt.Sprintf("%s across nodes goes to a role, not the dispatcher: each node runs its own (%s)",
			what, strings.Join(c.DispatcherNodes(), ", "))
	case !c.PlacedHere(tr) && c.Roams(tr):
		return fmt.Sprintf("%s is held by %s, not by %s: %s for it is not carried on; write it again, and it goes to %s",
			b.ToRole, c.WhereIs(tr), here, what, txt.IfEmpty(c.HolderOf(tr).Node, "the node that holds it"))
	case !c.PlacedHere(tr):
		return fmt.Sprintf("%s is placed on %s, not on %s: %s for it is not carried on", b.ToRole, c.WhereIs(tr), here, what)
	}

	return ""
}

// roamOf is the holder record of role that goes on a body for it, nil when the role does not roam: the receiver takes it
// when it is later than its own.
func roamOf(c *crew.Crew, role string) *mesh.RoamHolder {
	r := c.Roles[c.Canonical(role)]
	if !c.Roams(r) {
		return nil
	}

	h := c.HolderOf(r)
	if h.Node == "" {
		return nil
	}

	return &mesh.RoamHolder{Role: role, Holder: h.Node, Epoch: h.Epoch, Hop: h.Hop}
}

// crewWriterRefusal is the writer's half of crewLineRefusal: this crew spread over nodes and run here, the writer's node one of
// them, and the writing role placed there.
func crewWriterRefusal(s *shift.Shift, from mesh.Address, b mesh.CrewBody, what string) string {
	c := s.Crew
	here := txt.IfEmpty(c.Here, s.Node)

	switch {
	case !c.Spread():
		return fmt.Sprintf("crew %s on %s declares no nodes:, so it does not list %s", from.Crew, here, from.Node)
	case !c.Runs():
		return fmt.Sprintf("%s runs nothing of crew %s: it is not one of its nodes: (%s)", here, from.Crew, strings.Join(c.NodeNames(), ", "))
	case !c.HasNode(from.Node):
		return fmt.Sprintf("%s is not one of crew %s's nodes: (%s) on %s", from.Node, from.Crew, strings.Join(c.NodeNames(), ", "), here)
	}

	fr, err := s.Role(b.FromRole)

	switch {
	case err != nil:
		return fmt.Sprintf("no role %s in crew %s on %s, so none wrote it", b.FromRole, from.Crew, here)
	case fr.Name == c.Dispatcher && !slices.Contains(c.DispatcherNodes(), from.Node):
		return fmt.Sprintf("the dispatcher runs on %s, not on %s: %s in its name from %s is refused",
			strings.Join(c.DispatcherNodes(), ", "), from.Node, what, from.Node)
	case fr.Name != c.Dispatcher && !c.PlacedOn(fr, from.Node) && !c.MayHold(fr, from.Node):
		return fmt.Sprintf("%s is placed on %s, not on %s: %s in its name from %s is refused", b.FromRole, c.WhereIs(fr),
			from.Node, what, from.Node)
	}

	return ""
}

// crewLineText is a line from a role on another node as its reader gets it: who wrote it and where, the task it is
// about on the writer's side when it names one, and its text on one line.
func crewLineText(fromRole, node string, p mesh.CrewLine) string {
	head := "from " + fromRole + "@" + node
	if p.Task != "" {
		head += " (about " + strings.Join(strings.Fields(tmux.Printable(p.Task)), " ") + ")"
	}

	return head + ": " + strings.Join(strings.Fields(tmux.Printable(p.Text)), " ")
}

// takeCrewReceipt records a receipt for a line a role of crew key sent. A receipt for a line not on record is taken and
// dropped; one that does not match its line is refused (a receipt gets no receipt back). A rejection is told to the
// role that wrote the line, once.
func (a *app) takeCrewReceipt(key string, from mesh.Address, b mesh.CrewBody) error {
	c, err := localCrew(key)
	if err != nil {
		return refusedf("no crew %s here", key)
	}

	r, err := b.ReceiptOf()
	if err != nil {
		return refusedf("receipt: %v", err)
	}

	return a.forCrew(c.Path).WithState(func(s *shift.Shift) error {
		// A refusal of a batch for home's dispatcher is the pass's: what it held is acted on here, never dropped.
		if from.Crew == key {
			if me, err := openNode(); err == nil {
				if mine, err := takeDispatchRefusal(s, me.Name, r); mine {
					return err
				}
			}
		}

		store := crewLineStore(s.Crew)

		err := store.ApplyReceipt(from.String(), b, r, s.Now())

		switch {
		case errors.Is(err, message.ErrUnknownCrewLine):
			return nil
		case errors.Is(err, message.ErrBadCrewReceipt):
			return refusedf("%v", err)
		case err != nil:
			return err
		}

		if r.Stage == "created" {
			if t, err := store.Find(b.Correlation, r.Envelope); err == nil {
				s.Log(t.FromRole, "task-across-created", "", fmt.Sprintf("%s for %s: %s %s", t.RequestID, t.ToRole,
					mustAddr(t.To).Node, r.TaskID))
			}
		}

		if r.Stage != "rejected" {
			return nil
		}

		// Told to its writer now when it can take it; else the next reconcile tells it.
		tellRefusals(s, store)

		return nil
	})
}

// refusedPrefix opens the state marker of a refusal of a line sent from here that its writer was told of:
// "crew/refused/<request id>". Kept in the same save as the line that tells it, so it is told once, and told later
// when it could not be at first (the writer's queue was full).
const refusedPrefix = shift.CrewPrefix + "refused/"

// tellRefusals tells each writer here of its lines refused on another node that it was not told of yet, and logs
// each once. A writer that is not placed here, or is gone, is marked without a line; one whose queue is full is
// tried again by the next reconcile.
func tellRefusals(s *shift.Shift, store message.CrewLineStore) {
	all, err := store.AllOut()
	if err != nil {
		return
	}

	now := s.Now()

	for _, t := range all {
		marker := refusedPrefix + t.RequestID
		if t.Rejected == nil || now.Sub(t.Rejected.Seen) > message.CrewLineKeep {
			continue
		}

		if _, told := s.State.MessageStages[marker]; told {
			continue
		}

		dest := crewLineDest(t)
		why := rejectedWhy(t.Rejected.Reason)

		said, event := fmt.Sprintf("your line %s to %s was refused there: %s", t.RequestID, dest, why), "line-refused-across"
		switch {
		case t.IsTask():
			said, event = fmt.Sprintf("your task request %s for %s was refused there, no task was made: %s", t.RequestID,
				dest, why), "task-refused-across"
		case t.IsFar():
			said, event = fmt.Sprintf("your %s %s of %s was refused there, nothing changed: %s", crewRecordNoun(t), t.RequestID,
				dest, why), crewRecordNoun(t)+"-refused-across"
		}

		// Told to its writer, who would wait for an answer otherwise.
		if fr, err := s.Role(t.FromRole); err == nil && s.Crew.PlacedHere(fr) {
			if _, err := s.QueueTrackedFrom(t.FromRole, said, shift.Facts{From: "zmina"}); err != nil {
				continue
			}
		}

		s.MessageStage(marker, "told")
		s.Log(t.FromRole, event, "", fmt.Sprintf("%s to %s: %s", t.RequestID, dest, why))
	}
}

// reconcileCrewLines queues the receipts of the lines this crew took from roles on other nodes, from committed stages
// only, each stage once (the receipt's envelope id is fixed by its line and stage, so a crash between queueing and the
// record's save queues the same one again). A line read or refused whose receipt is queued is done: its marker goes, its
// record stays until CrewLineKeep so a late copy is not queued again. Receipts are reconciled whatever a record's age;
// past CrewLineKeep it goes only once nothing is owed on it.
func (a *app) reconcileCrewLines(s *shift.Shift) error {
	store := crewLineStore(s.Crew)

	all, err := store.AllIn()
	if err != nil {
		return err
	}

	now := s.Now().UTC()

	var errs []error

	var me *mesh.Node

	for _, t := range all {
		marker := shift.CrewPrefix + t.Envelope
		done := !t.Done.IsZero()

		if !done {
			if me == nil {
				if me, err = openNode(); err != nil {
					return err
				}
			}

			if err := reconcileCrewLine(s, store, me, &t, marker, now); err != nil {
				errs = append(errs, fmt.Errorf("receipts for %s: %w", t.Envelope, err))

				continue
			}
		}

		// Past its keep, a record goes once its line no longer waits (while it does, its admission is read from the
		// record at delivery), and not in the pass that completed it: the drop of its line and marker is saved first.
		completedNow := !done && !t.Done.IsZero()
		if now.Sub(t.At) <= message.CrewLineKeep || s.AckWaiting(t.Ack) || completedNow {
			continue
		}

		s.ForgetMessage(marker)

		if err := store.RemoveIn(t.Envelope); err != nil {
			errs = append(errs, err)
		}
	}

	tellRefusals(s, store)
	tellOutcomes(s, store)

	// A marker whose record is gone ages out, unless its line still waits: then it stays, and the line is refused at
	// delivery for want of a record (orgLineAdmitted).
	for marker, stages := range s.State.MessageStages {
		if !strings.HasPrefix(marker, shift.CrewPrefix) || s.AckWaiting(s.State.MessageIDs[marker]) {
			continue
		}

		var newest time.Time
		for _, at := range stages {
			if at.After(newest) {
				newest = at
			}
		}

		if now.Sub(newest) > message.CrewLineKeep {
			s.ForgetMessage(marker)
		}
	}

	return errors.Join(errs...)
}

func reconcileCrewLine(s *shift.Shift, store message.CrewLineStore, me *mesh.Node, t *message.CrewLineIn, marker string,
	now time.Time,
) error {
	origin, err := mesh.ParseAddress(t.Origin)
	if err != nil {
		return err
	}

	recipient, err := mesh.ParseAddress(t.Recipient)
	if err != nil {
		return err
	}

	committed := s.CommittedMessageStages[marker]
	of := mesh.CrewBody{RequestID: t.RequestID, FromRole: t.FromRole, ToRole: t.ToRole}

	// Dropped before its role had it (its organization's admission no longer held at delivery): one rejected receipt says
	// so to its writer, and the line is done; no read follows.
	if t.Refused != "" {
		if _, sent := t.Receipts["rejected"]; !sent {
			if _, err := me.QueueReceipt(recipient.Crew, origin, &of, mesh.Receipt{Envelope: t.Envelope, Track: mesh.TrackOutcome,
				Stage: "rejected", At: t.RefusedAt.UTC(), Reason: mesh.ErrRefused.Error() + ": " + t.Refused}, s.Now()); err != nil {
				return err
			}

			if t.Receipts == nil {
				t.Receipts = map[string]time.Time{}
			}

			t.Receipts["rejected"] = now
		}

		// Its line goes in the same save as its marker: a refusal recorded before a crash that kept the old queue does
		// not leave the line to be delivered with no marker to check it by.
		s.DropWaiting(t.Ack, t.Refused)

		t.Done = now
		s.ForgetMessage(marker)

		return store.SaveIn(*t)
	}

	for _, stage := range mesh.DeliveryStages {
		at, ok := committed[stage]
		if _, sent := t.Receipts[stage]; !ok || sent {
			continue
		}

		if _, err := me.QueueReceipt(recipient.Crew, origin, &of, mesh.Receipt{Envelope: t.Envelope, Track: mesh.TrackDelivery,
			Stage: stage, At: at.UTC()}, s.Now()); err != nil {
			return err
		}

		t.Receipts[stage] = now

		if err := store.SaveIn(*t); err != nil {
			return err
		}
	}

	if _, read := t.Receipts["read"]; read {
		t.Done = now
		s.ForgetMessage(marker)

		return store.SaveIn(*t)
	}

	return nil
}

// crewLineStageWords say a delivery stage as the writer reads it.
var crewLineStageWords = map[string]string{
	"queued":    "queued for its role",
	"submitted": "in its role's conversation",
	"read":      "read by its role",
}

// crewLineSummary is where a sent crew line or task request is, as its receipts say: a task request names its task there
// ("created beta T-1"), and once it reported, its newest closure or result ("done beta T-1").
func crewLineSummary(t message.CrewLineOut) string {
	switch {
	case t.Rejected != nil:
		return "refused: " + rejectedWhy(t.Rejected.Reason)
	case t.Closure != nil || t.Result != nil:
		o := t.Closure
		if o == nil {
			o = t.Result
		}

		summary := fmt.Sprintf("%s %s %s %s", outcomeWords[o.Event], mustAddr(t.To).Node, o.TaskID, o.Seen.Local().Format("15:04:05"))
		if o.Undelivered != "" {
			summary += " (undelivered here)"
		}

		return summary
	case t.Created != nil:
		return fmt.Sprintf("created %s %s %s", mustAddr(t.To).Node, t.Created.TaskID, t.Created.Seen.Local().Format("15:04:05"))
	case t.Stage != "" && t.IsFar():
		return fmt.Sprintf("taken there %s", t.Stages[t.Stage].Local().Format("15:04:05"))
	case t.Stage != "":
		return fmt.Sprintf("%s %s", crewLineStageWords[t.Stage], t.Stages[t.Stage].Local().Format("15:04:05"))
	}

	return "no receipt yet"
}

// rejectedWhy is a refusal's reason without the word refused it starts with.
func rejectedWhy(reason string) string {
	return strings.TrimPrefix(reason, mesh.ErrRefused.Error()+": ")
}

// listCrewLines prints the lines and task requests this crew's roles sent to roles on other nodes, oldest first.
func (a *app) listCrewLines(s *shift.Shift) error {
	all, err := crewLineStore(s.Crew).AllOut()
	if err != nil {
		return err
	}

	for _, t := range all {
		fmt.Fprintf(a.Out, "%s · %s · %s · %s@%s → %s@%s · sent %s · %s\n", t.RequestID, crewRecordNoun(t), crewLineSummary(t), t.FromRole, t.From,
			crewLineTo(t), t.To, t.Sent.Local().Format("2006-01-02 15:04:05"), t.Head)
	}

	return nil
}

// showCrewLine prints one line or task request sent to a role on another node: every stage its destination reported, the
// task made there, its refusal, and while it waits here, why.
func (a *app) showCrewLine(t message.CrewLineOut) error {
	fmt.Fprintf(a.Out, "%s · %s · %s\n%s@%s → %s@%s\n%s\n", t.RequestID, crewRecordNoun(t), crewLineSummary(t), t.FromRole, t.From,
		crewLineTo(t), t.To, t.Head)
	fmt.Fprintf(a.Out, "sent: %s · envelope %s\n", t.Sent.Format(time.RFC3339), t.Envelope)

	if t.Task != "" {
		fmt.Fprintf(a.Out, "about: %s\n", t.Task)
	}

	if t.Org != "" {
		fmt.Fprintf(a.Out, "written under: organization %s rev %d\n", t.Org, t.Rev)
	}

	for _, name := range t.Space {
		fmt.Fprintf(a.Out, "names: %s\n", mesh.Plain(name))
	}

	for _, stage := range mesh.DeliveryStages {
		if at, ok := t.Stages[stage]; ok {
			fmt.Fprintf(a.Out, "%s reported by destination: %s (receipt here %s)\n", stage, at.Format(time.RFC3339),
				t.Seen[stage].Format(time.RFC3339))
		}
	}

	if t.Created != nil {
		fmt.Fprintf(a.Out, "created by destination: %s %s at %s (receipt here %s)\n", mustAddr(t.To).Node, t.Created.TaskID,
			t.Created.At.Format(time.RFC3339), t.Created.Seen.Format(time.RFC3339))
	}

	if t.Rejected != nil {
		fmt.Fprintf(a.Out, "rejected by destination: %s (receipt here %s): %s\n", t.Rejected.At.Format(time.RFC3339),
			t.Rejected.Seen.Format(time.RFC3339), rejectedWhy(t.Rejected.Reason))
	}

	for _, track := range outcomeTracks {
		o := t.Outcome(track)
		if o == nil {
			continue
		}

		fmt.Fprintf(a.Out, "%s reported by destination: %s %s, revision %d, at %s (here %s)", outcomeWords[o.Event],
			mustAddr(t.To).Node, o.TaskID, o.Revision, o.At.Format(time.RFC3339), o.Seen.Format(time.RFC3339))

		if g := strings.Join(strings.Fields(tmux.Printable(o.Gist)), " "); g != "" {
			fmt.Fprintf(a.Out, ": %s", g)
		}

		fmt.Fprintln(a.Out)

		// The answer of a task asked with --wait: what that closure carried, kept here for a wait that ran out.
		if ans := strings.TrimSpace(mesh.PlainText(o.Answer)); ans != "" {
			fmt.Fprintf(a.Out, "answer of that closure:\n%s\n", ans)
		}

		if o.Undelivered != "" {
			fmt.Fprintf(a.Out, "undelivered here: %s was not told: %s\n", t.FromRole, o.Undelivered)
		}
	}

	if me, err := openNode(); err == nil && queued(me, t.Envelope) {
		problem, _ := me.PendingError(t.Envelope)
		if problem == "" {
			problem = "not handed over yet: it goes with the next sync"
		}

		fmt.Fprintln(a.Out, "pending:", problem)
	}

	return nil
}

// showCrewLineIn prints one line this crew took from a role of another crew or on another node: where it came from, the
// organization and rev it was written under, and while it waits in its role's queue, why; or its refusal.
func (a *app) showCrewLineIn(t message.CrewLineIn) error {
	fmt.Fprintf(a.Out, "%s · line taken · %s@%s → %s@%s\n", t.RequestID, t.FromRole, t.Origin, t.ToRole, t.Recipient)
	fmt.Fprintf(a.Out, "taken: %s · envelope %s · ack %s\n", t.At.Format(time.RFC3339), t.Envelope, t.Ack)

	if t.Org != "" {
		fmt.Fprintf(a.Out, "written under: organization %s rev %d\n", t.Org, t.Rev)
	}

	for _, name := range t.Space {
		fmt.Fprintf(a.Out, "names: %s%s\n", mesh.Plain(name), keptAt(name, t.Org))
	}

	switch {
	case t.Refused != "":
		fmt.Fprintf(a.Out, "refused: %s (%s)\n", t.Refused, t.RefusedAt.Format(time.RFC3339))
	case t.Held != "":
		fmt.Fprintf(a.Out, "held in %s's queue since %s: %s\n", t.ToRole, t.HeldAt.Format(time.RFC3339), t.Held)
	case !t.Done.IsZero():
		fmt.Fprintf(a.Out, "done: %s\n", t.Done.Format(time.RFC3339))
	}

	return nil
}

// loadCrewLineIn is the record of a line taken, by its envelope id, or by its request id.
func loadCrewLineIn(s *shift.Shift, id string) (message.CrewLineIn, error) {
	store := crewLineStore(s.Crew)

	if mesh.ValidEnvelopeID(id) {
		if t, err := store.LoadIn(id); err == nil {
			return t, nil
		}
	}

	all, err := store.AllIn()
	if err != nil {
		return message.CrewLineIn{}, err
	}

	for _, t := range all {
		if t.RequestID == id {
			return t, nil
		}
	}

	return message.CrewLineIn{}, os.ErrNotExist
}

// loadCrewLineOut is the record of a line sent by request id, or by its envelope id.
func loadCrewLineOut(s *shift.Shift, id string) (message.CrewLineOut, error) {
	store := crewLineStore(s.Crew)

	t, err := store.LoadOut(id)
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return t, err
	}

	all, aerr := store.AllOut()
	if aerr != nil {
		return t, aerr
	}

	for _, o := range all {
		if o.Envelope == id {
			return o, nil
		}
	}

	return t, err
}

// keptAt says where this node keeps the file a line taken names, as it was at the revision named, once it does.
func keptAt(name, orgName string) string {
	refs, why := orgops.SpaceRefs(name, orgName)
	if why != "" || len(refs) != 1 {
		return ""
	}

	if p, ok := space.Open(orgStore().Dir, refs[0].Org).Kept(refs[0]); ok {
		return " (kept here: " + p + ")"
	}

	return ""
}
