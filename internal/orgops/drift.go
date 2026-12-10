package orgops

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
)

// DriftNote is one thing the drift check has to say of an organization: its level (ok or warn) and its text.
type DriftNote struct {
	Level string
	Text  string
}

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

// DriftNotes says whether the nodes that should hold organization name's declaration hold the rev this node holds, from what each
// peer told under org_v1 in its last session with this node and what each answered to a push from this node (sent): every node of
// its crews, and every other node that holds or may hold a rev of it (the node of a crew a newer rev dropped). held is this node's
// declaration, nil when it holds none that counts (why: heldErr).
func DriftNotes(name, here string, held *org.Declaration, heldErr error, peers []mesh.Peer, sent map[string]org.Sent) []DriftNote {
	var out []DriftNote

	add := func(level, format string, args ...any) {
		out = append(out, DriftNote{Level: level, Text: fmt.Sprintf(format, args...)})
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

// DriftOf is DriftNotes for the organization as this node holds it.
func DriftOf(name, here string, owner ed25519.PublicKey, peers []mesh.Peer) []DriftNote {
	store := Store()

	d, err := store.Load(name, owner)
	if err != nil {
		return DriftNotes(name, here, nil, err, peers, nil)
	}

	sent, err := store.Sent(name)
	if err != nil {
		notes := DriftNotes(name, here, &d, nil, peers, nil)

		return append(notes, DriftNote{Level: "warn", Text: fmt.Sprintf("the nodes it was sent to do not read: %v", err)})
	}

	return DriftNotes(name, here, &d, nil, peers, sent)
}
