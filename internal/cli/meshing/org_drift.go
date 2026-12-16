package meshing

import (
	"crypto/ed25519"
	"fmt"
	"slices"

	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/orgops"
)

// orgDriftNames are the organizations whose drift this node says: the ones it holds a declaration of and the ones a crew file here
// names, sorted.
func orgDriftNames() []string {
	names, _ := localnode.OrgStore().Names()

	for _, c := range localnode.LocalCrews("") {
		if says := localnode.CrewFileOrg(c.Path); says != "" && org.ValidName(says) && !slices.Contains(names, says) {
			names = append(names, says)
		}
	}

	slices.Sort(names)

	return names
}

// nodeLsOrgs are the lines zmina node ls adds for each organization this node holds or a crew here names.
func nodeLsOrgs(here string, owner ed25519.PublicKey, peers []mesh.Peer) []string {
	var out []string

	for _, name := range orgDriftNames() {
		for _, n := range orgops.DriftOf(name, here, owner, peers) {
			out = append(out, fmt.Sprintf("  org %s: %s", name, n.Text))
		}
	}

	return out
}
