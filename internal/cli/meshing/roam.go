package meshing

import (
	"errors"
	"fmt"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
)

// roamBeat takes, once a beat after the mesh sync, the later holder records of this crew's roaming roles that its peers
// told in their hellos (roam: true; crew/roam.go). Only a node the crew file lists is heard, for a role that roams here, and
// only an epoch above this node's is taken (shift's AdoptHolder). A crew with no roaming role reads nothing and takes no lock.
func (a *area) roamBeat() {
	c, err := crew.Load(a.CrewPath())
	if err != nil || len(c.Roaming()) == 0 || !c.Runs() {
		return
	}

	me, err := mesh.Open(localnode.MeshDir())
	if err != nil {
		return
	}

	book, _ := me.Peers()
	told := heardRoam(c, a.CrewKey(), book)

	if len(told) == 0 {
		return
	}

	var lines []string

	err = a.WithState(func(s *shift.Shift) error {
		for _, t := range told {
			took, err := s.AdoptHolder(t.Role, t.From, crew.Holder{Node: t.Holder, Epoch: t.Epoch, Hop: t.Hop})
			if err != nil {
				return err
			}

			if took {
				lines = append(lines, fmt.Sprintf("roam: %s is held by %s now (epoch %d), as %s told", t.Role, t.Holder, t.Epoch, t.From))
			}
		}

		return nil
	})
	if err != nil && !errors.Is(err, shift.ErrStateFuture) {
		lines = append(lines, "roam: "+err.Error())
	}

	a.PrintTick(lines)
}

// toldRoam is a holder record a peer told, and which peer.
type toldRoam struct {
	mesh.RoamHolder

	From string
}

// heardRoam are the holder records the nodes of c's file told of the crew called key, for its roaming roles, each above the
// epoch this node holds: what roamBeat would take. A peer the file does not list is another crew's, and is not heard.
func heardRoam(c *crew.Crew, key string, book []mesh.Peer) []toldRoam {
	var out []toldRoam

	for _, p := range book {
		if !c.HasNode(p.Name) || p.Name == c.Here {
			continue
		}

		for _, h := range p.Crews {
			if h.Crew != key {
				continue
			}

			for _, r := range h.Roam {
				if role := c.Roles[r.Role]; c.Roams(role) && r.Epoch > c.HolderOf(role).Epoch {
					out = append(out, toldRoam{RoamHolder: r, From: p.Name})
				}
			}
		}
	}

	return out
}
