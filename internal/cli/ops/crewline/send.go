// Package crewline addresses and queues requests between roles, crews and nodes.
package crewline

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/shift"
)

// AcrossOf checks a line or a task (what: "a line to it", "a task for it") from the calling role to role's copy on node
// (role@node; "" for the node its bare name means, as the crew file places it on another node) may go. nil, nil when it is
// not one that crosses (a crew that is not spread, or that this machine runs nothing of, the dispatcher, a role the file
// does not have, a node that does not run it): the caller refuses it as before.
func AcrossOf(crewKey string, s *shift.Shift, role, node, what string) (*AcrossFrom, error) {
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
			mesh.Address{Node: node, Crew: crewKey}, role)
	}

	return AcrossFromHere(crewKey, s, node, role+" is placed on "+node, what)
}

// AcrossFromHere is where a typed body to node goes from: the calling role, which has to be a role of this crew placed here, and
// this crew registered here under its name. head opens a refusal ("analyst is placed on beta").
func AcrossFromHere(crewKey string, s *shift.Shift, node, head, what string) (*AcrossFrom, error) {
	// Only a role writes to a role: the receiver checks the role it is written by is placed on this node.
	from := s.By

	fr, err := s.Role(from)
	if err != nil || !s.Crew.PlacedHere(fr) {
		return nil, fmt.Errorf("%s: %s goes from a role of this crew placed here, as itself ($ZMINA_ROLE), "+
			"and %q is none; the owner talks to it through zmina attach there", head, what, from)
	}

	// The receipts and the answer come back to the crew the address names: that has to be this crew file, registered here
	// under that name, never a name taken from the file's own name or another crew's.
	key := crewKey
	if reg, err := localnode.LocalCrew(key); err != nil || !SameFile(reg.Path, s.Crew.Path) {
		return nil, fmt.Errorf("%s: %s goes from a crew registered on this node, and %s is not one "+
			"(its answer and receipts come back to the crew of that name here); register it as ~/.zmina/<name>/crew.yaml",
			head, what, s.Crew.Path)
	}

	me, err := localnode.Open()
	if err != nil {
		return nil, err
	}

	return &AcrossFrom{Me: me, Node: node, Key: key, From: from}, nil
}

// QueueAcross writes a typed body of kind with payload from x's role to role, keeps its record (head and about are what
// the record shows of it), then queues its envelope: the record first, so its receipts have one to land on.
func QueueAcross(s *shift.Shift, x *AcrossFrom, role, kind string, payload any, head, about string) (*peercli.AcrossLine, error) {
	me := x.Me
	to := mesh.Address{Node: x.Node, Crew: x.Key}
	now := s.Now()

	rid, err := mesh.NewRequestID(me.Name, now)
	if err != nil {
		return nil, err
	}

	b, err := mesh.NewCrewBody(kind, rid, x.From, role, "", payload)
	if err != nil {
		return nil, err
	}

	b.Roam = RoamOf(s.Crew, role)

	e, err := me.NewCrewEnvelope(x.Key, to, b, now)
	if err != nil {
		return nil, err
	}

	if peer := peercli.PeerOf(me, x.Node); len(e.Body) > peer.Takes() {
		return nil, fmt.Errorf("%d bytes: %s takes at most %d%s", len(e.Body), x.Node, peer.Takes(), peercli.OlderPeer(peer))
	}

	rec := message.CrewLineOut{RequestID: rid, Envelope: e.ID, From: mesh.Address{Node: me.Name, Crew: x.Key}.String(),
		FromRole: x.From, To: to.String(), ToRole: role, Task: about, Head: cli.TellHead(head), Sent: now.UTC()}
	if kind != mesh.KindCrewLine {
		rec.Kind = kind
	}

	store := CrewLineStore(s.Crew)
	if err := store.PruneOut(now, message.CrewLineKeep); err != nil {
		return nil, err
	}

	if err := store.SaveOut(rec); err != nil {
		return nil, err
	}

	if err := me.Queue(e); err != nil {
		return nil, err
	}

	return &peercli.AcrossLine{Me: me, Env: e, Rec: rec, Node: x.Node}, nil
}

// SameFile reports whether two paths name one file: the same path, or the same file through a link.
func SameFile(x, y string) bool {
	if cli.SamePath(x, y) {
		return true
	}

	fx, err1 := os.Stat(x)
	fy, err2 := os.Stat(y)

	return err1 == nil && err2 == nil && os.SameFile(fx, fy)
}

// RoamOf is the holder record of role that goes on a body for it, nil when the role does not roam: the receiver takes it
// when it is later than its own.
func RoamOf(c *crew.Crew, role string) *mesh.RoamHolder {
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

// CrewLineStore is where the crew keeps the lines that cross to other crews.
func CrewLineStore(c *crew.Crew) message.CrewLineStore {
	return message.CrewLineStore{Dir: filepath.Join(c.StateDir(), "crewlines")}
}

// AcrossFrom is where a line or a task request to a role on another node goes from: this node, the role's node, the
// crew's name (here and there alike) and the calling role.
type AcrossFrom struct {
	Me              *mesh.Node
	Node, Key, From string
}
