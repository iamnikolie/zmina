package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/space"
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
// writer's record takes them (zmina lines receipts). Admission is read again just before the line is delivered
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

	// The line is written under d: a rev newer than it known here (a peer told one) is evidence d is stale, and opens nothing.
	if _, wait := orgLineWait(me, d.Name, d.Rev, node); wait != "" {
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

	text, refs, err := orgSpaceText(d.Name, text)
	if err != nil {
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

	b, err := mesh.NewCrewBody(mesh.KindCrewLine, rid, from, t.role, "", mesh.CrewLine{Text: text, Task: about, Org: d.Name, Rev: d.Rev})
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
		FromRole: from, To: to.String(), ToRole: t.role, Task: about, Org: d.Name, Rev: d.Rev, Head: tellHead(text), Sent: now.UTC()}

	for _, r := range refs {
		rec.Space = append(rec.Space, r.String())
	}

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

	s.Log(from, "line-org", taskID, fmt.Sprintf("%s to %s on %s (organization %s rev %d): %s", rid, t, node, d.Name, d.Rev, rec.Head))

	return &acrossLine{me: me, env: e, rec: rec, node: node, space: refs}, nil
}

// handOrg says the line is queued, then hands it to its crew on this node at once (the ticker tries within a minute
// otherwise), and says where it is.
func (a *app) handOrg(x *acrossLine) {
	to := mustAddr(x.rec.To)
	fmt.Fprintf(a.out, "queued %s: a line for %s/%s on %s\n", x.rec.RequestID, to.Crew, x.rec.ToRole, x.node)

	a.sayNames(x)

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

	fmt.Fprintf(a.out, "receipts: zmina lines receipts show %s (queued, submitted, read as %s takes it)\n", x.rec.RequestID, x.rec.ToRole)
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
		return fmt.Sprintf("%s is crew %s's dispatcher: a line from another crew goes to it by zmina send %s, not to a role", role, key,
			key)
	case !s.Crew.PlacedHere(tr):
		return fmt.Sprintf("%s is placed on %s, not on %s: a line for it is not carried on", role, s.Crew.WhereIs(tr), here)
	}

	return ""
}

// The one rule of a line between the crews of an organization. Every decision about one — its writer's node handing it
// to a peer or to a crew on the same node (orgLineHold), the receiving crew taking it (orgLineRefusal) and delivering it
// to its role (orgLineAdmitted) — reads the organization and the rev the line was written under from the line's own
// record: the envelope's payload where it is handed and taken, the receiving crew's record of it at delivery. Never
// what a crew file says at that moment: a crew file is evidence checked against the record, and the declaration read is
// this node's of the record's organization. Evidence that is missing, does not read, is not registered, or is older
// than a rev this node knows of (the line's own, one a peer told) opens nothing and refuses nothing: the line waits
// where it is, with why (zmina lines receipts show). Only current evidence that says no refuses it.

// orgLineWait is the evidence the rule reads on node me for a line written under rev of organization name and bound for
// node dest: the declaration this node holds of it, or why the line waits. It waits when the line names no
// organization (a record from before lines carried one), when this node holds no declaration of it or one that does not
// read, when that declaration is older than the line's rev or a rev a peer told, or, for another node, when a rev newer
// than the line's is known here and dest has not told it holds one as new. A dest that told a rev as new as any known
// here reads the line on that rev itself, so the line goes to it even while this node's own is behind.
func orgLineWait(me *mesh.Node, name string, rev int64, dest string) (org.Declaration, string) {
	if name == "" || rev < 1 {
		return org.Declaration{}, "it carries no organization and rev of its own (written before a line between crews did), so " +
			"nothing decides on it: it is held; write it again"
	}

	d, err := orgStore().Load(name, me.Owner)

	held := int64(0)
	if err == nil {
		held = d.Rev
	}

	told, by := orgToldNewest(me, name)
	known := max(held, told, rev)

	switch {
	case err != nil && !errors.Is(err, org.ErrNone):
		return d, fmt.Sprintf("this node's declaration of organization %s does not read, so a line between its crews waits "+
			"until it does: %v", name, err)
	case err == nil && dest != me.Name && orgToldBy(me, name, dest) >= known:
		return d, ""
	case held < known && told == known:
		return d, orgWaitWords(by, told, name, me.Name, held)
	case held < known:
		return d, fmt.Sprintf("the line was written under rev %d of organization %s and %s holds %s: it waits until the "+
			"owner's push brings that rev here (zmina org push %s --org %s)", rev, name, me.Name, orgRevWord(held), me.Name, name)
	case dest != me.Name && held > rev:
		return d, fmt.Sprintf("rev %d of organization %s is newer than rev %d the line was written under, and %s told %s: it "+
			"waits until %s holds rev %d (zmina org push %s --org %s)", held, name, rev, dest, orgRevWord(orgToldBy(me, name, dest)),
			dest, held, dest, name)
	}

	return d, ""
}

// orgWaitWords is why a line between the crews of organization name waits on node here, which holds rev held: peer by
// told rev, a newer one.
func orgWaitWords(by string, rev int64, name, here string, held int64) string {
	return fmt.Sprintf("%s told rev %d of organization %s and %s holds %s: a line between its crews waits until the owner's push "+
		"brings that rev here (zmina org push %s --org %s)", by, rev, name, here, orgRevWord(held), here, name)
}

// orgToldNewest is the newest rev of organization name a peer told this node in its last session with it (signed under
// org_v1), and the first peer that told it; 0 and "" when none told one. Any peer's word counts, the writer's node, a
// relay or another member's: each proves an older rev stale.
func orgToldNewest(me *mesh.Node, name string) (int64, string) {
	book, _ := me.Peers()
	newest, by := int64(0), ""

	for _, p := range book {
		if p.OrgV1 && p.RevOf(name) > newest {
			newest, by = p.RevOf(name), p.Name
		}
	}

	return newest, by
}

// orgToldBy is the rev of organization name node told this node in its last session with it under org_v1; 0 for none.
func orgToldBy(me *mesh.Node, name, node string) int64 {
	book, _ := me.Peers()

	for _, p := range book {
		if p.Name == node && p.OrgV1 {
			return p.RevOf(name)
		}
	}

	return 0
}

// orgLineHold is mesh.Node.OrgHold: a line this node wrote from one of its crews to another crew's role waits in the
// outbox, whether it goes to a peer or to a crew on this node, unless the rule reads it on: its own organization and rev
// can be read on here (orgLineWait, toward its destination node), and its writing crew is registered here, its file
// loads and still names that organization (orgWriterHere). Receipts go: they report, they open nothing. A line carried
// for another node is its writer's to hold, and is read again where it lands.
func orgLineHold(me *mesh.Node, e mesh.Envelope) string {
	from, ferr := mesh.ParseAddress(e.From)
	to, terr := mesh.ParseAddress(e.To)

	switch {
	case ferr != nil || terr != nil:
		return "its addresses do not read: " + errors.Join(ferr, terr).Error()
	case from.Node != me.Name:
		return ""
	}

	b, err := mesh.DecodeCrewBody(e.Body)
	if err != nil {
		return "its body does not read here: " + err.Error()
	}

	if b.Kind != mesh.KindCrewLine {
		return ""
	}

	var p mesh.CrewLine
	if err := json.Unmarshal(b.Payload, &p); err != nil {
		return "its payload does not read here: " + err.Error()
	}

	if _, wait := orgLineWait(me, p.Org, p.Rev, to.Node); wait != "" {
		return wait
	}

	// Its writer made every file it names whole before it went; one that is not is not handed over on a guess.
	if _, why := orgSpaceRefs(p.Text, p.Org); why != "" {
		return why
	}

	return orgWriterHere(from.Crew, p.Org)
}

// orgWriterHere is the writing crew's side of the rule on the node it wrote on: crew key is registered here, its file
// loads, and it still says org: name, the organization the line was written under. Else why the line waits.
func orgWriterHere(key, name string) string {
	reg, err := localCrew(key)
	if err != nil {
		return fmt.Sprintf("its writing crew %s is not registered on this node, so where it stands in organization %s is not "+
			"known: %v", key, name, err)
	}

	c, err := crew.Load(reg.Path)
	if err != nil {
		return fmt.Sprintf("crew %s's file does not load here, so where it stands in organization %s is not known: %v", key, name, err)
	}

	if c.Org != name {
		return fmt.Sprintf("crew %s's file says %s now, and the line was written under organization %s: it is not handed "+
			"over on that", key, orgSays(c.Org), name)
	}

	return ""
}

// orgSays is a crew file's org: key as a reason quotes it.
func orgSays(name string) string {
	if name == "" {
		return "no org:"
	}

	return "org: " + name
}

// orgLineCheck is the receiving crew's (key, its shift s) decision on a line crew from's fromRole wrote under rev of
// organization name: this crew's own file names that organization (else refused); the evidence here can be read on
// (orgLineWait; else it waits); the organization admits both crews on this node (org.Admit: this crew's file read
// here, the writer's too when it is registered here, as it must be when it wrote on this node, else taken on the
// envelope's node and crew, which the declaration must bind to each other); and fromRole is one of the writing crew's
// roles, placed on the node the envelope came from, where that crew's file is read here, else the sending node's word.
// It returns the declaration that admitted the line and this node's name; or why not, and whether the line waits (hold)
// rather than being refused.
func orgLineCheck(s *shift.Shift, key string, from mesh.Address, fromRole, name string, rev int64) (org.Declaration, string, string, bool) {
	me, err := openNode()
	if err != nil {
		return org.Declaration{}, "", "this machine is no node, so it holds no organization: " + err.Error(), true
	}

	switch {
	case s.Crew.Org == "":
		return org.Declaration{}, me.Name, fmt.Sprintf("%s says no org:, so it is in no organization: nothing opens across crews", key), false
	case name != "" && s.Crew.Org != name:
		return org.Declaration{}, me.Name, fmt.Sprintf("crew %s's file says org: %s, and the line was written under organization %s: "+
			"one organization's line opens nothing for another's crew", key, s.Crew.Org, name), false
	}

	d, wait := orgLineWait(me, name, rev, me.Name)
	if wait != "" {
		return d, me.Name, wait, true
	}

	sender := org.Side{Crew: from.Crew, Node: from.Node}

	var fc *crew.Crew

	switch c, err := localCrew(from.Crew); {
	case err == nil:
		cr, err := crew.Load(c.Path)
		if err != nil {
			return d, me.Name, fmt.Sprintf("crew %s is registered here and its file does not load, so where it stands in organization "+
				"%s is not known: %v", from.Crew, name, err), true
		}

		fc, sender.Says, sender.Read = cr, cr.Org, true
	case from.Node == me.Name:
		return d, me.Name, fmt.Sprintf("crew %s wrote it on this node and is not registered here, so where it stands in "+
			"organization %s is not known: %v", from.Crew, name, err), true
	}

	if err := org.Admit(name, d, nil, sender, org.Side{Crew: key, Node: me.Name, Says: s.Crew.Org, Read: true}); err != nil {
		return d, me.Name, err.Error(), false
	}

	// The writing crew's file is not on this node (it runs on another): the role is the envelope's node's word.
	if fc == nil {
		return d, me.Name, "", false
	}

	// The writing role is the envelope's node's word: one of its crew's roles, placed there, and checked no further.
	fr, err := (&shift.Shift{Crew: fc}).Role(fromRole)

	switch {
	case err != nil:
		return d, me.Name, fmt.Sprintf("no role %s in crew %s on %s, so none wrote it", fromRole, from.Crew, me.Name), false
	case fc.Spread() && fr.Name == fc.Dispatcher && !slices.Contains(fc.DispatcherNodes(), from.Node):
		return d, me.Name, fmt.Sprintf("crew %s's dispatcher runs on %s, not on %s: a line in its name from %s is refused", from.Crew,
			strings.Join(fc.DispatcherNodes(), ", "), from.Node, from.Node), false
	case fc.Spread() && fr.Name != fc.Dispatcher && !fc.PlacedOn(fr, from.Node):
		return d, me.Name, fmt.Sprintf("%s of crew %s is placed on %s, not on %s: a line in its name from %s is refused", fromRole, from.Crew,
			fc.WhereIs(fr), from.Node, from.Node), false
	}

	return d, me.Name, "", false
}

// orgRevWord is a rev a node holds, as a line says it: none when it holds no declaration.
func orgRevWord(rev int64) string {
	if rev == 0 {
		return "none"
	}

	return fmt.Sprintf("rev %d", rev)
}

// orgLineRefusal is crewLineRefusal for a line from a role of another crew, written under rev of organization name:
// orgLineCheck, then the role it is for. It returns, when the line is taken, the address its reader answers it at:
// <crew>/<role>, with the node in front when the declaration binds the writing crew to more than one; and this node's
// name, where the line was taken. hold says the line waits with its writer rather than being refused.
func orgLineRefusal(s *shift.Shift, key string, from mesh.Address, b mesh.CrewBody, name string, rev int64) (why, answer, here string, hold bool) {
	d, here, why, hold := orgLineCheck(s, key, from, b.FromRole, name, rev)
	if why != "" {
		return why, "", "", hold
	}

	if why := orgRoleHere(s, key, b.ToRole, here); why != "" {
		return why, "", "", false
	}

	// The files it names are read now, as the line is: the wait for their revisions is at delivery (orgLineAdmitted).
	var p mesh.CrewLine
	if err := json.Unmarshal(b.Payload, &p); err != nil {
		return "its payload does not read here: " + err.Error(), "", "", false
	}

	if _, why := orgSpaceRefs(p.Text, name); why != "" {
		return why, "", "", false
	}

	answer = from.Crew + "/" + b.FromRole
	if len(d.Crews[from.Crew].Nodes) > 1 {
		answer = from.Node + "/" + answer
	}

	return "", answer, here, false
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

// orgLineAdmitted is shift.Admitted: a line taken from another crew's role goes only while orgLineCheck still admits it,
// read on the organization and rev on the line's record. What it waits on (hold) keeps it in the queue, with why on its
// record (zmina lines receipts show <envelope> in the receiving crew). Its refusal is kept on the record, so the line stays
// refused, and a rejected receipt tells its writer (reconcileCrewLine). A line of this crew's own roles on other nodes is
// not checked here. Its record is what says where a line came from, kept as long as the line waits
// (reconcileCrewLines): one with no record that reads does not go, whoever wrote it.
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

	d, _, why, hold := orgLineCheck(s, recipient.Crew, origin, t.FromRole, t.Org, t.Rev)
	if why == "" {
		why, hold = orgSpaceWait(t, space.Budget(d))
	}

	switch {
	case hold:
		if t.Held != why {
			t.Held, t.HeldAt = why, s.Now().UTC()
			orgSaveIn(s, store, t, "why it waits")
		}

		return why, true
	case why == "":
		if t.Held != "" {
			t.Held, t.HeldAt = "", time.Time{}
			orgSaveIn(s, store, t, "that it no longer waits")
		}

		return "", false
	}

	why = "refused at delivery: " + why
	t.Refused, t.RefusedAt = why, s.Now().UTC()
	t.Held, t.HeldAt = "", time.Time{}

	if err := store.SaveIn(t); err != nil && s.Warn != nil {
		s.Warn(fmt.Errorf("the refusal of %s was not recorded, so its writer is not told: %w", t.RequestID, err))
	}

	return why, false
}

// orgSaveIn saves the record of a line taken, saying what was not recorded when it does not save.
func orgSaveIn(s *shift.Shift, store message.CrewLineStore, t message.CrewLineIn, what string) {
	if err := store.SaveIn(t); err != nil && s.Warn != nil {
		s.Warn(fmt.Errorf("%s of %s was not recorded: %w", what, t.RequestID, err))
	}
}

// crewLineDest is where a sent line went, as its writer is told: the role on its node, or another crew's role.
func crewLineDest(t message.CrewLineOut) string {
	return crewLineTarget(t) + " on " + mustAddr(t.To).Node
}

// The files of the shared space a line between crews names: space:<org>@<rev>:<path> in its text (space.ParseRefs). Its
// writer's node makes each whole on the revision its own copy has and sends the line only when the file is there at it
// (orgSpaceText); the node it goes to takes it, and its role gets it once that node's copy has every revision it names
// (orgSpaceWait). Read, like the rest of the rule, on the line's own record: the organization its file is of is the
// line's, and the revisions are those on the text it carries.

// sayNames says, for each file of the space a line names, that it waits on its node for the revision named.
func (a *app) sayNames(x *acrossLine) {
	for _, r := range x.space {
		fmt.Fprintf(a.out, "it names %s: on %s it goes to %s once that node's copy of the space has revision %s\n", r, x.node,
			x.rec.ToRole, shortID(r.Rev))
	}
}

// orgSpaceText is text as a line written under organization name carries it: each file of the space it names made whole on
// this node's copy — a revision the copy has, named whole or by a prefix of it, at which the path is a file. It returns
// the text with every revision whole, and the references.
func orgSpaceText(name, text string) (string, []space.Ref, error) {
	refs, err := space.ParseRefs(text)
	if err != nil || len(refs) == 0 {
		return text, nil, err
	}

	sp := space.Open(orgStore().Dir, name)

	out := make([]space.Ref, 0, len(refs))
	for _, r := range refs {
		if r.Org != name {
			return "", nil, fmt.Errorf("it names %s, a file of organization %s's space, and the line is written under organization "+
				"%s: a line names files of its own organization's space only", r, r.Org, name)
		}

		rev, at, err := sp.Find(r.Rev, r.Path)
		if err != nil {
			return "", nil, fmt.Errorf("it names %s: %w (zmina org space log %s shows the revisions this node's copy has; zmina org space "+
				"refresh brings new ones)", r, err, r.Path)
		}

		if !at {
			return "", nil, fmt.Errorf("it names %s: there is no file %s at revision %s (zmina org space log %s)", r, r.Path,
				shortID(rev.Rev), r.Path)
		}

		whole := space.Ref{Org: r.Org, Rev: rev.Rev, Path: r.Path}
		text = strings.ReplaceAll(text, r.String(), whole.String())
		out = append(out, whole)
	}

	return text, out, nil
}

// orgSpaceRefs are the files of the space the text of a line written under organization name names; or why it is not
// handed over or taken: a reference that does not read, a file of another organization's space, a revision not whole.
func orgSpaceRefs(text, name string) ([]space.Ref, string) {
	refs, err := space.ParseRefs(text)
	if err != nil {
		return nil, "it names a file of the shared space that does not read: " + err.Error()
	}

	for _, r := range refs {
		switch {
		case r.Org != name:
			return nil, fmt.Sprintf("it names %s, a file of organization %s's space, and was written under organization %s: "+
				"one organization's line names nothing of another's", r, r.Org, name)
		case !r.Full():
			return nil, fmt.Sprintf("it names %s by a prefix of its revision, which its writer's node makes whole: it was not "+
				"sent by zmina send", r)
		}
	}

	return refs, ""
}

// orgSpaceNames are the files of the space a line taken names, as its record keeps them; the take checked them
// (orgLineRefusal).
func orgSpaceNames(p mesh.CrewLine) []string {
	refs, _ := orgSpaceRefs(p.Text, p.Org)

	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.String())
	}

	return out
}

// orgSpaceWait is the wait for the files the record of a line taken names: why it waits (hold) while this node does not
// keep the content of one as it was at the revision named (space.Org.Pin: from the copy's view, or read from home by the
// next refresh once the copy has the revision, either once the space has room for it within budget), or its copy cannot
// be read; why it is refused when a name on the record is
// not a whole revision of the record's organization, or names no file at that revision. "" when every one is kept.
func orgSpaceWait(t message.CrewLineIn, budget int64) (string, bool) {
	for _, name := range t.Space {
		refs, why := orgSpaceRefs(name, t.Org)

		switch {
		case why != "":
			return "its record " + why, false
		case len(refs) != 1 || refs[0].String() != name:
			return fmt.Sprintf("its record names %q, which is no file of the shared space at a revision", name), false
		}

		r := refs[0]
		sp := space.Open(orgStore().Dir, r.Org)

		kept, err := sp.Pin(r, budget)
		if errors.Is(err, space.ErrNoFile) {
			return fmt.Sprintf("it names %s, and this node's copy of organization %s's space has no file %s at revision %s",
				r, r.Org, r.Path, shortID(r.Rev)), false
		}

		if err != nil {
			return fmt.Sprintf("it names %s, and this node's copy of organization %s's space does not read, so whether it has "+
				"that file at revision %s is not known: %v", r, r.Org, shortID(r.Rev), err), true
		}

		if kept {
			continue
		}

		if held, _, _ := sp.Holds(r.Rev); !held {
			return fmt.Sprintf("it names %s, and this node's copy of organization %s's space does not have revision %s yet: it "+
				"waits until a refresh brings it (the beat refreshes the copy; zmina org space refresh does it now, zmina org space "+
				"status says where the copy is)", r, r.Org, shortID(r.Rev)), true
		}

		if why := sp.Waits(r); why != "" {
			return fmt.Sprintf("it names %s: this node's copy of organization %s's space has revision %s, and does not keep "+
				"%s as it was at it: %s", r, r.Org, shortID(r.Rev), r.Path, why), true
		}

		return fmt.Sprintf("it names %s: this node's copy of organization %s's space has revision %s, and not yet %s as it "+
			"was at it (a later revision changed or removed it): it waits until a refresh reads it from home (the beat "+
			"refreshes the copy; zmina org space refresh does it now)", r, r.Org, shortID(r.Rev), r.Path), true
	}

	return "", false
}
