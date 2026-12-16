package cmd

import (
	"crypto/ed25519"
	"fmt"
	"slices"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/orgops"
)

// orgDriftNames are the organizations whose drift this node says: the ones it holds a declaration of and the ones a crew file here
// names, sorted.
func orgDriftNames() []string {
	names, _ := cli.OrgStore().Names()

	for _, c := range cli.LocalCrews("") {
		if says := crewFileOrg(c.Path); says != "" && org.ValidName(says) && !slices.Contains(names, says) {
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

// checkOrgDrift is doctor's look at the organizations of this crew: the one its file names and each one this node holds a
// declaration of that lists it, and whether the nodes that should hold that declaration hold this node's rev.
func checkOrgDrift(c *crew.Crew, key string, add func(name, level, format string, args ...any)) {
	me, err := cli.OpenNode()
	if err != nil {
		return
	}

	store := cli.OrgStore()

	var names []string
	if c.Org != "" && org.ValidName(c.Org) {
		names = append(names, c.Org)
	}

	held, _ := store.Names()
	for _, n := range held {
		if d, err := store.Load(n, me.Owner); err == nil && slices.Contains(d.CrewNames(), key) && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}

	if len(names) == 0 {
		return
	}

	peers, _ := me.Peers()

	for _, name := range names {
		for _, n := range orgops.DriftOf(name, me.Name, me.Owner, peers) {
			add("org", n.Level, "%s: %s", name, n.Text)
		}
	}
}
