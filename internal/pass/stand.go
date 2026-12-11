package pass

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
)

// One dispatcher for an organization. A crew of an organization whose declaration names a home node the crew runs a
// dispatcher on has one active dispatcher, there: each crew its own, on home, by its own crew file's rules (a crew's
// orders, notes, routes, limits and ledger are its own; the organization has no rules of its own to act by). Every other
// node of the crew hands what its dispatcher seat takes to home over the mesh (mesh.KindDispatch) and acts on none of it.
// A node that has not reached home for Takeover, or whose batches home has not taken for as long, stands in: it acts on
// what it holds by the same rules, on the seats placed on it only, and when home answers again it hands back what it did.
// Home acts on a seat placed on another node only by what zmina carries there (a line, a task); a restart or a hand-over
// of a task there is not carried, and is refused.
//
// Home is reached only by a session of this node with it, either way. A session with a relay that carries for home is no
// proof home takes anything: the relay holds what it took, and home may be down for hours. A home this node meets only
// through a relay is not reached, and this node stands in for its own seats (the narrower of the two ways to act).

// Modes of a crew's dispatch on this node.
const (
	// ModeOwn is a dispatcher of its own on its node, as before: a crew in no organization, an organization whose home
	// runs no dispatcher of this crew, a crew on one node, a dispatcher that is no pass, a home that takes no batch (an
	// older zmina: Why is WhyOlder).
	ModeOwn = ""
	// ModeHome is this node is home: its dispatcher is the active one for the crew on every node.
	ModeHome = "home"
	// ModeMember is home is another node, reached within Takeover and taking its batches: what is for dispatch goes there.
	ModeMember = "member"
	// ModeStandby is home was not reached, or took no batch, for Takeover: this node acts on its own seats until it does.
	ModeStandby = "standby"
	// ModeUnknown is a stand that could not be read now (the node, the declaration, the crew file): nothing changes on it.
	// Why says what failed.
	ModeUnknown = "unknown"
)

// Why a stand is what it is, where the mode alone does not say.
const (
	// WhyOlder is a home that did not say org_dispatch in its last session: it takes no batch, and this node dispatches
	// for itself.
	WhyOlder = "older"
	// WhyStuck is a batch for home that waited in this node's outbox past Takeover while home was reached.
	WhyStuck = "stuck"
)

// Takeover is how long a node goes without reaching home before its dispatcher stands in: from its last exchange with
// home that went through, not from one failed send.
const Takeover = 5 * time.Minute

// Stand is how this node stands in its crew's dispatch. Reached is this node's last exchange with home as its own
// address book has it (its own clock); Since, standing in, is when it began, zero when home was never reached. No clock
// of another node is read.
type Stand struct {
	Mode       string
	Node, Home string
	Reached    time.Time
	Since      time.Time
	Why        string
}

// Seen is what this node's own mesh says of home, on its own clock: its last session with home (zero: never), whether home
// said org_dispatch then, and when the oldest batch for home still in this node's outbox was queued (zero: none).
type Seen struct {
	Reached time.Time
	Takes   bool
	Waiting time.Time
}

// StandOf is how a crew stands on this node: key is the crew's name as the declaration lists it, d its organization's
// declaration (nil: none held), seen what this node's mesh says of d's home.
func StandOf(c *crew.Crew, key string, d *org.Declaration, seen Seen, now time.Time) Stand {
	// A crew on fewer than two nodes has no other node to dispatch for: its own, whatever node it lists.
	if c == nil || d == nil || c.Org == "" || d.Name != c.Org || len(c.Nodes) < 2 || !c.Runs() {
		return Stand{}
	}

	if r := c.Roles[c.Dispatcher]; r == nil || !r.IsPass() {
		return Stand{}
	}

	if !d.Binds(key, d.Home) || !slices.Contains(c.DispatcherNodes(), d.Home) {
		return Stand{}
	}

	st := Stand{Node: c.Here, Home: d.Home, Reached: seen.Reached}

	switch {
	case c.Here == d.Home:
		st.Mode = ModeHome
	case seen.Reached.IsZero() || now.Sub(seen.Reached) >= Takeover:
		st.Mode = ModeStandby
		if !seen.Reached.IsZero() {
			st.Since = seen.Reached.Add(Takeover)
		}
	case !seen.Takes:
		st.Mode, st.Why = ModeOwn, WhyOlder
	case !seen.Waiting.IsZero() && now.Sub(seen.Waiting) >= Takeover:
		st.Mode, st.Why, st.Since = ModeStandby, WhyStuck, seen.Waiting.Add(Takeover)
	default:
		st.Mode = ModeMember
	}

	return st
}

// Unknown is a stand that could not be read: why.
func Unknown(why error) Stand { return Stand{Mode: ModeUnknown, Why: why.Error()} }

// Line says which node dispatches now, for zmina ls and the dispatcher's page; "" for a dispatcher of its own as before.
func (s Stand) Line(loc *time.Location) string {
	switch s.Mode {
	case ModeHome, ModeMember:
		return "home " + s.Home
	case ModeStandby:
		switch {
		case s.Why == WhyStuck:
			return fmt.Sprintf("standing in on %s since %s, home %s takes no batch", s.Node, s.Since.In(loc).Format("15:04"), s.Home)
		case s.Since.IsZero():
			return fmt.Sprintf("standing in on %s, home %s never reached", s.Node, s.Home)
		}

		return fmt.Sprintf("standing in on %s since %s, home unreachable", s.Node, s.Since.In(loc).Format("15:04"))
	case ModeUnknown:
		return "not known now (" + s.Why + ")"
	}

	if s.Why == WhyOlder {
		return fmt.Sprintf("its own on %s: home %s runs an older zmina", s.Node, s.Home)
	}

	return ""
}

// Org is the pass's way to its organization's home (cmd: the crew file, the declaration, the node's mesh).
type Org interface {
	// Stand is how the crew stands on this node now.
	Stand() Stand
	// Send queues p for home's dispatcher under key and tries to hand it over now. The same key queued again is the same
	// envelope: home takes it once.
	Send(ctx context.Context, key string, p mesh.Dispatch) error
	// Waits reports whether what was sent under key still waits in this node's outbox.
	Waits(key string) bool
	// Reclaim takes what was sent under key back out of the outbox, so that no later round hands it over: true when it
	// was there, false when it had left (home holds it), an error when that cannot be told now (a sync is under way).
	Reclaim(key string) (bool, error)
	// Refusals are home's refusals of what this node sent it (its rejected receipts) that this node keeps: each with the key
	// among keys it was sent under, "" when none of them.
	Refusals(keys []string) []Refusal
}

// Refusal is home's refusal of a body this node sent: its envelope, the key it went under ("" when not among those asked
// for), and why.
type Refusal struct {
	Env, Key, Why string
	// At is when this node heard it, on its own clock.
	At time.Time
}

func (o *Options) stand() Stand {
	if o.Org == nil {
		return Stand{}
	}

	return o.Org.Stand()
}
