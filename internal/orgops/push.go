package orgops

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
)

// V1Refusal is why a push of a declaration to the peer is not even tried, "" when its last session said org_v1: a zmina from
// before org push does not know the op, so the owner's node never sends it one.
func V1Refusal(p mesh.Peer) string {
	switch {
	case p.Cert == nil || p.OK.IsZero():
		return fmt.Sprintf("%s: no session with it yet, so it has not said org_v1: zmina node sync first", p.Name)
	case !p.OrgV1:
		return fmt.Sprintf("%s did not say org_v1 in its last session: a zmina from before org push, or no session since this one "+
			"was installed: update it, then zmina node sync", p.Name)
	}

	return ""
}

// OnlyOrg is the one organization this node holds a declaration of, for a push that names none.
func OnlyOrg(store org.Store) (string, error) {
	names, err := store.Names()
	if err != nil {
		return "", err
	}

	switch len(names) {
	case 0:
		return "", errors.New("this node holds no organization's declaration: zmina org set declares one")
	case 1:
		return names[0], nil
	}

	return "", fmt.Errorf("this node holds the declarations of %s: say which with --org", strings.Join(names, ", "))
}

// PushTargets are the nodes a push that names none goes to: every node of the declaration's crews but this one, every node this
// one sent it to before, and every peer that told it holds a lower rev (the node of a crew a newer rev dropped, which must hear of
// the drop).
func PushTargets(d org.Declaration, here string, book []mesh.Peer, sent map[string]org.Sent) []string {
	var out []string

	add := func(n string) {
		if n != here && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}

	for _, n := range d.Nodes() {
		add(n)
	}

	for _, n := range slices.Sorted(maps.Keys(sent)) {
		add(n)
	}

	for _, p := range book {
		if rev := p.RevOf(d.Name); rev > 0 && rev < d.Rev {
			add(p.Name)
		}
	}

	return out
}

// KeepOrg puts a pushed declaration in store: it must read, name this organization and be the owner's, and its rev must be above
// the one held (Store.Put). A rev not above is an answer, not an error: the same declaration again is "same", another "held", and
// nothing is written.
func KeepOrg(store org.Store, owner ed25519.PublicKey, name string, payload []byte) (mesh.OrgPutResult, org.Declaration, error) {
	d, err := org.Decode(payload)
	if err != nil {
		return mesh.OrgPutResult{}, d, err
	}

	if d.Name != name {
		return mesh.OrgPutResult{}, d, fmt.Errorf("the declaration is of organization %s, not %s", d.Name, name)
	}

	was, err := store.Put(d, owner)

	var re *org.RevError
	if errors.As(err, &re) {
		held, lerr := store.Load(name, owner)
		if lerr != nil {
			return mesh.OrgPutResult{}, d, lerr
		}

		if held.Rev == d.Rev && slices.Equal(held.Message(), d.Message()) {
			return mesh.OrgPutResult{Status: mesh.OrgPutSame, Rev: held.Rev, Line: "already this declaration"}, d, nil
		}

		return mesh.OrgPutResult{Status: mesh.OrgPutHeld, Rev: held.Rev, Line: re.Error()}, d, nil
	}

	if err != nil {
		return mesh.OrgPutResult{}, d, err
	}

	return mesh.OrgPutResult{Status: mesh.OrgPutDone, Rev: d.Rev, Was: was, Line: "declaration kept"}, d, nil
}

// HeldRevs are the declarations store holds that read and owner signed, with their revs.
func HeldRevs(store org.Store, owner ed25519.PublicKey) []mesh.OrgRev {
	names, err := store.Names()
	if err != nil {
		return nil
	}

	var out []mesh.OrgRev

	for _, n := range names {
		if d, err := store.Load(n, owner); err == nil {
			out = append(out, mesh.OrgRev{Name: n, Rev: d.Rev})
		}
	}

	return out
}
