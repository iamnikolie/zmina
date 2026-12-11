package pass

import (
	"fmt"
	"slices"
	"strings"
)

// Which seats a dispatcher may act on, by where it stands in its organization (Stand). The active one (home) acts on
// any seat of the crew, on one of another node only by what zmina carries there: a line (tell) and a task; a restart
// and a hand-over of a task are that node's own and are refused. A node standing in acts on the seats placed on it
// only: any other step is refused, and left for home. A dispatcher of its own (ModeOwn) is held to nothing new.

// localize is a part home's dispatcher got from another node of the crew (<source>@<node>, Homed) with its node apart.
// Only a role, a watch or another crew's line is: any other source (zmina@beta, owner@beta) stays as it came, and so is
// never one of home's own sources (zmina, the owner) to its orders.
func (r Rules) localize(p Part) Part {
	src, node, ok := strings.Cut(p.Source, "@")
	if !ok || !slices.Contains(r.Nodes, node) {
		return p
	}

	if p.Remote || r.isRole(src) || slices.Contains(r.Watches, src) {
		p.Source, p.Node = src, node
	}

	return p
}

// ownNode says whether node is this one: none named, or this node's name.
func (r Rules) ownNode(node string) bool { return node == "" || node == r.Here }

// roleOf is a seat's role in the crew file: dev for dev, dev#2 and dev@beta.
func roleOf(seat string) string {
	role, _, _ := strings.Cut(seat, "@")
	role, _, _ = strings.Cut(role, "#")

	return role
}

// seat is a role as the pass names its seat: the bare role for this node's copy, role@node for another node's. A bare role
// placed on one other node only is named with that node; one placed on several others stays bare (zmina picks).
func (r Rules) seat(name string) string {
	role, node, ok := strings.Cut(name, "@")
	if ok {
		if node == r.Here {
			return role
		}

		return name
	}

	places := r.Places[roleOf(name)]
	if name == "" || len(places) != 1 || places[0] == r.Here {
		return name
	}

	return name + "@" + places[0]
}

// here says whether a seat is placed on this node. A crew on one node holds every seat; a role placed nowhere the file
// says (the dispatcher) is here.
func (r Rules) here(seat string) bool {
	if r.Places == nil {
		return true
	}

	if _, node, ok := strings.Cut(seat, "@"); ok {
		return node == r.Here
	}

	places := r.Places[roleOf(seat)]

	return len(places) == 0 || slices.Contains(places, r.Here)
}

// knows says whether a seat is one a step may name: a role of the crew, not the dispatcher itself (a line to itself would
// only come back as its next batch). In an organization a copy on another node (role@node) is one when the role is placed
// there; a dispatcher of its own knows the bare roles only, as before.
func knows(o Options, snap Snap, rules Rules, st Stand) func(string) bool {
	return func(seat string) bool {
		role, node, at := strings.Cut(seat, "@")
		if role == "" || role == o.Role || !slices.Contains(snap.Roles, role) {
			return false
		}

		return !at || (st.Mode != ModeOwn && slices.Contains(rules.Places[roleOf(role)], node))
	}
}

// placeRefusal is why a step may not be taken where this node stands, "" when it may; left says the step is home's, to be
// handed to it with the hand-back.
func placeRefusal(st Stand, r Rules, a Action, known func(string) bool) (why string, left bool) {
	seats := []string{subjectOf(a), a.Role}

	switch st.Mode {
	case ModeOwn:
		return "", false
	case ModeHome:
		if a.Op != OpRestart && a.Op != OpReassign {
			return "", false
		}

		for _, s := range seats {
			if s != "" && !r.here(s) {
				return fmt.Sprintf("%s %s: that seat is on another node, and a %s is not carried there yet: tell it, or ask the owner",
					a.Op, s, a.Op), false
			}
		}
	case ModeStandby:
		switch a.Op {
		case OpTell, OpRestart, OpReassign:
			for _, s := range seats {
				if s != "" && !r.here(s) {
					return fmt.Sprintf("%s %s: standing in for home %s, this node acts on its own seats only; left for home",
						a.Op, s, st.Home), true
				}
			}
		case OpTask:
			// A task goes to a seat named here: routes could pick one on another node.
			if !known(a.Role) || !r.here(a.Role) {
				return fmt.Sprintf("task %q: standing in for home %s, a task goes only to a seat of this node named in it; left for home",
					clip(cmp(a.Title, a.Text), 60), st.Home), true
			}
		}
	default:
		// A member, or a stand not known: home acts, and this node takes no step at all.
		if a.Op != OpNone && a.Op != "" {
			return fmt.Sprintf("%s: this node is not home %s and does not stand in for it: it takes no step", a.Op, st.Home), true
		}
	}

	return "", false
}

// prompt is what a run is told of where it stands.
func (st Stand) prompt(r Rules) string {
	switch st.Mode {
	case ModeHome:
		return fmt.Sprintf("\n\n## Where you act\nYou are the one dispatcher of this crew, on its home node %s, for every node it runs on. "+
			"A line another node handed you names its source with that node (dev@beta). Name a seat on another node "+
			"role@node: tell and task reach it there; restart and reassign do not, and are refused for it.\n", st.Home)
	case ModeStandby:
		var mine []string

		for _, role := range r.Roles {
			if places := r.Places[role]; len(places) > 0 && r.here(role) {
				mine = append(mine, role)
			}
		}

		return fmt.Sprintf("\n\n## Where you act\nHome %s does not act on this now (%s): you stand in on %s. Act only on the "+
			"seats placed here (%s). Any step about another seat, and a task with no seat of this node named, is refused and "+
			"left for home.\n", st.Home, cmp(st.Why, "out of reach"), st.Node, strings.Join(mine, ", "))
	}

	return ""
}
