package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/pass"
	"github.com/iamnikolie/zmina/internal/shift"
)

// One dispatcher for an organization (internal/pass, org.go): a node of an organization's crew that is not home hands what
// its dispatcher seat takes to home's over the mesh (mesh.KindDispatch), and home notes it for its own dispatcher. This
// file is the pass's way to the mesh (passOrg), the stand zmina ls and the dispatcher's page show, and home's taking of
// what a node hands it.

// dispatchStandOf is how crew c, named key, stands in its organization's dispatch on this node now: its declaration as this
// node holds it, and this node's last exchange with home as its own address book has it. A crew in no organization, a
// declaration that does not read and a machine with no node are a dispatcher of its own.
func dispatchStandOf(c *crew.Crew, key string, now time.Time) pass.Stand {
	if c == nil || c.Org == "" || !c.Spread() {
		return pass.Stand{}
	}

	me, err := openNode()
	if err != nil {
		return pass.Stand{}
	}

	d, err := orgStore().Load(c.Org, me.Owner)
	if err != nil {
		return pass.Stand{}
	}

	var reached time.Time

	if ps, err := me.Peers(); err == nil {
		for _, p := range ps {
			if p.Name == d.Home {
				reached = p.OK
			}
		}
	}

	return pass.StandOf(c, key, &d, reached, now)
}

// dispatchLine is the line zmina ls shows of who dispatches the crew now, "" for a dispatcher of its own.
func dispatchLine(c *crew.Crew, key string, now time.Time) string {
	if line := dispatchStandOf(c, key, now).Line(c.Location()); line != "" {
		return "dispatch: " + line
	}

	return ""
}

// passOrg is the pass's way to its organization's home, for the crew a runs for.
type passOrg struct{ a *app }

func (p passOrg) Stand() pass.Stand {
	c, err := p.a.loadCrew()
	if err != nil {
		return pass.Stand{}
	}

	return dispatchStandOf(c, p.a.crewKey(), time.Now())
}

// Send queues the body for home under key, then runs a round with home now when no other is under way (the ticker's next
// one carries it otherwise).
func (p passOrg) Send(ctx context.Context, key string, d mesh.Dispatch) error {
	st := p.Stand()
	if st.Home == "" || st.Mode == pass.ModeHome {
		return errors.New("this node has no other home to send to")
	}

	c, err := p.a.loadCrew()
	if err != nil {
		return err
	}

	me, err := openNode()
	if err != nil {
		return err
	}

	if _, err := me.QueueDispatch(p.a.crewKey(), c.Dispatcher, mesh.Address{Node: st.Home, Crew: p.a.crewKey()}, key, d,
		time.Now()); err != nil {
		return err
	}

	if release, ok := me.TrySync(); ok {
		defer release()

		me.CrewLines = p.a.crewLinesFrom()
		me.OrgLines = true
		me.Sync(ctx, p.a.transport(), []mesh.Discovery{mesh.Book{Node: me}}, p.a.deliverFrom(), st.Home, peerTimeout, 0, time.Now)
	}

	return nil
}

func (p passOrg) Waits(key string) bool {
	me, err := openNode()
	if err != nil {
		// Not told: what was sent is taken to wait, and is not given up on.
		return true
	}

	return queued(me, mesh.DispatchEnvelopeID(me.Name, p.a.crewKey(), key))
}

// Reclaim takes the body out of the outbox under the sync lock, so no round of this node hands it over meanwhile.
func (p passOrg) Reclaim(key string) (bool, error) {
	me, err := openNode()
	if err != nil {
		return false, err
	}

	release, ok := me.TrySync()
	if !ok {
		return false, errors.New("a sync is under way")
	}
	defer release()

	id := mesh.DispatchEnvelopeID(me.Name, p.a.crewKey(), key)
	if !queued(me, id) {
		return false, nil
	}

	me.Unqueue([]string{id})

	return true, nil
}

// takeDispatch is home's taking of what a node of the crew handed its dispatcher: each line noted for the dispatcher here,
// under its source on that node (dev@beta), and a stand-in's hand-back kept once (its counts join this node's) and told as
// info. Under the crew's lock, in one save; a body handed again is not noted twice (the mesh's seen list, the hand-back's id,
// and a note that still waits is not queued twice).
func (a *app) takeDispatch(key string, from mesh.Address, b mesh.CrewBody) error {
	c, err := localCrew(key)
	if err != nil {
		return refusedf("no crew %s here", key)
	}

	if from.Crew != key {
		return refusedf("a batch for the dispatcher goes between the nodes of one crew, and %s is not %s", from.Crew, key)
	}

	var p mesh.Dispatch
	if err := json.Unmarshal(b.Payload, &p); err != nil {
		return refusedf("dispatch payload: %v", err)
	}

	return a.forCrew(c.Path).withState(func(s *shift.Shift) error {
		if why := crewWriterRefusal(s, from, b, "a batch for the dispatcher"); why != "" {
			return refusedf("%s", why)
		}

		d, err := s.Role(s.Crew.Dispatcher)

		switch {
		case err != nil:
			return refusedf("crew %s has no dispatcher", key)
		case b.FromRole != d.Name || b.ToRole != d.Name:
			return refusedf("a batch for the dispatcher goes from the dispatcher to the dispatcher, not %s to %s", b.FromRole, b.ToRole)
		case !s.Crew.PlacedHere(d):
			// Whatever the declaration says now, a node that runs a dispatcher of the crew takes it: it is noted, never lost.
			return refusedf("%s runs no dispatcher of crew %s (%s do)", s.Crew.Here, key, d.Name)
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
			taken, err := pass.TakeBack(s.PassDir(), from.Node, *p.Back, s.Now())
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
