package orgops

import (
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
)

// OrgCrew reports whether name is a member crew of the organization cr's file names, in the declaration this node holds.
func OrgCrew(me *mesh.Node, cr *crew.Crew, name string) bool {
	if cr.Org == "" {
		return false
	}

	d, err := Store().Load(cr.Org, me.Owner)
	if err != nil {
		return false
	}

	_, ok := d.Crews[name]

	return ok
}
