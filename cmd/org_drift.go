package cmd

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
)

// knownRev is the rev of organization name a node holds as far as this node knows: what it told under org_v1 in its last session
// (p, nil for a node not met), or what it said in its signed answer to a push from this node when that came later (the hello of a
// push is said before the push writes). unanswered is the rev of a push from this node it has not answered: the node may hold it.
// Only an answer or a hello that tells that rev or a newer one settles it: a push is noted before its own hello, so a hello later
// than the note may be that very one, said before the push wrote. told is false when there is no word of it at all.
func knownRev(name string, p *mesh.Peer, s org.Sent, sentOK bool) (rev, unanswered int64, told bool) {
	if p != nil && p.OrgV1 && !p.OK.IsZero() {
		rev, told = p.RevOf(name), true
	}

	switch {
	case !sentOK:
		return rev, 0, told
	case s.Sending > 0:
		if told && rev >= s.Sending {
			return rev, 0, told
		}
	case told && !s.At.After(p.OK):
		return rev, 0, told
	}

	if s.Rev > rev {
		rev, told = s.Rev, true
	}

	return rev, s.Sending, told
}

// orgDriftNotes says whether the nodes that should hold organization name's declaration hold the rev this node holds, from what each
// peer told under org_v1 in its last session with this node and what each answered to a push from this node (sent): every node of
// its crews, and every other node that holds or may hold a rev of it (the node of a crew a newer rev dropped). held is this node's
// declaration, nil when it holds none that counts (why: heldErr).
func orgDriftNotes(name, here string, held *org.Declaration, heldErr error, peers []mesh.Peer, sent map[string]org.Sent) []placementNote {
	var out []placementNote

	add := func(level, format string, args ...any) {
		out = append(out, placementNote{Level: level, Text: fmt.Sprintf(format, args...)})
	}

	if held == nil {
		// Without a declaration here there is no rev to hold the others to, and nothing of it opens here: said always, with what the
		// peers tell, so that the owner sees which node is behind.
		var tells []string

		for _, p := range peers {
			if rev := p.RevOf(name); rev > 0 {
				tells = append(tells, fmt.Sprintf("%s rev %d", p.Name, rev))
			}
		}

		why := "this node holds no declaration of it, and nothing of it opens here"
		if heldErr != nil && !errors.Is(heldErr, os.ErrNotExist) {
			why = "the declaration here does not count, and nothing of it opens here: " + heldErr.Error()
		}

		if len(tells) > 0 {
			add("warn", "%s; %s: zmina org push %s --org %s on the owner's node", why, strings.Join(tells, ", "), here, name)
		} else {
			add("warn", "%s: zmina org set %s on the owner's node declares it, zmina org push %s --org %s there sends it here", why, name, here,
				name)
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
		s, sentOK := sent[n]

		switch {
		case i < 0 || peers[i].Cert == nil || peers[i].OK.IsZero():
			add("warn", "no word from %s: this node has not met it, so it cannot tell which rev of %s it holds (zmina node ls; zmina node sync)", n, name)
		case !peers[i].OrgV1:
			add("warn", "%s does not say org_v1: a zmina from before org push, which holds no declaration; update it, then zmina org push %s --org %s",
				n, n, name)
		default:
			switch rev, unanswered, _ := knownRev(name, &peers[i], s, sentOK); {
			case unanswered > 0:
				add("warn", "%s did not answer the push of rev %d, so which rev of %s it holds is not known: zmina org push %s --org %s on the owner's node",
					n, unanswered, name, n, name)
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

	// A node that runs none of its crews and holds an older rev, or may hold one (a push to it had no answer), holds what a newer rev
	// took away: it is sent the drop too.
	others := slices.Sorted(maps.Keys(sent))
	for _, p := range peers {
		if !slices.Contains(others, p.Name) {
			others = append(others, p.Name)
		}
	}

	for _, n := range others {
		if n == here || slices.Contains(nodes, n) {
			continue
		}

		var p *mesh.Peer
		if i := slices.IndexFunc(peers, func(p mesh.Peer) bool { return p.Name == n }); i >= 0 {
			p = &peers[i]
		}

		s, sentOK := sent[n]

		switch rev, unanswered, _ := knownRev(name, p, s, sentOK); {
		case unanswered > 0:
			behind = append(behind, fmt.Sprintf("%s (sent rev %d, no answer; runs none of its crews now)", n, unanswered))
		case rev > 0 && rev < held.Rev:
			behind = append(behind, fmt.Sprintf("%s (rev %d, runs none of its crews now)", n, rev))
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
	store := orgStore()

	d, err := store.Load(name, owner)
	if err != nil {
		return orgDriftNotes(name, here, nil, err, peers, nil)
	}

	sent, err := store.Sent(name)
	if err != nil {
		notes := orgDriftNotes(name, here, &d, nil, peers, nil)

		return append(notes, placementNote{Level: "warn", Text: fmt.Sprintf("the nodes it was sent to do not read: %v", err)})
	}

	return orgDriftNotes(name, here, &d, nil, peers, sent)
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
