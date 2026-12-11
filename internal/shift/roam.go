package shift

import (
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/tmux"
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

// TakeHolder makes h the roaming role's record, for a hop: the target's receipt names the record its take made (this node's
// record at the source, which the receipt answers; its own at the target). A record above this node's is written; the same
// record again is no change (a hop's end made again); anything else is refused, the record left as it is: an epoch below this
// node's, or another holder at the same epoch, is not this hop's.
func (s *Shift) TakeHolder(role string, h crew.Holder) error {
	r, err := s.Role(role)
	if err != nil {
		return err
	}

	switch {
	case !s.Crew.Roams(r):
		return fmt.Errorf("%s does not roam here (roam: true on a role placed on two nodes or more)", role)
	case crew.CheckHolder(h) != nil:
		return crew.CheckHolder(h)
	case !s.Crew.MayHold(r, h.Node):
		return fmt.Errorf("%s roams over %s, not %s", role, strings.Join(s.Crew.PlacesOf(r), ", "), h.Node)
	}

	cur, err := s.holderNow(r)
	if err != nil {
		return err
	}

	switch {
	case h.Epoch == cur.Epoch && h.Node == cur.Node && h.Hop == cur.Hop:
		s.Crew.SetHolder(r.Name, cur)

		return nil
	case h.Epoch <= cur.Epoch:
		return fmt.Errorf("%s is held by %s at epoch %d here: a record of %s at epoch %d is not later", role, cur.Node, cur.Epoch, h.Node, h.Epoch)
	}

	if err := crew.WriteHolder(s.Crew.Layout(), r.Name, h); err != nil {
		return err
	}

	s.Crew.SetHolder(r.Name, h)
	s.log(r.Name, "roam-holder", "", fmt.Sprintf("%s holds it now (epoch %d, hop %s; was %s at epoch %d)", h.Node, h.Epoch,
		txt.IfEmpty(h.Hop, "none"), txt.IfEmpty(cur.Node, "no node"), cur.Epoch))

	return nil
}

// HopQuiet says whether a roaming role may be put down for a hop now, and if not, what it waits for: a role that is down
// is; one that is up must be idle (its turn over), its input line on screen and empty, no line queued for it, and no check
// of a task it holds running or waiting for its turn. A terminal attached to it does not hold it: the hop was asked by the
// role itself or the owner's hand.
func (s *Shift) HopQuiet(name string) (bool, string) {
	p, err := s.probe(name)
	if err != nil {
		return false, err.Error()
	}

	if p.State == tmux.Absent {
		return true, ""
	}

	now := s.Now()

	switch draft, _, ok, err := s.Tmux.Input(name); {
	case !s.ready(name, now):
		return false, name + " is in a turn"
	case err != nil || !ok:
		return false, name + "'s input line is not on screen"
	case draft != "":
		return false, name + " has a draft in its input line"
	case len(s.State.Role(name).Inbox) > 0:
		return false, fmt.Sprintf("%s has %d queued %s", name, len(s.State.Role(name).Inbox), txt.Plural(len(s.State.Role(name).Inbox), "line", "lines"))
	}

	if check := s.checkRuns(name, s.allHeld(name)); check != "" {
		return false, check
	}

	return true, ""
}

// RoamRule tells a roaming role at its start what it is: one agent over the nodes of its place, each with what the crew file
// says it has, running on this one now, and how it goes to another (zmina seat hop) when the owner says so or when it needs
// what only another has.
func (s *Shift) RoamRule(r *crew.Role) string {
	var places []string

	for _, node := range s.Crew.PlacesOf(r) {
		if has := s.Crew.HasOf(node); has != "" {
			places = append(places, node+" ("+has+")")
		} else {
			places = append(places, node)
		}
	}

	return fmt.Sprintf("[zmina] You roam: one agent over the machines %s, running on one at a time; you are on %s now. When the owner "+
		"tells you to go to another of them (in his words: the laptop, the server), or you need what only another one has, run "+
		"`zmina seat hop <node>`: at the end of this turn your conversation and your tasks go there and you go on there. A path of one "+
		"machine may not be on another.", strings.Join(places, ", "), s.Crew.Here)
}
