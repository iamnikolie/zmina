// Package crewname resolves organization, crew and role names against a snapshot of the local node.
package crewname

import (
	"fmt"
	"slices"

	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/orgops"
)

// OrgAt is organization name as this node reads it: its declaration (nil for a lone crew, an organization of one), its
// member crews' places, where each is read, and this node (nil when this machine is no node).
type OrgAt struct {
	Name   string
	Decl   *org.Declaration
	Places []orgops.Place
	Me     *mesh.Node
}

func OpenOrg(name string) (OrgAt, error) {
	n := Index{}
	paths := n.Read()

	members, ok := n.OrgMembers()[name]
	if !ok {
		return OrgAt{}, fmt.Errorf("no organization or crew %s on this node (zmina org show)", name)
	}

	o := OrgAt{Name: name}
	if i := slices.IndexFunc(n.Orgs, func(d org.Declaration) bool { return d.Name == name }); i >= 0 {
		o.Decl = &n.Orgs[i]
	}

	o.Me, _ = mesh.Open(localnode.MeshDir())

	here := "here"
	if o.Me != nil {
		here = o.Me.Name
	}

	o.Places = orgops.Places(o.Decl, members, paths, here)

	return o, nil
}

// Labels name each place in a line under a table: the crew's short, and the node when the crew has several places.
func (o OrgAt) Labels() []string {
	rows := map[string]int{}

	for _, p := range o.Places {
		rows[p.Crew]++
	}

	out := make([]string, len(o.Places))

	for i, p := range o.Places {
		out[i] = ShortOf(o.Name, p.Crew)
		if rows[p.Crew] > 1 {
			out[i] += " on " + p.Node
		}
	}

	return out
}
