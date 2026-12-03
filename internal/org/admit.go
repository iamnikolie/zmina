package org

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Side is one end of a line between crews: the crew, the node it runs on, and, when that crew's file is read on this
// node, the org: it says (Read set; Says empty for a file with no org:). The node of a side on another machine is the
// signed envelope's address, never what a body claims.
type Side struct {
	Crew string
	Node string
	Says string
	Read bool
}

func (s Side) String() string { return s.Node + "/" + s.Crew }

// Admit says whether a line from one crew to another is open in the organization org on this node, and why not: d
// is the declaration this node holds for org (loadErr when it holds none, or none that reads and is the owner's).
// Both sides must be members: the declaration lists the crew, binds it to the node it is on, and its own file, where
// it is read here, says org: org. Absent, conflicting or stale evidence opens nothing. Access is not transitive: two
// crews meet only in one declaration both are listed in. Admit runs on the receiving node: the receiving crew's file
// must have been read here (to.Read), and so must a sender's on the same node (from.Node == to.Node); only a sender on
// another node is taken on the node and crew of the signed envelope, its file out of reach. Missing evidence opens nothing.
func Admit(org string, d Declaration, loadErr error, from, to Side) error {
	if !to.Read {
		return fmt.Errorf("crew %s's file was not read on this node: a line to it opens only on the evidence of its own file", to.Crew)
	}

	if from.Node == to.Node && !from.Read {
		return fmt.Errorf("crew %s is on this node (%s) and its file was not read: a sender here opens only on the evidence of its own file",
			from.Crew, from.Node)
	}

	return admitted(org, to.Crew, d, loadErr, from, to)
}

// Reaches is Admit on the sending node: whether a line from one crew to another opens in the organization org, which the
// sender's own file names. The sender's file must have been read here (from.Read), and so must the receiver's when it is on
// the same node; a receiver on another node is taken on the declaration's binding of its node, its file out of reach (the
// receiving node checks its own side where it does). Missing evidence opens nothing.
func Reaches(org string, d Declaration, loadErr error, from, to Side) error {
	if !from.Read {
		return fmt.Errorf("crew %s's file was not read on this node: a line from it opens only on the evidence of its own file", from.Crew)
	}

	if to.Node == from.Node && !to.Read {
		return fmt.Errorf("crew %s is on this node (%s) and its file was not read: a line to it opens only on the evidence of its own file",
			to.Crew, to.Node)
	}

	return admitted(org, from.Crew, d, loadErr, from, to)
}

// admitted is what Admit and Reaches share once the evidence they need was read: org is the organization the crew by's file
// names.
func admitted(org, by string, d Declaration, loadErr error, from, to Side) error {
	if org == "" {
		return fmt.Errorf("%s says no org:, so it is in no organization: nothing opens across crews", by)
	}

	if loadErr != nil {
		if errors.Is(loadErr, os.ErrNotExist) {
			return fmt.Errorf("this node holds no declaration of organization %s: nothing opens until the owner sets one (zmina org set)", org)
		}

		return fmt.Errorf("organization %s opens nothing here: %w", org, loadErr)
	}

	if d.Name != org {
		return fmt.Errorf("the declaration given is of organization %s, not %s: nothing opens", d.Name, org)
	}

	for _, s := range []Side{from, to} {
		if err := Member(d, s); err != nil {
			return err
		}
	}

	return nil
}

// Member says whether one crew on one node stands in the organization d declares, and why not.
func Member(d Declaration, s Side) error {
	if s.Read && s.Says != d.Name {
		if s.Says == "" {
			return fmt.Errorf("crew %s's file says no org:, so it is not in organization %s (rev %d lists it, but both are needed)", s.Crew, d.Name, d.Rev)
		}

		return fmt.Errorf("crew %s's file says org: %s, not %s: one organization's declaration opens nothing for another's crew", s.Crew, s.Says, d.Name)
	}

	c, ok := d.Crews[s.Crew]
	if !ok {
		return fmt.Errorf("organization %s rev %d does not list crew %s (crews: %s)", d.Name, d.Rev, s.Crew, orNone(d.CrewNames()))
	}

	if !d.Binds(s.Crew, s.Node) {
		return fmt.Errorf("organization %s rev %d binds crew %s to %s, not to node %s: a node of the owner that is not bound to the crew does not speak for it",
			d.Name, d.Rev, s.Crew, strings.Join(c.Nodes, ", "), s.Node)
	}

	return nil
}

// Standing is Admit's evidence for one crew of this node: the declaration its own file names, read and checked, and
// whether the crew stands in it here (nil when it does). says is its file's org:, empty for none.
func (s Store) Standing(owner ed25519.PublicKey, crew, node, says string) (Declaration, error) {
	if says == "" {
		return Declaration{}, fmt.Errorf("crew %s's file says no org: key, so it is in no organization", crew)
	}

	d, err := s.Load(says, owner)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Declaration{}, fmt.Errorf("%s says org: %s, but this node holds no declaration of it: nothing opens", crew, says)
		}

		return Declaration{}, err
	}

	return d, Member(d, Side{Crew: crew, Node: node, Says: says, Read: true})
}

func orNone(names []string) string {
	if len(names) == 0 {
		return "none"
	}

	return strings.Join(names, ", ")
}
