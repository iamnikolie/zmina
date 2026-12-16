package cmd

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/pass"
	"github.com/iamnikolie/zmina/internal/shift"
)

// One dispatcher for an organization (internal/pass, org.go): a node of an organization's crew that is not home hands what
// its dispatcher seat takes to home's over the mesh (mesh.KindDispatch), and home notes it for its own dispatcher. This
// file is the pass's way to the mesh (passOrg), the stand zmina ls and the dispatcher's page show, and home's taking of
// what a node hands it.

// dispatchStandOf is how crew c, named key, stands in its organization's dispatch on this node now: its declaration as this
// node holds it, and what this node's own mesh says of home (its last session with it, whether home takes a batch, the
// oldest batch for home still queued here). A crew in no organization, a machine with no node and an organization this node
// holds no declaration of are a dispatcher of its own; anything else that cannot be read now is a stand not known
// (pass.ModeUnknown), on which nothing changes.
func dispatchStandOf(c *crew.Crew, key string, now time.Time) pass.Stand {
	if c == nil || c.Org == "" || len(c.Nodes) < 2 || !c.Runs() {
		return pass.Stand{}
	}

	if r := c.Roles[c.Dispatcher]; r == nil || !r.IsPass() {
		return pass.Stand{}
	}

	me, err := cli.OpenNode()
	if errors.Is(err, mesh.ErrNoNode) {
		return pass.Stand{}
	} else if err != nil {
		return pass.Unknown(err)
	}

	d, err := cli.OrgStore().Load(c.Org, me.Owner)
	if errors.Is(err, org.ErrNone) {
		return pass.Stand{}
	} else if err != nil {
		return pass.Unknown(err)
	}

	ps, err := me.Peers()
	if err != nil {
		return pass.Unknown(err)
	}

	var seen pass.Seen

	for _, p := range ps {
		if p.Name == d.Home {
			// A session with home itself, either way: a relay that took a batch for home is no proof home has it.
			seen.Reached, seen.Takes = p.OK, p.OrgDispatch
		}
	}

	out, err := me.Outbox()
	if err != nil {
		return pass.Unknown(err)
	}

	to := mesh.Address{Node: d.Home, Crew: key}.String()

	for _, e := range out {
		if e.To == to && strings.HasPrefix(e.ID, me.Name+"-dsp-") {
			if at := e.SentAt(); !at.IsZero() && (seen.Waiting.IsZero() || at.Before(seen.Waiting)) {
				seen.Waiting = at
			}
		}
	}

	return pass.StandOf(c, key, &d, seen, now)
}

// dispatchLine is the line zmina ls shows of who dispatches the crew now, "" for a dispatcher of its own.
func dispatchLine(c *crew.Crew, key string, now time.Time) string {
	if line := dispatchStandOf(c, key, now).Line(c.Location()); line != "" {
		return "dispatch: " + line
	}

	return ""
}

// passOrg is the pass's way to its organization's home, for the crew a runs for.
type passOrg struct {
	a   *app
	dir string // the pass's state directory
	// last is the last stand read whole: a crew whose last stand was its own dispatcher stays its own when the crew file
	// or the node cannot be read for a moment, as before organizations. Only one that runs the organization's dispatch
	// gets a stand not known.
	last *pass.Stand
}

func (p passOrg) Stand() pass.Stand {
	c, err := p.a.LoadCrew()
	if err != nil {
		return p.unknown(pass.Unknown(err))
	}

	st := dispatchStandOf(c, p.a.CrewKey(), time.Now())
	if st.Mode == pass.ModeUnknown {
		return p.unknown(st)
	}

	if p.last != nil {
		*p.last = st
	}

	return st
}

// unknown is st, a stand not read, as the pass takes it: its own dispatcher when that is what it last was (or it never
// read one).
func (p passOrg) unknown(st pass.Stand) pass.Stand {
	if p.last == nil || p.last.Mode == pass.ModeOwn {
		return pass.Stand{}
	}

	return st
}

// Send queues the body for home under key, then runs a round with home now when no other is under way (the ticker's next
// one carries it otherwise).
func (p passOrg) Send(ctx context.Context, key string, d mesh.Dispatch) error {
	st := p.Stand()
	if st.Mode != pass.ModeMember {
		return fmt.Errorf("home %s takes no batch from this node now", cmp.Or(st.Home, "(none)"))
	}

	c, err := p.a.LoadCrew()
	if err != nil {
		return err
	}

	me, err := cli.OpenNode()
	if err != nil {
		return err
	}

	if _, err := me.QueueDispatch(p.a.CrewKey(), c.Dispatcher, mesh.Address{Node: st.Home, Crew: p.a.CrewKey()}, key, d,
		time.Now()); err != nil {
		return err
	}

	if release, ok := me.TrySync(); ok {
		defer release()

		me.CrewLines = p.a.crewLinesFrom()
		me.OrgLines = true
		me.Sync(ctx, p.a.Transport(), []mesh.Discovery{mesh.Book{Node: me}}, p.a.deliverFrom(), st.Home, cli.PeerTimeout, 0, time.Now)
	}

	return nil
}

func (p passOrg) Waits(key string) bool {
	me, err := cli.OpenNode()
	if err != nil {
		// Not told: what was sent is taken to wait, and is not given up on.
		return true
	}

	return queued(me, mesh.DispatchEnvelopeID(me.Name, p.a.CrewKey(), key))
}

// Reclaim takes the body out of the outbox under the sync lock, so no round of this node hands it over meanwhile.
func (p passOrg) Reclaim(key string) (bool, error) {
	me, err := cli.OpenNode()
	if err != nil {
		return false, err
	}

	release, ok := me.TrySync()
	if !ok {
		return false, errors.New("a sync is under way")
	}
	defer release()

	id := mesh.DispatchEnvelopeID(me.Name, p.a.CrewKey(), key)
	if !queued(me, id) {
		return false, nil
	}

	me.Unqueue([]string{id})

	return true, nil
}

// Refusals are home's refusals of what this node sent it, as its rejected receipts said (takeCrewReceipt kept them), each
// with the key among keys it went under.
func (p passOrg) Refusals(keys []string) []pass.Refusal {
	all := pass.RefusedIn(p.dir)
	if len(all) == 0 {
		return nil
	}

	me, err := cli.OpenNode()
	if err != nil {
		return nil
	}

	of := map[string]string{}
	for _, k := range keys {
		of[mesh.DispatchEnvelopeID(me.Name, p.a.CrewKey(), k)] = k
	}

	out := make([]pass.Refusal, 0, len(all))
	for env, r := range all {
		out = append(out, pass.Refusal{Env: env, Key: of[env], Why: r.Why, At: r.At})
	}

	slices.SortFunc(out, func(a, b pass.Refusal) int { return strings.Compare(a.Env, b.Env) })

	return out
}

// takeDispatchRefusal keeps home's refusal of a dispatch body this node sent, for its pass: the pass then acts on what the
// body held itself, on this node's seats, and says so. Under the crew's state lock (takeCrewReceipt).
func takeDispatchRefusal(s *shift.Shift, me string, r mesh.Receipt) (bool, error) {
	if r.Stage != "rejected" || !strings.HasPrefix(r.Envelope, me+"-dsp-") {
		return false, nil
	}

	return true, pass.MarkRefused(s.PassDir(), r.Envelope, r.Reason, s.Now())
}

// takeDispatch is home's taking of what a node of the crew handed its dispatcher: each line noted for the dispatcher here,
// under its source on that node (dev@beta), and a stand-in's hand-back kept once (its counts join this node's) and told as
// info. Under the crew's lock, in one save; a body handed again is not noted twice (the mesh's seen list, the hand-back's id,
// and a note that still waits is not queued twice).
func (a *app) takeDispatch(key string, from mesh.Address, b mesh.CrewBody) error {
	c, err := cli.LocalCrew(key)
	if err != nil {
		return cli.Refusedf("no crew %s here", key)
	}

	if from.Crew != key {
		return cli.Refusedf("a batch for the dispatcher goes between the nodes of one crew, and %s is not %s", from.Crew, key)
	}

	var p mesh.Dispatch
	if err := json.Unmarshal(b.Payload, &p); err != nil {
		return cli.Refusedf("dispatch payload: %v", err)
	}

	return a.ForCrew(c.Path).WithState(func(s *shift.Shift) error {
		if why := crewWriterRefusal(s, from, b, "a batch for the dispatcher"); why != "" {
			return cli.Refusedf("%s", why)
		}

		d, err := s.Role(s.Crew.Dispatcher)

		switch {
		case err != nil:
			return cli.Refusedf("crew %s has no dispatcher", key)
		case b.FromRole != d.Name || b.ToRole != d.Name:
			return cli.Refusedf("a batch for the dispatcher goes from the dispatcher to the dispatcher, not %s to %s", b.FromRole, b.ToRole)
		case !s.Crew.PlacedHere(d):
			// Whatever the declaration says now, a node that runs a dispatcher of the crew takes it: it is noted, never lost.
			return cli.Refusedf("%s runs no dispatcher of crew %s (%s do)", s.Crew.Here, key, d.Name)
		}

		for _, line := range p.Lines {
			for _, n := range pass.Homed(line, from.Node) {
				noted := s.Note
				if n.Info {
					noted = func(from, text string, _ bool) (bool, error) { return s.NoteInfo(from, text) }
				}

				if _, err := noted(n.From, n.Text, false); err != nil {
					return fmt.Errorf("noting %s's line for the dispatcher: %w", from.Node, err)
				}
			}
		}

		if p.Back != nil {
			caps := pass.Caps{Owner: pass.OwnerMax, Budget: d.Budget}
			taken, err := pass.TakeBack(s.PassDir(), from.Node, *p.Back, caps, s.Now())
			if err != nil {
				return err
			}

			if taken {
				if _, err := s.NoteInfo("zmina", pass.BackLine(from.Node, *p.Back)); err != nil {
					return err
				}
			}
		}

		return nil
	})
}

// dispatchOlderKey is the housekeeping condition of a home that takes no batch (pass.WhyOlder): "dispatch/older/<home>".
const dispatchOlderKey = "dispatch/older/"

// dispatchBeat puts on the owner's todo, once while it lasts, a home that runs an older zmina: the crew's dispatcher here
// acts for this node itself, as before an organization, and says so; the item closes once home takes batches again.
func (a *app) dispatchBeat(now time.Time) {
	c, err := a.LoadCrew()
	if err != nil || c.Org == "" {
		return
	}

	a.carryBeat(c)

	st := dispatchStandOf(c, a.CrewKey(), now)
	if st.Mode == pass.ModeUnknown {
		return
	}

	older := st.Why == pass.WhyOlder
	key := dispatchOlderKey + st.Home

	var told string

	_ = a.WithState(func(s *shift.Shift) error {
		if older {
			cond := shift.Condition{Key: key, Title: "home " + st.Home + " runs an older zmina: this node dispatches for itself",
				Text: fmt.Sprintf("The dispatchers on %s do not hand their batches to home %s: %s's zmina takes none. "+
					"Until it is updated, each crew's dispatcher on %s acts for this node itself, and keeps its own counts.",
					st.Node, st.Home, st.Home, st.Node),
				Fix: "update zmina on " + st.Home,
				// One item for the node: every crew of it with this home sees the same.
				Claim: key}
			if made, _ := s.Raise(cond); made {
				told = cond.Title
			}
		}

		s.Settle(dispatchOlderKey, func(k string) bool { return older && k == key }, "home takes the dispatcher's batches again")

		return nil
	})

	if told != "" {
		a.PrintTick([]string{told + ": on the owner's todo"})
	}
}

// dispatchCarryKey is the housekeeping condition of a dispatcher whose carry.json does not read: "dispatch/carry/<crew>".
const dispatchCarryKey = "dispatch/carry/"

// carryBeat puts on the owner's todo a dispatcher's carry.json that does not read: no batch can be held for home, and its
// lines come again only as often as the shift says them again. Closed once it reads.
func (a *app) carryBeat(c *crew.Crew) {
	path := filepath.Join(c.StateDir(), "pass", "carry.json")
	bad := pass.CarryErr(filepath.Dir(path))
	key := dispatchCarryKey + a.CrewKey()

	var told string

	_ = a.WithState(func(s *shift.Shift) error {
		if bad != nil {
			cond := shift.Condition{Key: key, Title: "the dispatcher's carry.json does not read",
				Text: fmt.Sprintf("Crew %s's dispatcher on %s cannot keep its lines for home: %v. Until it reads, each line "+
					"waits in the shift and is said again.", a.CrewKey(), c.Here, bad),
				Fix: "mv " + path + " " + path + ".bad"}
			if made, _ := s.Raise(cond); made {
				s.Log("", "pass-carry", "", bad.Error())
				told = cond.Title
			}
		}

		s.Settle(dispatchCarryKey, func(k string) bool { return bad != nil && k == key }, "carry.json reads again")

		return nil
	})

	if told != "" {
		a.PrintTick([]string{told + ": on the owner's todo"})
	}
}
