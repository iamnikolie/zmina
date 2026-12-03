package cmd

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/shift"
)

// Lines between roles of two member crews of one organization. zmina send <crew>/<role> (or <node>/<crew>/<role>) from a
// role of a crew whose file says org: <org> writes the same typed body a line across nodes is (mesh.KindCrewLine), from
// this node and crew to the node the declaration binds the other crew to, signed. On this node the node takes it as it
// takes one from a peer (DeliverLocal); to another it goes over the mesh, only between nodes that say org_lines (checked
// on every hop, never sent as a tell or under crew_lines alone). The crew it is for checks it where it lands: the
// organization admits both crews there (org.Admit: the receiving crew's file read there, the sender's too when it is on
// the same node, else taken on the envelope's node and crew, which the declaration must bind), the writing role is one
// of its crew's placed on the sending node where that crew's file is read (else node-attested only), and the role it is
// for is one of its own, not the dispatcher, placed there. A task request between crews is refused there too. The line
// waits for its role as "from <role>@<node>/<crew>:", as data, with an ack id; its receipts go back the same way, and its
// writer's record takes them (zmina message ls / show). Admission is read again just before the line is delivered
// (shift.Admitted): a revocation in between drops it, and a rejected receipt tells its writer. The address names the
// node and crew; the roles are the body's.

// orgTarget is a role of another crew an address names: <crew>/<role>, or <node>/<crew>/<role>.
type orgTarget struct{ node, crew, role string }

func (t orgTarget) String() string { return t.crew + "/" + t.role }

// isOrgTarget reports an address of another crew's role rather than a role of this crew: a role's name has no slash.
func isOrgTarget(arg string) bool { return strings.Contains(arg, "/") }

func parseOrgTarget(arg string) (orgTarget, error) {
	var t orgTarget

	parts := strings.Split(arg, "/")

	switch len(parts) {
	case 2:
		t.crew, t.role = parts[0], parts[1]
	case 3:
		t.node, t.crew, t.role = parts[0], parts[1], parts[2]
		if !mesh.ValidName(t.node) {
			return t, fmt.Errorf("%q: another crew's role is <crew>/<role>, or <node>/<crew>/<role>", arg)
		}
	default:
		return t, fmt.Errorf("%q: another crew's role is <crew>/<role>, or <node>/<crew>/<role>", arg)
	}

	if !org.ValidName(t.crew) || t.role == "" {
		return t, fmt.Errorf("%q: another crew's role is <crew>/<role>, or <node>/<crew>/<role>", arg)
	}

	return t, nil
}

// lineOrg writes and queues a line from the calling role to a role of another member crew of this crew's organization:
// the record first, then the envelope. On this node it is checked first as the receiving crew checks it, so a line that
// would be refused there is refused here, with why; on another node the receiving crew's file is out of reach, and the
// declaration's binding of its node is what this side checks.
func (a *app) lineOrg(s *shift.Shift, arg, text, taskID string) (*acrossLine, error) {
	t, err := parseOrgTarget(arg)
	if err != nil {
		return nil, err
	}

	from := s.By

	fr, err := s.Role(from)
	if err != nil || !s.Crew.PlacedHere(fr) {
		return nil, fmt.Errorf("send to %s: a line to another crew's role goes from a role of this crew placed here, as itself "+
			"($ZMINA_ROLE), and %q is none", arg, from)
	}

	me, err := openNode()
	if err != nil {
		return nil, fmt.Errorf("send to %s: a line to another crew's role is signed by this node: %w", arg, err)
	}

	// Its answer and receipts come back to the crew of this name here: that has to be this crew file.
	key := a.crewKey()
	if reg, err := localCrew(key); err != nil || !sameFile(reg.Path, s.Crew.Path) {
		return nil, fmt.Errorf("send to %s: a line to another crew's role goes from a crew registered on this node, and %s is not one "+
			"(its answer and receipts come back to the crew of that name here); register it as ~/.zmina/<name>/crew.yaml", arg, s.Crew.Path)
	}

	if t.crew == key {
		return nil, fmt.Errorf("send to %s: %s is this crew; its roles are reached by name: zmina send %s <text>", arg, key, t.role)
	}

	d, err := orgStore().Standing(me.Owner, key, me.Name, s.Crew.Org)
	if err != nil {
		return nil, fmt.Errorf("send to %s: another crew's role is reached only inside an organization both crews stand in: %w", arg, err)
	}

	node, err := orgNode(d, t)
	if err != nil {
		return nil, fmt.Errorf("send to %s: %w", arg, err)
	}

	// A peer told a newer rev than the one here: what this node holds is stale evidence, and opens nothing.
	if wait := orgStaleFor(me, s.Crew.Org, node); wait != "" {
		return nil, fmt.Errorf("send to %s: not sent: %s; send it again then", arg, wait)
	}

	if node == me.Name {
		if why := orgReceiver(me, d, key, s.Crew, t); why != "" {
			return nil, fmt.Errorf("send to %s: %s", arg, why)
		}
	} else if err := org.Reaches(s.Crew.Org, d, nil, org.Side{Crew: key, Node: me.Name, Says: s.Crew.Org, Read: true},
		org.Side{Crew: t.crew, Node: node}); err != nil {
		return nil, fmt.Errorf("send to %s: %w", arg, err)
	}

	about := ""

	if taskID != "" {
		task, err := s.Tasks.Get(taskID)
		if err != nil {
			return nil, err
		}

		// Carried as text: there is no card of it in the other crew.
		about = me.Name + " " + task.ID
	}

	now := s.Now()

	rid, err := mesh.NewRequestID(me.Name, now)
	if err != nil {
		return nil, err
	}

	b, err := mesh.NewCrewBody(mesh.KindCrewLine, rid, from, t.role, "", mesh.CrewLine{Text: text, Task: about})
	if err != nil {
		return nil, err
	}

	to := mesh.Address{Node: node, Crew: t.crew}

	e, err := me.NewCrewEnvelope(key, to, b, now)
	if err != nil {
		return nil, err
	}

	if len(e.Body) > mesh.BodyMax {
		return nil, fmt.Errorf("send to %s: %d bytes: a line takes at most %d", arg, len(e.Body), mesh.BodyMax)
	}

	if peer := peerOf(me, node); node != me.Name && len(e.Body) > peer.Takes() {
		return nil, fmt.Errorf("send to %s: %d bytes: %s takes at most %d%s", arg, len(e.Body), node, peer.Takes(), olderPeer(peer))
	}

	rec := message.CrewLineOut{RequestID: rid, Envelope: e.ID, From: mesh.Address{Node: me.Name, Crew: key}.String(),
		FromRole: from, To: to.String(), ToRole: t.role, Task: about, Head: tellHead(text), Sent: now.UTC()}

	// Kept before it goes, so its receipts have a record to land on.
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

	s.Log(from, "line-org", taskID, fmt.Sprintf("%s to %s on %s (organization %s): %s", rid, t, node, d.Name, rec.Head))

	return &acrossLine{me: me, env: e, rec: rec, node: node}, nil
}

// handOrg says the line is queued, then hands it to its crew on this node at once (the ticker tries within a minute
// otherwise), and says where it is.
func (a *app) handOrg(x *acrossLine) {
	to := mustAddr(x.rec.To)
	fmt.Fprintf(a.out, "queued %s: a line for %s/%s on %s\n", x.rec.RequestID, to.Crew, x.rec.ToRole, x.node)

	err := a.pumpLocalReports()

	switch problem, _ := x.me.PendingError(x.env.ID); {
	case !queued(x.me, x.env.ID):
		fmt.Fprintf(a.out, "handed over: %s\n", a.crewLineWhere(x.rec))
	case problem != "":
		fmt.Fprintf(a.out, "it waits here: %s\n", problem)
	case err != nil:
		fmt.Fprintf(a.out, "it goes with the next sync (the ticker, every minute): %v\n", err)
	default:
		fmt.Fprintf(a.out, "it goes with the next sync (the ticker, every minute)\n")
	}

	fmt.Fprintf(a.out, "receipts: zmina message show %s (queued, submitted, read as %s takes it)\n", x.rec.RequestID, x.rec.ToRole)
}

// orgNode is the node a target names, or the one node the declaration binds its crew to; never the first of several.
func orgNode(d org.Declaration, t orgTarget) (string, error) {
	c, ok := d.Crews[t.crew]
	if !ok {
		return "", fmt.Errorf("organization %s rev %d does not list crew %s (crews: %s)", d.Name, d.Rev, t.crew,
			strings.Join(d.CrewNames(), ", "))
	}

	switch {
	case t.node != "" && !slices.Contains(c.Nodes, t.node):
		return "", fmt.Errorf("organization %s rev %d binds crew %s to %s, not to node %s", d.Name, d.Rev, t.crew,
			strings.Join(c.Nodes, ", "), t.node)
	case t.node != "":
		return t.node, nil
	case len(c.Nodes) != 1:
		named := make([]string, 0, len(c.Nodes))
		for _, n := range c.Nodes {
			named = append(named, n+"/"+t.String())
		}

		return "", fmt.Errorf("organization %s rev %d binds crew %s to %s: name the node, %s", d.Name, d.Rev, t.crew,
			strings.Join(c.Nodes, ", "), strings.Join(named, " or "))
	}

	return c.Nodes[0], nil
}

// orgReceiver is the receiving crew's check as the writer can make it on this node: the crew is here, its file reads and
// stands in the organization with the writer's, and the role is one of its own, not its dispatcher, placed here. "" when
// a line would be taken.
func orgReceiver(me *mesh.Node, d org.Declaration, key string, cr *crew.Crew, t orgTarget) string {
	lc, err := localCrew(t.crew)
	if err != nil {
		return err.Error()
	}

	tc, err := crew.Load(lc.Path)
	if err != nil {
		return fmt.Sprintf("crew %s's file does not load here, so nothing opens for it: %v", t.crew, err)
	}

	if err := org.Admit(tc.Org, d, nil, org.Side{Crew: key, Node: me.Name, Says: cr.Org, Read: true},
		org.Side{Crew: t.crew, Node: me.Name, Says: tc.Org, Read: true}); err != nil {
		return err.Error()
	}

	return orgRoleHere(&shift.Shift{Crew: tc}, t.crew, t.role, me.Name)
}

// orgRoleHere says why role of crew key (s is its shift) does not take a line from another crew's role on node here: no
// such role, its dispatcher (reached by zmina tell), or a role placed on another node. "" when it does.
func orgRoleHere(s *shift.Shift, key, role, here string) string {

	tr, err := s.Role(role)

	switch {
	case err != nil:
		return fmt.Sprintf("no role %s in crew %s on %s", role, key, here)
	case tr.Name == s.Crew.Dispatcher:
		return fmt.Sprintf("%s is crew %s's dispatcher: a line from another crew goes to it by zmina tell %s, not to a role", role, key,
			key)
	case !s.Crew.PlacedHere(tr):
		return fmt.Sprintf("%s is placed on %s, not on %s: a line for it is not carried on", role, s.Crew.PlacementOf(tr), here)
	}

	return ""
}

// orgAdmission is the receiving crew's (key, its shift s) check of a line a role of crew from wrote: the organization
// this crew's file names admits both crews on this node (org.Admit: this crew's file read here, the writer's too when it
// is on this node, else taken on the envelope's node and crew, which the declaration must bind to each other), and
// fromRole is one of the writing crew's roles, placed on the node the envelope came from, where that crew's file is read
// here; else the role is the sending node's word, checked no further. It returns the declaration that admitted it and
// this node's name, or why not.
func orgAdmission(s *shift.Shift, key string, from mesh.Address, fromRole string) (org.Declaration, string, string) {
	me, err := openNode()
	if err != nil {
		return org.Declaration{}, "", "this machine is no node, so it holds no organization: " + err.Error()
	}

	sender := org.Side{Crew: from.Crew, Node: from.Node}

	var fc *crew.Crew

	if c, err := localCrew(from.Crew); err == nil {
		if cr, err := crew.Load(c.Path); err == nil {
			fc, sender.Says, sender.Read = cr, cr.Org, true
		}
	}

	var (
		d       org.Declaration
		loadErr error
	)

	if s.Crew.Org != "" {
		d, loadErr = orgStore().Load(s.Crew.Org, me.Owner)
	}

	if err := org.Admit(s.Crew.Org, d, loadErr, sender, org.Side{Crew: key, Node: me.Name, Says: s.Crew.Org, Read: true}); err != nil {
		return d, me.Name, err.Error()
	}

	// The writing crew's file is not on this node (it runs on another): the role is the envelope's node's word.
	if fc == nil {
		return d, me.Name, ""
	}

	// The writing role is the envelope's node's word: one of its crew's roles, placed there, and checked no further.
	fr, err := (&shift.Shift{Crew: fc}).Role(fromRole)

	switch {
	case err != nil:
		return d, me.Name, fmt.Sprintf("no role %s in crew %s on %s, so none wrote it", fromRole, from.Crew, me.Name)
	case fc.Spread() && fr.Name == fc.Dispatcher && !slices.Contains(fc.DispatcherNodes(), from.Node):
		return d, me.Name, fmt.Sprintf("crew %s's dispatcher runs on %s, not on %s: a line in its name from %s is refused", from.Crew,
			strings.Join(fc.DispatcherNodes(), ", "), from.Node, from.Node)
	case fc.Spread() && fr.Name != fc.Dispatcher && fc.PlacementOf(fr) != from.Node:
		return d, me.Name, fmt.Sprintf("%s of crew %s is placed on %s, not on %s: a line in its name from %s is refused", fromRole, from.Crew,
			fc.PlacementOf(fr), from.Node, from.Node)
	}

	return d, me.Name, ""
}

// orgStale says why this node's declaration of organization name is not to be read now: a peer told this node, in its
// last session with it (signed under org_v1), a newer rev than this node holds, or one when it holds none. Any peer's
// word counts, the writer's node, a relay or another member's: each proves the rev here stale. A line between crews
// then waits, never admitted nor refused on stale evidence, until the owner's push brings the rev here. "" when no peer
// told a newer rev.
func orgStale(me *mesh.Node, name string) string {
	if name == "" {
		return ""
	}

	held := int64(0)
	if d, err := orgStore().Load(name, me.Owner); err == nil {
		held = d.Rev
	}

	book, _ := me.Peers()
	newest, by := held, ""

	for _, p := range book {
		if !p.OrgV1 {
			continue
		}

		for _, o := range p.Orgs {
			if o.Name == name && o.Rev > newest {
				newest, by = o.Rev, p.Name
			}
		}
	}

	if by == "" {
		return ""
	}

	return fmt.Sprintf("%s told rev %d of organization %s and %s holds %s: a line between its crews waits until the owner's push "+
		"brings that rev here (zmina org push %s --org %s)", by, newest, name, me.Name, orgRevWord(held), me.Name, name)
}

// orgLineHold is mesh.Node.OrgHold: a line this node wrote from one of its crews to another crew's role waits in the
// outbox while that crew's organization here is stale (orgStaleFor), so a line queued before a peer told a newer rev never
// goes under the rev it was written under to a node that does not hold the newer one. Receipts go: they report, they open nothing. A line carried for another node
// is its writer's to hold, and is read again where it lands.
func orgLineHold(me *mesh.Node, e mesh.Envelope) string {
	from, err := mesh.ParseAddress(e.From)
	if err != nil || from.Node != me.Name {
		return ""
	}

	if b, err := mesh.DecodeCrewBody(e.Body); err != nil || b.Kind != mesh.KindCrewLine {
		return ""
	}

	reg, err := localCrew(from.Crew)
	if err != nil {
		return ""
	}

	c, err := crew.Load(reg.Path)
	if err != nil {
		return ""
	}

	to, err := mesh.ParseAddress(e.To)
	if err != nil {
		return ""
	}

	return orgStaleFor(me, c.Org, to.Node)
}

// orgStaleFor is orgStale for a line this node writes to node dest: "" too when dest itself told this node a rev as new
// as any peer told, since dest reads the line on that rev (or a newer one), never on this node's. A line within this
// node is read on this node's rev, so it is held to orgStale.
func orgStaleFor(me *mesh.Node, name, dest string) string {
	wait := orgStale(me, name)
	if wait == "" || dest == me.Name {
		return wait
	}

	newest := int64(0)
	book, _ := me.Peers()

	for _, p := range book {
		if p.OrgV1 && p.RevOf(name) > newest {
			newest = p.RevOf(name)
		}
	}

	for _, p := range book {
		if p.Name == dest && p.OrgV1 && p.RevOf(name) >= newest {
			return ""
		}
	}

	return wait
}

// orgRevWord is a rev a node holds, as a line says it: none when it holds no declaration.
func orgRevWord(rev int64) string {
	if rev == 0 {
		return "none"
	}

	return fmt.Sprintf("rev %d", rev)
}

// orgLineRefusal is crewLineRefusal for a line from a role of another crew: admission, then the role it is for. It
// returns, when the line is taken, the address its reader answers it at: <crew>/<role>, with the node in front when the
// declaration binds the writing crew to more than one; and this node's name, where the line was taken.
func orgLineRefusal(s *shift.Shift, key string, from mesh.Address, b mesh.CrewBody) (why, answer, here string) {
	d, here, why := orgAdmission(s, key, from, b.FromRole)
	if why != "" {
		return why, "", ""
	}

	if why := orgRoleHere(s, key, b.ToRole, here); why != "" {
		return why, "", ""
	}

	answer = from.Crew + "/" + b.FromRole
	if len(d.Crews[from.Crew].Nodes) > 1 {
		answer = from.Node + "/" + answer
	}

	return "", answer, here
}

// orgLineText is a line from another crew's role as its reader gets it: who wrote it, from which node and crew, as data
// it cannot forge its way out of (quoteSafe, «»), and where the answer goes.
func orgLineText(fromRole string, from mesh.Address, answer string, p mesh.CrewLine) string {
	head := "from " + fromRole + "@" + from.String()
	if p.Task != "" {
		head += " (about " + strings.Join(strings.Fields(quoteSafe(p.Task)), " ") + ")"
	}

	body := strings.Join(strings.Fields(quoteSafe(p.Text)), " ")

	return head + ": " + remoteWrap + "«" + body + "» — answer: zmina send " + answer + " \"<one line>\""
}

// orgLineAdmitted is shift.Admitted: a line taken from another crew's role goes only while admission still holds, read on
// the newest rev a peer told of (orgStale: until it is here, the line is held in the queue). Its
// refusal is kept on the line's record, so the line stays refused, and a rejected receipt tells its writer
// (reconcileCrewLine). A line of this crew's own roles on other nodes is not checked here. Its record is what says
// where a line came from, kept as long as the line waits (reconcileCrewLines): one with no record that reads does not
// go, whoever wrote it.
func orgLineAdmitted(s *shift.Shift, marker string) (string, bool) {
	env := strings.TrimPrefix(marker, shift.CrewPrefix)
	if !mesh.ValidEnvelopeID(env) {
		return fmt.Sprintf("its marker %s names no envelope, so where it came from is not known", marker), false
	}

	store := crewLineStore(s.Crew)

	t, err := store.LoadIn(env)
	if err != nil {
		return "its record does not read, so where it came from is not known: " + err.Error(), false
	}

	origin, oerr := mesh.ParseAddress(t.Origin)
	recipient, rerr := mesh.ParseAddress(t.Recipient)

	switch {
	case oerr != nil || rerr != nil:
		return "its record does not read, so its admission cannot be checked: " + errors.Join(oerr, rerr).Error(), false
	case origin.Crew == recipient.Crew:
		return "", false
	case t.Refused != "":
		return t.Refused, false
	}

	// Read on the newest rev a peer told of, never on a staler one held here: it waits in the queue until that rev is here.
	if me, err := openNode(); err == nil {
		if wait := orgStale(me, s.Crew.Org); wait != "" {
			return wait, true
		}
	}

	_, _, why := orgAdmission(s, recipient.Crew, origin, t.FromRole)
	if why == "" {
		return "", false
	}

	why = "refused at delivery: " + why
	t.Refused, t.RefusedAt = why, s.Now().UTC()

	if err := store.SaveIn(t); err != nil && s.Warn != nil {
		s.Warn(fmt.Errorf("the refusal of %s was not recorded, so its writer is not told: %w", t.RequestID, err))
	}

	return why, false
}

// crewLineDest is where a sent line went, as its writer is told: the role on its node, or another crew's role.
func crewLineDest(t message.CrewLineOut) string {
	return crewLineTarget(t) + " on " + mustAddr(t.To).Node
}
