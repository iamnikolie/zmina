package shift

import (
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/txt"
)

// A roaming role (roam: true) runs on one node of its place at a time: the holder its record names (crew/roam.go). These
// read and write that record, always under the crew lock a Shift is built under, the record read again under it: the
// flip a hop makes, and the adoption of a later record a peer of the crew told.

// Holder is the roaming role's holder as the record says now, read again from the file; ok false for a role that does not
// roam here. Before any record it is the first node of the role's place, epoch 0.
func (s *Shift) Holder(role string) (crew.Holder, bool, error) {
	r, err := s.Role(role)
	if err != nil || !s.Crew.Roams(r) {
		return crew.Holder{}, false, err
	}

	h, err := s.holderNow(r)

	return h, err == nil, err
}

// holderNow reads r's record from the file, the first node of its place before there is one.
func (s *Shift) holderNow(r *crew.Role) (crew.Holder, error) {
	h, ok, err := crew.ReadHolder(s.Crew.Layout(), r.Name)
	if err != nil {
		return crew.Holder{}, err
	}

	if !ok {
		h = crew.Holder{Node: s.Crew.FirstHolder(r)}
	}

	return h, nil
}

// FlipHolder makes node the holder of the roaming role: the epoch one above the record's, hop the id of the hop that
// moved it. Refused for a role that does not roam, a node its place does not list, a hop id that is not a plain word, and
// a node that holds it already. The record is written atomically and this crew, as loaded, takes it; the next start of the
// role here follows it.
func (s *Shift) FlipHolder(role, node, hop string) (crew.Holder, error) {
	r, err := s.Role(role)
	if err != nil {
		return crew.Holder{}, err
	}

	if !s.Crew.Roams(r) {
		return crew.Holder{}, fmt.Errorf("%s does not roam (roam: true on a role placed on two nodes or more)", role)
	}

	if !s.Crew.MayHold(r, node) {
		return crew.Holder{}, fmt.Errorf("%s roams over %s, not %s", role, strings.Join(s.Crew.PlacesOf(r), ", "), node)
	}

	cur, err := s.holderNow(r)
	if err != nil {
		return crew.Holder{}, err
	}

	if cur.Node == node {
		return crew.Holder{}, fmt.Errorf("%s is held by %s already (epoch %d)", role, node, cur.Epoch)
	}

	next := crew.Holder{Node: node, Epoch: cur.Epoch + 1, Hop: hop}
	if err := crew.WriteHolder(s.Crew.Layout(), r.Name, next); err != nil {
		return crew.Holder{}, err
	}

	s.Crew.SetHolder(r.Name, next)
	s.log(r.Name, "roam-holder", "", fmt.Sprintf("%s holds it now (epoch %d, hop %s; was %s)", node, next.Epoch, hop, cur.Node))

	return next, nil
}

// AdoptHolder takes a record a peer told (in its hello, or on a line's body) when it is later than this node's: the
// role roams here, from is another node of the crew file, the holder it names is a node of the role's place, and its
// epoch is above this node's. A lower or equal epoch, or one from outside the crew, changes nothing. It reports whether
// the record was taken.
func (s *Shift) AdoptHolder(role, from string, told crew.Holder) (bool, error) {
	r, err := s.Role(role)
	if err != nil || !s.Crew.Roams(r) {
		return false, nil //nolint:nilerr // a role this crew does not have, or that does not roam here, takes nothing
	}

	if from == "" || from == s.Crew.Here || !s.Crew.HasNode(from) || crew.CheckHolder(told) != nil || !s.Crew.MayHold(r, told.Node) {
		return false, nil
	}

	cur, err := s.holderNow(r)
	if err != nil {
		return false, err
	}

	if told.Epoch <= cur.Epoch {
		return false, nil
	}

	if err := crew.WriteHolder(s.Crew.Layout(), r.Name, told); err != nil {
		return false, err
	}

	s.Crew.SetHolder(r.Name, told)
	s.log(r.Name, "roam-holder", "", fmt.Sprintf("%s holds it now (epoch %d, hop %s), as %s told; was %s (epoch %d)", told.Node,
		told.Epoch, txt.IfEmpty(told.Hop, "none"), from, txt.IfEmpty(cur.Node, "no node"), cur.Epoch))

	return true, nil
}
