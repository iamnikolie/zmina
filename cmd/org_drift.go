package cmd

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
)

// orgDriftNotes says whether the nodes that should hold organization name's declaration hold the rev this node holds, from what each
// peer told under org_v1 in its last session with this node: every node of its crews, and every other peer that tells a rev of it (the
// node of a crew a newer rev dropped). held is this node's declaration, nil when it holds none that counts (why: heldErr).
func orgDriftNotes(name, here string, held *org.Declaration, heldErr error, peers []mesh.Peer) []placementNote {
	var out []placementNote

	add := func(level, format string, args ...any) {
		out = append(out, placementNote{Level: level, Text: fmt.Sprintf(format, args...)})
	}

	if held == nil {
		// Without a declaration here there is no rev to hold the others to: what they tell is said, so that the owner sees this node
		// is the one behind.
		var tells []string

		for _, p := range peers {
			if rev := p.RevOf(name); rev > 0 {
				tells = append(tells, fmt.Sprintf("%s rev %d", p.Name, rev))
			}
		}

		why := "this node holds no declaration of it"
		if heldErr != nil && !errors.Is(heldErr, os.ErrNotExist) {
			why = "the declaration here does not count: " + heldErr.Error()
		}

		if len(tells) > 0 {
			add("warn", "%s; %s: zmina org push %s --org %s on the owner's node", why, strings.Join(tells, ", "), here, name)
		}

		return out
	}

	nodes := held.Nodes()

	var same, behind []string

	for _, n := range nodes {
		if n == here {
			continue
		}

		i := slices.IndexFunc(peers, func(p mesh.Peer) bool { return p.Name == n })

		switch {
		case i < 0 || peers[i].Cert == nil || peers[i].OK.IsZero():
			add("warn", "no word from %s: this node has not met it, so it cannot tell which rev of %s it holds (zmina node ls; zmina node sync)", n, name)
		case !peers[i].OrgV1:
			add("warn", "%s does not say org_v1: a zmina from before org push, which holds no declaration; update it, then zmina org push %s --org %s",
				n, n, name)
		default:
			switch rev := peers[i].RevOf(name); {
			case rev == held.Rev:
				same = append(same, n)
			case rev == 0:
				add("warn", "%s holds no declaration of %s, and nothing of it opens there: zmina org push %s --org %s on the owner's node", n, name, n, name)
			case rev < held.Rev:
				behind = append(behind, fmt.Sprintf("%s (rev %d)", n, rev))
			default:
				add("warn", "%s holds %s rev %d, above rev %d here: this node is behind; zmina org push %s --org %s on the owner's node", n, name, rev,
					held.Rev, here, name)
			}
		}
	}

	// A peer that runs none of its crews and tells an older rev holds what a newer rev took away: it is sent the drop too.
	for _, p := range peers {
		if p.Name == here || slices.Contains(nodes, p.Name) || !p.OrgV1 {
			continue
		}

		if rev := p.RevOf(name); rev > 0 && rev < held.Rev {
			behind = append(behind, fmt.Sprintf("%s (rev %d, runs none of its crews now)", p.Name, rev))
		}
	}

	if len(same) > 0 {
		add("ok", "rev %d, in sync with %s", held.Rev, strings.Join(same, ", "))
	}

	if len(behind) > 0 {
		add("warn", "rev %d here; behind: %s: zmina org push --org %s on the owner's node sends it to each", held.Rev, strings.Join(behind, ", "), name)
	}

	return out
}

// orgDriftNames are the organizations whose drift this node says: the ones it holds a declaration of and the ones a crew file here
// names, sorted.
func orgDriftNames() []string {
	names, _ := orgStore().Names()

	for _, c := range uiCrews("") {
		if says := crewFileOrg(c.Path); says != "" && org.ValidName(says) && !slices.Contains(names, says) {
			names = append(names, says)
		}
	}

	slices.Sort(names)

	return names
}

// orgDriftOf is orgDriftNotes for the organization as this node holds it.
func orgDriftOf(name, here string, owner ed25519.PublicKey, peers []mesh.Peer) []placementNote {
	d, err := orgStore().Load(name, owner)
	if err != nil {
		return orgDriftNotes(name, here, nil, err, peers)
	}

	return orgDriftNotes(name, here, &d, nil, peers)
}

// nodeLsOrgs are the lines zmina node ls adds for each organization this node holds or a crew here names.
func nodeLsOrgs(here string, owner ed25519.PublicKey, peers []mesh.Peer) []string {
	var out []string

	for _, name := range orgDriftNames() {
		for _, n := range orgDriftOf(name, here, owner, peers) {
			out = append(out, fmt.Sprintf("  org %s: %s", name, n.Text))
		}
	}

	return out
}

// checkOrgDrift is doctor's look at the organizations of this crew: the one its file names and each one this node holds a
// declaration of that lists it, and whether the nodes that should hold that declaration hold this node's rev.
func checkOrgDrift(c *crew.Crew, key string, add func(name, level, format string, args ...any)) {
	me, err := openNode()
	if err != nil {
		return
	}

	store := orgStore()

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
		for _, n := range orgDriftOf(name, me.Name, me.Owner, peers) {
			add("org", n.Level, "%s: %s", name, n.Text)
		}
	}
}
