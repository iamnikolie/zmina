package localnode

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/pass"
)

// orgLineHold is mesh.Node.OrgHold: a line this node wrote from one of its crews to another crew's role waits in the
// outbox, whether it goes to a peer or to a crew on this node, unless the rule reads it on: its own organization and rev
// can be read on here (orgops.LineWait, toward its destination node), and its writing crew is registered here, its file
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

	if _, wait := orgops.LineWait(me, p.Org, p.Rev, to.Node); wait != "" {
		return wait
	}

	// Its writer made every file it names whole before it went; one that is not is not handed over on a guess.
	if _, why := orgops.SpaceRefs(p.Text, p.Org); why != "" {
		return why
	}

	return orgWriterHere(from.Crew, p.Org)
}

// orgWriterHere is the writing crew's side of the rule on the node it wrote on: crew key is registered here, its file
// loads, and it still says org: name, the organization the line was written under. Else why the line waits.
func orgWriterHere(key, name string) string {
	reg, err := LocalCrew(key)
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

// heldOrgRevs are the organizations this node holds a declaration of that reads and that owner signed, with their revs: what it tells
// its peers under org_v1. A declaration that does not count is not told.
func heldOrgRevs(owner ed25519.PublicKey) []mesh.OrgRev {
	return orgops.HeldRevs(OrgStore(), owner)
}

// DispatchStandOf is how crew c, named key, stands in its organization's dispatch on this node now: its declaration as this
// node holds it, and what this node's own mesh says of home (its last session with it, whether home takes a batch, the
// oldest batch for home still queued here). A crew in no organization, a machine with no node and an organization this node
// holds no declaration of are a dispatcher of its own; anything else that cannot be read now is a stand not known
// (pass.ModeUnknown), on which nothing changes.
func DispatchStandOf(c *crew.Crew, key string, now time.Time) pass.Stand {
	if c == nil || c.Org == "" || len(c.Nodes) < 2 || !c.Runs() {
		return pass.Stand{}
	}

	if r := c.Roles[c.Dispatcher]; r == nil || !r.IsPass() {
		return pass.Stand{}
	}

	me, err := Open()
	if errors.Is(err, mesh.ErrNoNode) {
		return pass.Stand{}
	} else if err != nil {
		return pass.Unknown(err)
	}

	d, err := OrgStore().Load(c.Org, me.Owner)
	if errors.Is(err, org.ErrNone) {
		return pass.Stand{}
	} else if err != nil {
		return pass.Unknown(err)
	}

	ps, err := me.Peers()
	if err != nil {
		return pass.Unknown(err)
	}

	var seen pass.Seen

	for _, p := range ps {
		if p.Name == d.Home {
			// A session with home itself, either way: a relay that took a batch for home is no proof home has it.
			seen.Reached, seen.Takes = p.OK, p.OrgDispatch
		}
	}

	out, err := me.Outbox()
	if err != nil {
		return pass.Unknown(err)
	}

	to := mesh.Address{Node: d.Home, Crew: key}.String()

	for _, e := range out {
		if e.To == to && strings.HasPrefix(e.ID, me.Name+"-dsp-") {
			if at := e.SentAt(); !at.IsZero() && (seen.Waiting.IsZero() || at.Before(seen.Waiting)) {
				seen.Waiting = at
			}
		}
	}

	return pass.StandOf(c, key, &d, seen, now)
}
