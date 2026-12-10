// Package org is an organization of crews: a thin layer over crews that lets roles of one member crew write roles of
// another. It exists only by the owner's signed declaration, held on each node at ~/.zmina/orgs/<org>/org.json, that
// names its crews, the nodes each runs on and one home node; and only for a crew whose own file says org: <org>. Both,
// or nothing opens.
//
// The package reads, checks and keeps declarations, and says whether a line between two crews is admitted. It knows no
// crew file, no node and no clock: the owner's public key and what each crew file says are given to it.
package org

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Version is the declaration format this zmina reads and writes; a declaration of another is refused.
const Version = 1

// Declaration is the owner's signed word that an organization exists: its crews, the nodes each runs on, and its home.
// Rev only goes up: a node keeps the highest it holds and refuses a lower or equal one. Removing a crew or emptying
// Crews is a new rev, and is how a crew, or the whole organization, is revoked. SpaceMax is the budget of the
// organization's shared space in bytes, 0 for the default; a declaration that sets none is signed as before it existed.
type Declaration struct {
	V        int             `json:"v"`
	Name     string          `json:"name"`
	Rev      int64           `json:"rev"`
	Home     string          `json:"home"`
	Crews    map[string]Crew `json:"crews"`
	SpaceMax int64           `json:"space_max,omitempty"`
	Sig      []byte          `json:"sig"`
}

// MinSpace is the smallest budget a declaration may give its shared space.
const MinSpace = 64 << 20

// Crew is one member crew: the nodes it runs on. A crew on one machine lists its one node.
type Crew struct {
	Nodes []string `json:"nodes"`
}

// nameRe is an organization's, a crew's or a node's name: it goes into addresses and file names. It is the mesh's.
var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// ValidName reports whether s can name an organization, a crew or a node.
func ValidName(s string) bool { return nameRe.MatchString(s) }

// Message is what the owner signs: every field but the signature, crews and their nodes in sorted order, so the same
// declaration is the same bytes however its file lists them.
func (d Declaration) Message() []byte {
	var b strings.Builder

	fmt.Fprintf(&b, "zmina-org\x00%d\x00%q\x00%d\x00%q", d.V, d.Name, d.Rev, d.Home)

	for _, c := range d.CrewNames() {
		nodes := slices.Clone(d.Crews[c].Nodes)
		sort.Strings(nodes)

		fmt.Fprintf(&b, "\x00%q\x00%d", c, len(nodes))

		for _, n := range nodes {
			fmt.Fprintf(&b, "\x00%q", n)
		}
	}

	// After the crews, and only when set: a declaration without it is the bytes it was before the field existed, so its
	// signature still holds.
	if d.SpaceMax != 0 {
		fmt.Fprintf(&b, "\x00space_max\x00%d", d.SpaceMax)
	}

	return []byte(b.String())
}

// CrewNames are the member crews, sorted.
func (d Declaration) CrewNames() []string {
	out := make([]string, 0, len(d.Crews))
	for c := range d.Crews {
		out = append(out, c)
	}

	sort.Strings(out)

	return out
}

// Nodes are every node a member crew runs on, sorted, each once.
func (d Declaration) Nodes() []string {
	var out []string

	for _, c := range d.Crews {
		for _, n := range c.Nodes {
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}

	sort.Strings(out)

	return out
}

// Binds reports whether the declaration lists crew as running on node.
func (d Declaration) Binds(crew, node string) bool {
	c, ok := d.Crews[crew]

	return ok && slices.Contains(c.Nodes, node)
}

// Check validates what the declaration states, without its signature.
func (d Declaration) Check() error {
	if d.V != Version {
		return fmt.Errorf("organization declaration v %d: this zmina reads v %d only", d.V, Version)
	}

	if !ValidName(d.Name) {
		return fmt.Errorf("organization name %q: use letters, digits, '.', '_' and '-'", d.Name)
	}

	if d.Rev < 1 {
		return fmt.Errorf("organization %s: rev %d, and a rev starts at 1", d.Name, d.Rev)
	}

	if !ValidName(d.Home) {
		return fmt.Errorf("organization %s: home %q is not a node name", d.Name, d.Home)
	}

	if d.SpaceMax != 0 && d.SpaceMax < MinSpace {
		return fmt.Errorf("organization %s: space_max %d bytes; a shared space has at least %d MiB", d.Name, d.SpaceMax, MinSpace>>20)
	}

	for _, name := range d.CrewNames() {
		if !ValidName(name) {
			return fmt.Errorf("organization %s: crew name %q: use letters, digits, '.', '_' and '-'", d.Name, name)
		}

		nodes := d.Crews[name].Nodes
		if len(nodes) == 0 {
			return fmt.Errorf("organization %s: crew %s lists no node; a crew on one machine lists its one node", d.Name, name)
		}

		for i, n := range nodes {
			if !ValidName(n) {
				return fmt.Errorf("organization %s: crew %s: node %q is not a node name", d.Name, name, n)
			}

			if slices.Contains(nodes[:i], n) {
				return fmt.Errorf("organization %s: crew %s lists node %s twice", d.Name, name, n)
			}
		}
	}

	// The home is a node of the organization; one with no crews left (revoked whole) has none to be.
	if len(d.Crews) > 0 && !slices.Contains(d.Nodes(), d.Home) {
		return fmt.Errorf("organization %s: home %s is not a node of any of its crews (%s)", d.Name, d.Home, strings.Join(d.Nodes(), ", "))
	}

	return nil
}

// Verify checks the declaration and that owner signed it.
func (d Declaration) Verify(owner ed25519.PublicKey) error {
	if err := d.Check(); err != nil {
		return err
	}

	if len(owner) != ed25519.PublicKeySize {
		return errors.New("organization declaration: no owner key to check it against (this machine is not a certified node)")
	}

	if !ed25519.Verify(owner, d.Message(), d.Sig) {
		return fmt.Errorf("organization %s rev %d is not signed by this node's owner", d.Name, d.Rev)
	}

	return nil
}

// Sign signs the declaration with the owner's private key. The owner's node signs through mesh.Node.OwnerSign; this
// is for a caller that holds the key itself.
func (d *Declaration) Sign(owner ed25519.PrivateKey) {
	d.Sig = ed25519.Sign(owner, d.Message())
}

// Decode reads a declaration strictly: anything after the object, or a v this zmina does not read, is refused before
// anything else, and then an unknown field or a missing one is an error. It checks the form, not the signature.
func Decode(raw []byte) (Declaration, error) {
	var probe struct {
		V *int `json:"v"`
	}

	if err := json.Unmarshal(raw, &probe); err != nil {
		return Declaration{}, fmt.Errorf("organization declaration: %w", err)
	}

	if probe.V == nil {
		return Declaration{}, errors.New("organization declaration: no v")
	}

	if *probe.V != Version {
		return Declaration{}, fmt.Errorf("organization declaration v %d: this zmina reads v %d only", *probe.V, Version)
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Declaration{}, fmt.Errorf("organization declaration: %w", err)
	}

	for _, k := range []string{"name", "rev", "home", "crews", "sig"} {
		if _, ok := fields[k]; !ok {
			return Declaration{}, fmt.Errorf("organization declaration: no %s", k)
		}
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()

	var d Declaration
	if err := dec.Decode(&d); err != nil {
		return Declaration{}, fmt.Errorf("organization declaration: %w", err)
	}

	if d.Crews == nil {
		d.Crews = map[string]Crew{}
	}

	if err := d.Check(); err != nil {
		return Declaration{}, err
	}

	return d, nil
}

// Encode is the declaration as its file holds it.
func (d Declaration) Encode() ([]byte, error) {
	if d.Crews == nil {
		d.Crews = map[string]Crew{}
	}

	raw, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, err
	}

	return append(raw, '\n'), nil
}

// Describe is the declaration in one line for people: its rev, home and crews with their nodes.
func (d Declaration) Describe() string {
	if len(d.Crews) == 0 {
		return fmt.Sprintf("organization %s rev %d: no crews (revoked); home %s", d.Name, d.Rev, d.Home)
	}

	crews := make([]string, 0, len(d.Crews))
	for _, c := range d.CrewNames() {
		crews = append(crews, c+" on "+strings.Join(d.Crews[c].Nodes, ", "))
	}

	out := fmt.Sprintf("organization %s rev %d: home %s; %s", d.Name, d.Rev, d.Home, strings.Join(crews, "; "))
	if d.SpaceMax != 0 {
		out += fmt.Sprintf("; shared space %d MiB", d.SpaceMax>>20)
	}

	return out
}

// SameDeclaration reports whether next declares what held does, its rev and signature aside.
func SameDeclaration(held, next Declaration) bool {
	next.Rev, next.Sig = held.Rev, held.Sig

	return slices.Equal(held.Message(), next.Message())
}
