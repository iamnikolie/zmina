package localnode

import (
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/usage"
)

// Open is this machine's node, telling its peers how its crews stand in every hello.
func Open() (*mesh.Node, error) {
	n, err := mesh.Open(MeshDir())
	if err != nil {
		return nil, err
	}

	n.Health = CrewHealth
	n.Orgs = func() []mesh.OrgRev { return heldOrgRevs(n.Owner) }
	n.OrgHold = func(e mesh.Envelope) string { return orgLineHold(n, e) }

	return n, nil
}

// CrewHealth is how every crew of this node stands, from its crew file and state; a crew that does not read is left
// out, which says nothing about it.
func CrewHealth() []mesh.CrewHealth {
	out := []mesh.CrewHealth{}

	for _, c := range LocalCrews("") {
		if h, ok := HealthOf(c); ok {
			out = append(out, h)
		}
	}

	return out
}

func HealthOf(c usage.Crew) (mesh.CrewHealth, bool) {
	// The crew file alone: what a peer is told is of the file every node holds, never of this node's temporary roles.
	cr, err := crew.LoadFile(c.Path)
	if err != nil {
		return mesh.CrewHealth{}, false
	}

	st, err := shift.Read(cr.StateDir())
	if err != nil {
		return mesh.CrewHealth{}, false
	}

	now := time.Now()
	h := mesh.CrewHealth{Crew: c.Key, TickAge: -1, Retired: cr.IsRetired(), MovedTo: cr.MovedTo}

	if !st.LastTick.IsZero() {
		h.TickAge = max(int64(now.Sub(st.LastTick).Seconds()), 0)
	}

	if !st.Stopped.IsZero() {
		h.Stopped = max(int64(now.Sub(st.Stopped).Seconds()), 1)
	}

	// Only a crew whose file declares nodes: tells its file's sum and the roles it has up: for any other crew the hello is
	// what it always was. The file is one for every node there, so a peer's sum that differs is drift, and a role up on two
	// nodes is the split brain placement exists to prevent.
	if cr.Spread() {
		h.Sum = cr.Sum()

		for _, name := range cr.Names() {
			if rs := st.Roles[name]; name != cr.Dispatcher && rs != nil && rs.Up {
				h.Held = append(h.Held, name)
			}
		}

		// The holder records of its roaming roles, so a peer that missed a hop takes the later one. A crew with no roaming
		// role tells none, and its hello is what it was.
		for _, name := range cr.Roaming() {
			if hr := cr.HolderOf(cr.Roles[name]); hr.Node != "" {
				h.Roam = append(h.Roam, mesh.RoamHolder{Role: name, Holder: hr.Node, Epoch: hr.Epoch, Hop: hr.Hop})
			}
		}
	}

	return h, true
}
