package meshing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/move"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/twin"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
)

// It hangs under zmina seat, which the crew area builds.
func init() { commands.AddUnder("seat", build((*area).seatHopCommand)) }

// A hop sends a roaming role (roam: true) from the node that holds it to another node of its place, with its tasks and its
// conversation; the place does not change, only the holder (crew/roam.go). Only the role itself or the owner's hand asks for one,
// on the node that holds the role: the command keeps the request and returns. The ticker there begins the hop at the role's next
// idle moment and drives it to its end (hopBeat): the role's tasks are parked and the role put down as a move does it, the bundle
// built, the conversation sent (transcript/stage), the work handed to the target (role/hop take), which takes the tasks, places the
// conversation, resumes the role on it and answers its receipt with the holder record it made. Only then does this node take that
// record and close the parked items as taken. Any failure before the receipt puts everything back and resumes the role here on its
// conversation. The ops between the two nodes are this node's own, signed with its key (mesh/rolehop.go): no owner's key is needed.

func (a *area) seatHopCommand() *cobra.Command {
	var (
		resume, abort string
		force         bool
	)

	c := &cobra.Command{
		Use:   "hop [<role>] <node> [--resume <id> | --abort <id> [--force]]",
		Short: "Send a roaming role (roam: true), with its tasks and its conversation, to another node of its place, at its next idle moment: the role itself ($ZMINA_ROLE, <node> alone) or the owner's hand",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			role, node, by, err := a.hopWho(args)
			if err != nil {
				return err
			}

			switch {
			case resume != "" && abort != "":
				return errors.New("--resume goes on with a hop, --abort calls it off: not both")
			case force && abort == "":
				return errors.New("--force goes with --abort: it calls a hop off when the other node cannot be asked")
			}

			for _, id := range []string{resume, abort} {
				if id != "" && !move.ValidID(id) {
					return fmt.Errorf("%q is no hop's id (mv- and twelve hex digits, as zmina seat hop printed it)", id)
				}
			}

			// Calling a hop off without the other node's word may leave the role on two nodes: the owner's hand alone does it.
			if force {
				if err := a.OwnerHand("zmina seat hop --abort --force"); err != nil {
					return err
				}
			}

			switch {
			case abort != "":
				return a.hopAbortCommand(cmd.Context(), role, abort, by, force)
			case resume != "":
				return a.hopResumeCommand(cmd.Context(), role, resume)
			}

			return a.hopAsk(role, node, by)
		},
	}

	c.Flags().StringVar(&resume, "resume", "", "take the open hop of that id one step on now, instead of at the ticker's next beat")
	c.Flags().StringVar(&abort, "abort", "", "call the hop of that id off: the role stays here, on its tasks and its conversation (refused once the other node took it)")
	c.Flags().BoolVar(&force, "force", false, "with --abort: even when the other node cannot be asked whether it took the role (owner's hand)")

	return c
}

// hopWho is the role a hop is of, the node it goes to, and who asks: the role itself ($ZMINA_ROLE), naming the node alone or itself
// and the node, or the owner's hand, naming both. Any other caller is refused, naming why.
func (a *area) hopWho(args []string) (role, node, by string, err error) {
	self := os.Getenv("ZMINA_ROLE")

	if len(args) == 1 {
		if self == "" {
			return "", "", "", errors.New("name the role: zmina seat hop <role> <node> (the owner's hand); a role hops itself with zmina seat hop <node>")
		}

		return self, args[0], self, nil
	}

	role, node = args[0], args[1]

	if self != "" {
		if self != role {
			return "", "", "", fmt.Errorf("a role hops only itself: %s does not send %s (the owner's hand, or %s itself, does)", self, role, role)
		}

		return role, node, self, nil
	}

	if err := a.OwnerHand("zmina seat hop <role> <node>"); err != nil {
		return "", "", "", fmt.Errorf("%w; a role hops itself with zmina seat hop <node>", err)
	}

	return role, node, "hand", nil
}

// hopRefusal is why role may not hop from this node to node, "" when it may: a roaming role held here, the node another of its place.
func hopRefusal(cr *crew.Crew, role, node string) string {
	r := cr.Roles[role]

	switch {
	case !cr.Spread():
		return "this crew's file declares no nodes:: a role hops only between nodes"
	case r == nil:
		return fmt.Sprintf("no role %q in the crew (roles: %s)", role, strings.Join(cr.Names(), ", "))
	case !cr.Roams(r):
		return role + " does not roam: roam: true on a role whose place lists two nodes or more (zmina doctor says why one is refused)"
	case !cr.PlacedOn(r, cr.Here):
		return fmt.Sprintf("%s is held by %s, not by this node (%s): a hop starts where the role runs", role, cr.WhereIs(r), cr.Here)
	case node == cr.Here:
		return fmt.Sprintf("%s runs on %s already", role, node)
	case !cr.MayHold(r, node):
		return fmt.Sprintf("%s roams over %s: %s is not one of them", role, strings.Join(cr.PlacesOf(r), ", "), node)
	}

	return ""
}

// hopAsk keeps the request of a hop and returns: the ticker begins it at the role's next idle moment. The same request again is
// the same hop.
func (a *area) hopAsk(role, node, by string) error {
	cr, err := a.LoadCrew()
	if err != nil {
		return err
	}

	if why := hopRefusal(cr, role, node); why != "" {
		return errors.New(why)
	}

	me, err := localnode.Open()
	if err != nil {
		return err
	}

	// The two nodes talk node to node for a hop: an older zmina on the other one is refused now, not at the idle moment.
	if why := cli.CrewSyncRefusal(peercli.PeerOf(me, node)); why != "" {
		return errors.New(why)
	}

	if why := callInRefusal(me, a.MeshTransport(), node); why != "" {
		return errors.New(why)
	}

	var (
		ask   move.HopAsk
		again bool
	)

	err = a.WithState(func(s *shift.Shift) error {
		cr := s.Crew
		layout := cr.Layout()

		if why := hopRefusal(cr, role, node); why != "" {
			return errors.New(why)
		}

		if j, open, err := move.Open(layout, role); err != nil {
			return err
		} else if open {
			if j.IsHop() {
				return fmt.Errorf("%s is hopping to %s already (%s): zmina seat hop %s %s --abort %s calls it off", role, j.To, j.ID, role, j.To, j.ID)
			}

			return fmt.Errorf("%s has a move open (%s to %s): it ends first", role, j.ID, j.To)
		}

		if open, ok, err := move.OpenHopAsk(layout, role); err != nil {
			return err
		} else if ok {
			if open.To != node {
				return fmt.Errorf("%s is asked to hop to %s already (%s): zmina seat hop %s %s --abort %s calls that off first", role, open.To, open.ID,
					role, open.To, open.ID)
			}

			ask, again = open, true

			return nil
		}

		ask = move.HopAsk{ID: move.NewID(), Role: role, To: node, By: by, At: s.Now()}
		if err := move.SaveHopAsk(layout, ask); err != nil {
			return err
		}

		s.Log(role, "hop-asked", ask.ID, "to "+node+", by "+by)

		return nil
	})
	if err != nil {
		return err
	}

	if again {
		a.moveLine("%s is asked to hop to %s already (hop %s): it goes at its next idle moment", role, node, ask.ID)

		return nil
	}

	a.moveLine("%s hops to %s at its next idle moment (hop %s): when it is up, the end of this turn. Its tasks are parked and carried, "+
		"its conversation goes with it, and it goes on there. zmina seat hop %s %s --abort %s calls it off before.", role, node, ask.ID,
		role, node, ask.ID)

	return nil
}

// hopBeat is the ticker's part of hops, on the node that holds a roaming role: a hop asked for is begun at the role's idle moment,
// and an open one is taken on from where it stopped. It shares the moves' time (moveBeatBudget): what it does not finish, the next
// beat goes on with.
func (a *area) hopBeat() {
	cr, err := crew.Load(a.CrewPath())
	if err != nil || !cr.Spread() || !cr.Runs() || len(cr.Roaming()) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), moveBeatBudget)
	defer cancel()

	for _, role := range cr.Roaming() {
		if ctx.Err() != nil {
			return
		}

		line, err := a.hopStep(ctx, role, "")
		a.hopTell(cr.Layout(), role, line, err)
	}
}

// callsFor is the live work this node keeps for peer, a node it has no route to, to run while peer calls in (mesh/callback.go): first
// the hops of roaming roles to it that are open here and ready to go there, each taken on by hopStep over the call as the ticker would
// over an address; then the entries of twin roles' streams that wait for it, sent from its cursor as twinPushTo sends them. nil when
// nothing waits for it, and for a node this one has a route to. It runs in the process that serves peer's session (zmina node serve),
// beside the ticker: the move's lock keeps the two from stepping into one hop together, and a twin's cursor only goes forward.
func (a *area) callsFor(peer string) func(context.Context, mesh.Transport) {
	// A node this one reaches by itself is reached so by the ticker: its call-in carries nothing.
	if me, err := localnode.Open(); err != nil || me.Reaches(a.MeshTransport(), peer) {
		return nil
	}

	type waiting struct{ key, role string }

	var hops, twins []waiting

	for _, c := range localnode.LocalCrews(a.ExtraCrew()) {
		cr, err := crew.Load(c.Path)
		if err != nil || !cr.Spread() {
			continue
		}

		for _, role := range cr.Roaming() {
			if j, open, _ := move.Open(cr.Layout(), role); open && j.IsHop() && j.To == peer && j.Phase == move.PhaseReady {
				hops = append(hops, waiting{key: c.Key, role: role})
			}
		}

		for _, role := range cr.Twinned() {
			if !slices.Contains(cr.TwinPeers(cr.Roles[role]), peer) {
				continue
			}

			if n, _, err := twin.Waiting(cr.Layout(), role, peer); err == nil && n > 0 {
				twins = append(twins, waiting{key: c.Key, role: role})
			}
		}
	}

	if len(hops)+len(twins) == 0 {
		return nil
	}

	// The work's context ends with the call-back's time (a few seconds before the caller's session does) or with the call: a step cut
	// short there goes on at the next call-in, and the move's lock is not held past it.
	return func(ctx context.Context, t mesh.Transport) {
		for _, h := range hops {
			if ctx.Err() != nil {
				return
			}

			c, err := a.moveApp(h.key)
			if err != nil {
				continue
			}

			c.PushTransport = t

			line, err := c.hopStep(ctx, h.role, "")
			c.hopTell(crew.Layout{Dir: filepath.Dir(c.CrewPath())}, h.role, line, err)
		}

		for _, tw := range twins {
			if ctx.Err() != nil {
				return
			}

			c, err := a.moveApp(tw.key)
			if err != nil {
				continue
			}

			c.PushTransport = t

			cr, err := crew.Load(c.CrewPath())
			if err != nil {
				continue
			}

			if me, err := localnode.Open(); err == nil {
				_ = c.twinPushTo(ctx, me, cr, tw.role, peer)
			}
		}
	}
}

// hopTell prints what a step of a hop says: a line that ends a stage always, an error only when it is not the one the journal
// told last (so that one that stays is told once).
func (a *area) hopTell(layout crew.Layout, role, line string, err error) {
	if line != "" {
		a.PrintTick([]string{"hop: " + line})
	}

	if err == nil {
		return
	}

	// The journal is written back only under the move's lock, read again there: an abort or a commit that closed it meanwhile stays.
	if release, lerr := move.Lock(layout, role, 0); lerr == nil {
		j, open, _ := move.Open(layout, role)
		if open && j.IsHop() {
			if j.LastErr == err.Error() {
				release()

				return
			}

			j.LastErr = err.Error()
			_ = move.Save(layout, j)
		}

		release()
	}

	a.PrintTick([]string{"hop: " + err.Error()})
}

// hopStep takes role's hop one step on: it begins one that was asked for, at an idle moment, and drives an open one. id, when given,
// is the hop it must be. line says what ended (a hop begun, done, called off), "" when it only waits.
func (a *area) hopStep(ctx context.Context, role, id string) (string, error) {
	cr, err := crew.Load(a.CrewPath())
	if err != nil {
		return "", err
	}

	layout := cr.Layout()

	j, open, err := move.Open(layout, role)
	if err != nil {
		return "", err
	}

	line := ""

	if !open {
		ask, ok, err := move.OpenHopAsk(layout, role)

		switch {
		case err != nil:
			return "", err
		case !ok:
			if id != "" {
				return "", fmt.Errorf("no hop %s of %s is open on this node", id, role)
			}

			return "", nil
		case id != "" && ask.ID != id:
			return "", fmt.Errorf("the hop of %s open here is %s, not %s", role, ask.ID, id)
		}

		begun, why, err := a.hopBegin(ask)
		if err != nil || !begun {
			if id != "" && why != "" {
				return "waiting: " + why, err
			}

			return "", err
		}

		line = fmt.Sprintf("%s is going to %s (hop %s): its tasks are parked and it is put down", role, ask.To, ask.ID)

		if j, _, err = move.Open(layout, role); err != nil {
			return line, err
		}
	}

	switch {
	case !j.IsHop():
		return line, nil
	case id != "" && j.ID != id:
		return line, fmt.Errorf("the hop of %s open here is %s, not %s", role, j.ID, id)
	}

	end, err := a.hopDrive(ctx, j)
	if line != "" && end != "" {
		return line + "; " + end, err
	}

	return line + end, err
}

// hopBegin opens the hop's journal at the role's idle moment: the hop's checks again, against the file and the record as they are
// now, then the journal (a move's, Hop set, asked already so that what the role holds is parked at once). A hop that may no longer
// be made is dropped and said why; one whose role is not quiet yet waits (why says for what).
func (a *area) hopBegin(ask move.HopAsk) (begun bool, why string, err error) {
	// Under the move's lock, as an abort is: the two never cross.
	release, err := move.Lock(crew.Layout{Dir: filepath.Dir(a.CrewPath())}, ask.Role, 0)
	if errors.Is(err, move.ErrBusy) {
		return false, "a step of its hop runs", nil
	}

	if err != nil {
		return false, "", err
	}

	defer release()

	// A hop dropped here is said in the state (the role and the dispatcher told), so the section ends without an error and the
	// drop is returned after it.
	var dropped error

	err = a.WithState(func(s *shift.Shift) error {
		cr, role := s.Crew, ask.Role
		layout := cr.Layout()

		if again, ok, err := move.OpenHopAsk(layout, role); err != nil || !ok || again.ID != ask.ID {
			return err
		}

		if _, open, err := move.Open(layout, role); err != nil || open {
			return err
		}

		drop := func(why string) error {
			if err := move.CloseHopAsk(layout, role); err != nil {
				return err
			}

			text := fmt.Sprintf("hop %s of %s to %s was not begun: %s", ask.ID, role, ask.To, why)
			s.Log(role, "hop-dropped", ask.ID, why)
			a.hopNotice(s, role, "hop-dropped/"+ask.ID, text)
			dropped = errors.New(text)

			return nil
		}

		if refusal := hopRefusal(cr, role, ask.To); refusal != "" {
			return drop(refusal)
		}

		quiet, wait := s.HopQuiet(role)
		if !quiet {
			why = wait

			return nil
		}

		raw, err := os.ReadFile(cr.Path)
		if err != nil {
			return fmt.Errorf("crew: %w", err)
		}

		held := s.MoveHeld(role)
		for _, t := range held {
			if err := s.CheckMoveExecution(t); err != nil {
				return drop(err.Error())
			}
		}

		if dirty := move.DirtyOf(cr.Roles[role], held); len(dirty) > 0 {
			return drop(fmt.Sprintf("%s holds uncommitted work a hop does not carry: %s; commit it, then ask again", role, strings.Join(dirty, ", ")))
		}

		h, _, err := s.Holder(role)
		if err != nil {
			return err
		}

		sum := crew.SumOf(raw)
		j := move.Journal{ID: ask.ID, Role: role, From: cr.Here, To: ask.To, By: ask.By, Phase: move.PhaseAsked, Started: s.Now(), Base: sum,
			After: sum, Hop: &move.Hop{Epoch: h.Epoch}}

		if p, err := s.Tmux.Probe(role); err == nil {
			j.Up = p.State == tmux.Up
		}

		for _, t := range held {
			j.Tasks = append(j.Tasks, move.Task{ID: t.ID})
		}

		if err := move.Save(layout, j); err != nil {
			return err
		}

		s.Log(role, "hop-begun", ask.ID, "to "+ask.To+", by "+ask.By)
		begun = true

		return a.fault("hop-begun")
	})
	if err == nil && dropped != nil {
		err = dropped
	}

	return begun, why, err
}

// hopDrive takes an open hop on: the role parked and put down and the bundle built (the move's own steps), then, under the move's lock,
// the conversation sent, the take asked of the target, and the end: the commit on its receipt, else everything put back here.
func (a *area) hopDrive(ctx context.Context, j move.Journal) (string, error) {
	if j.Phase != move.PhaseReady {
		ans, err := a.moveAdvance(ctx, j.Role, j.ID)

		switch {
		case err != nil && ctx.Err() != nil:
			return "", nil
		case err != nil:
			return a.hopAbort(ctx, j.Role, j.ID, "putting it down: "+err.Error())
		case ans.Phase != move.PhaseReady:
			// The work that does not hand over (a push refused, a worktree that cannot travel) is no reason to keep the role down.
			if strings.HasPrefix(ans.Why, "handing over") && ctx.Err() == nil {
				return a.hopAbort(ctx, j.Role, j.ID, ans.Why)
			}

			return "", nil
		}
	}

	cr, err := crew.Load(a.CrewPath())
	if err != nil {
		return "", err
	}

	layout := cr.Layout()

	release, err := move.Lock(layout, j.Role, 0)
	if errors.Is(err, move.ErrBusy) {
		return "", nil
	}

	if err != nil {
		return "", err
	}

	defer release()

	// Under the lock: what the journal says now.
	j, open, err := move.Open(layout, j.Role)
	if err != nil || !open || !j.IsHop() || j.Phase != move.PhaseReady {
		return "", err
	}

	me, err := localnode.Open()
	if err != nil {
		return "", err
	}

	// A take was sent before: its answer was lost, or it failed. The target says which.
	if j.Hop.TakeSent {
		return a.hopSettle(ctx, me, j, nil)
	}

	// A node with no address is reached only while it calls in (mesh/callback.go): the hop waits for that here, the role down.
	if !me.Reaches(a.MeshTransport(), j.To) {
		return a.hopWaitLocked(ctx, me, j)
	}

	// It calls in: the wait goes on from now, so a hop whose transfer spans several call-ins is given up only half an hour after the
	// last one, and is not said to begin waiting again.
	if !j.Hop.Waits.IsZero() {
		j.Hop.Waits = time.Now().UTC()
		if err := move.Save(layout, j); err != nil {
			return "", err
		}
	}

	if j.Hop.Session != "" && !j.Hop.Placed {
		if _, err := a.SendTranscript(ctx, me, cr, j.Role, j.To, j.Hop.Session, j.Hop.Transfer, j.Hop.Dir); err != nil {
			if ctx.Err() != nil {
				return "", nil
			}

			return a.hopAbortLocked(ctx, j.Role, j.ID, "sending its conversation to "+j.To+": "+err.Error())
		}

		j.Hop.Placed = true
		if err := move.Save(layout, j); err != nil {
			return "", err
		}
	}

	if err := a.fault("hop-placed"); err != nil {
		return "", err
	}

	// TakeSent is kept before the take goes: from here the hop ends only on the target's word.
	j.Hop.TakeSent = true
	if err := move.Save(layout, j); err != nil {
		return "", err
	}

	raw, err := me.RoleHop(ctx, a.MeshTransport(), j.To, mesh.HopSend{Crew: a.CrewKey(), Role: j.Role, Action: "take", Move: j.ID, Payload: j.Bundle})
	if errors.Is(err, mesh.ErrNotSent) {
		// The take never left this node: the target holds nothing of it, and the role goes on here.
		j.Hop.TakeSent = false
		if serr := move.Save(layout, j); serr != nil {
			return "", serr
		}

		return a.hopAbortLocked(ctx, j.Role, j.ID, "handing it to "+j.To+": "+err.Error())
	}

	if err != nil {
		return a.hopSettle(ctx, me, j, err)
	}

	var ans move.TakeAnswer
	if err := json.Unmarshal(raw, &ans); err != nil {
		return a.hopSettle(ctx, me, j, fmt.Errorf("its answer does not read: %w", err))
	}

	return a.hopCommitLocked(ctx, j, ans)
}

// hopCallInWait is how long a hop waits for a node with no address to call in before it is called off: such a node syncs about every
// minute while it is on, so half an hour without a call is a machine that is off or asleep.
const hopCallInWait = 30 * time.Minute

// callInRefusal is why a live call to node cannot wait for it to call in, "" when it can or need not: a node this node has no route
// to (no address, no relay) whose zmina did not say call_back in its last session is never reached.
func callInRefusal(me *mesh.Node, t mesh.Transport, node string) string {
	if me.Reaches(t, node) || peercli.PeerOf(me, node).CallBack {
		return ""
	}

	return fmt.Sprintf("%s has no address and no relay, and its zmina does not call in for live calls (it said no call_back in its last "+
		"session): update zmina on %s, or give it an address (zmina node peer add)", node, node)
}

// hopWaitLocked is a step of a hop to a node with no address, when that node is not calling in: the hop waits for its next call-in
// (its sync with this node, about every minute), the role down here; past hopCallInWait it is called off and the role goes on here.
// The take is not sent yet, so calling it off asks nothing of the target. It runs under the move's lock.
func (a *area) hopWaitLocked(ctx context.Context, me *mesh.Node, j move.Journal) (string, error) {
	if why := callInRefusal(me, a.MeshTransport(), j.To); why != "" {
		return a.hopAbortLocked(ctx, j.Role, j.ID, why)
	}

	if !j.Hop.Waits.IsZero() {
		if waited := time.Since(j.Hop.Waits); waited > hopCallInWait {
			return a.hopAbortLocked(ctx, j.Role, j.ID, fmt.Sprintf("%s did not call in for %s: it has no address, so a hop to it goes only while it "+
				"syncs with this node (is it off or asleep?)", j.To, txt.Age(waited)))
		}

		return "", nil
	}

	err := a.WithState(func(s *shift.Shift) error {
		again, open, err := move.Open(s.Crew.Layout(), j.Role)
		if err != nil || !open || again.ID != j.ID {
			return err
		}

		again.Hop.Waits = s.Now().UTC()
		if err := move.Save(s.Crew.Layout(), again); err != nil {
			return err
		}

		s.Log(j.Role, "hop-waits", j.ID, "for "+j.To+" to call in: it has no address")

		return nil
	})
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("hop %s of %s waits for %s to call in: %s has no address, so the hop goes on at its next sync with %s (about a minute); "+
		"called off if it does not call in within %s", j.ID, j.Role, j.To, j.To, me.Name, txt.Age(hopCallInWait)), nil
}

// hopSettle ends a hop whose take was sent and did not answer with a receipt (taken said why, nil for a take of an earlier beat): the
// target is asked to call the take off, and says whether it took the role (the hop ends here), took nothing (the hop is called off and
// the role goes on here), or is still taking it (the next beat asks again). It runs under the move's lock.
func (a *area) hopSettle(ctx context.Context, me *mesh.Node, j move.Journal, taken error) (string, error) {
	raw, err := me.RoleHop(ctx, a.MeshTransport(), j.To, mesh.HopSend{Crew: a.CrewKey(), Role: j.Role, Action: "cancel", Move: j.ID})
	if err != nil {
		if ctx.Err() != nil {
			return "", nil
		}

		if errors.Is(err, mesh.ErrNoRoute) {
			return "", fmt.Errorf("hop %s of %s: %s has no address, and is asked whether it took the role when it calls in next: %s stays down "+
				"here until it says; zmina seat hop %s %s --abort %s --force calls it off without it", j.ID, j.Role, j.To, j.Role, j.Role, j.To, j.ID)
		}

		return "", fmt.Errorf("hop %s of %s: %s was not asked whether it took the role (%v): %s stays down here until it says; the next beat "+
			"asks again, zmina seat hop %s %s --abort %s --force calls it off without it", j.ID, j.Role, j.To, err, j.Role, j.Role, j.To, j.ID)
	}

	var pa move.PollAnswer
	if err := json.Unmarshal(raw, &pa); err != nil {
		return "", fmt.Errorf("hop %s of %s: the answer of %s does not read: %w", j.ID, j.Role, j.To, err)
	}

	switch pa.State {
	case move.StateTaken:
		if pa.Taken == nil {
			return "", fmt.Errorf("hop %s of %s: %s says it took the role and shows no receipt", j.ID, j.Role, j.To)
		}

		return a.hopCommitLocked(ctx, j, *pa.Taken)
	case move.StateAborted:
		why := j.To + " took nothing"
		if taken != nil {
			why = j.To + " did not take it: " + taken.Error()
		}

		return a.hopAbortLocked(ctx, j.Role, j.ID, why)
	}

	return "", fmt.Errorf("hop %s of %s: %s is taking it (%s): the next beat asks again", j.ID, j.Role, j.To, txt.IfEmpty(pa.Why, pa.State))
}

// hopCommitLocked ends the hop here on the target's receipt: it must be this hop's, made by the node the role went to, with a holder
// record of that node later than the one the hop began from. The parked items are closed as taken by the tasks they became there,
// this node takes the record, and the journal and the request go. It runs under the move's lock.
func (a *area) hopCommitLocked(ctx context.Context, j move.Journal, ans move.TakeAnswer) (string, error) {
	h := ans.Holder

	switch {
	case ans.Move != j.ID || ans.Role != j.Role || ans.Node != j.To:
		return "", fmt.Errorf("hop %s of %s: the receipt is of another hop (%s of %s on %s)", j.ID, j.Role, ans.Move, ans.Role, ans.Node)
	case h == nil || h.Node != j.To || h.Hop != j.ID || h.Epoch <= j.Hop.Epoch:
		return "", fmt.Errorf("hop %s of %s: the receipt of %s carries no holder record of this hop", j.ID, j.Role, j.To)
	}

	taken := map[string]string{}

	for _, t := range ans.Tasks {
		if !slices.ContainsFunc(j.Tasks, func(jt move.Task) bool { return jt.ID == t.From }) || !move.ValidTask(t.To) {
			return "", fmt.Errorf("hop %s of %s: the receipt names %s → %s, which is no task of this hop", j.ID, j.Role, t.From, t.To)
		}

		taken[t.From] = j.To + "/" + t.To
	}

	var refs []move.RefAt

	err := a.WithState(func(s *shift.Shift) error {
		layout := s.Crew.Layout()

		again, open, err := move.Open(layout, j.Role)
		if err != nil {
			return err
		}

		if !open || again.ID != j.ID {
			return fmt.Errorf("no hop %s of %s is open here", j.ID, j.Role)
		}

		if err := s.MoveCommit(again, taken); err != nil {
			return err
		}

		if err := s.TakeHolder(j.Role, *h); err != nil {
			return err
		}

		if err := a.fault("hop-flip"); err != nil {
			return err
		}

		refs = moveRefsOf(s, again)

		if err := move.Close(layout, j.Role); err != nil {
			return err
		}

		s.Log(j.Role, "hop-done", j.ID, fmt.Sprintf("to %s, held by it at epoch %d", h.Node, h.Epoch))

		return move.CloseHopAsk(layout, j.Role)
	})
	if err != nil {
		return "", err
	}

	line := fmt.Sprintf("%s went to %s (hop %s) and goes on there", j.Role, j.To, j.ID)

	var moved []string
	for _, t := range ans.Tasks {
		moved = append(moved, t.From+" → "+j.To+"/"+t.To)
	}

	if len(moved) > 0 {
		line += ": " + strings.Join(moved, ", ")
	}

	if left := move.DropRefs(ctx, refs); len(left) > 0 {
		line += "; left on origin: " + strings.Join(left, ", ")
	}

	return line, nil
}

// hopAbort is hopAbortLocked under the move's lock.
func (a *area) hopAbort(ctx context.Context, role, id, why string) (string, error) {
	cr, err := crew.Load(a.CrewPath())
	if err != nil {
		return "", err
	}

	release, err := lockMove(cr.Layout(), role)
	if err != nil {
		return "", err
	}

	defer release()

	return a.hopAbortLocked(ctx, role, id, why)
}

// hopAbortLocked calls the hop off here: the parked tasks are open again, the move's private refs go, the journal and the request go,
// and the role, when it was up or holds a task, goes on here on the conversation it was on (fresh on its tasks when it had none). It
// and the dispatcher are told why. The caller holds the move's lock and knows the target holds no take of the hop.
func (a *area) hopAbortLocked(ctx context.Context, role, id, why string) (string, error) {
	var (
		refs []move.RefAt
		line string
	)

	err := a.WithState(func(s *shift.Shift) error {
		layout := s.Crew.Layout()

		j, open, err := move.Open(layout, role)

		switch {
		case err != nil:
			return err
		case !open || !j.IsHop() || j.ID != id:
			return fmt.Errorf("no hop %s of %s is open here", id, role)
		}

		refs = moveRefsOf(s, j)

		back, err := s.MoveUnpark(j)
		if err != nil {
			return err
		}

		if err := move.Close(layout, role); err != nil {
			return err
		}

		if err := move.CloseHopAsk(layout, role); err != nil {
			return err
		}

		s.Log(role, "hop-aborted", id, why)

		line = fmt.Sprintf("hop %s of %s to %s called off: %s; it stays on %s", id, role, j.To, why, j.From)

		var started string

		switch {
		case j.Hop.Session != "" && (j.Up || len(back) > 0):
			if err := s.UpWith(role, shift.UpOptions{Resume: j.Hop.Session, Dir: j.Hop.Dir}); err != nil {
				started = "not started again: " + err.Error()
			} else {
				started = "up again on its conversation"
			}
		case len(back) > 0:
			if ok, why := s.StartMoved(back); !ok {
				started = "not started again: " + why
			} else {
				started = "up again on " + move.TaskIDsOf(back)
			}
		}

		if started != "" {
			line += "; " + started
		}

		a.hopNotice(s, role, "hop-aborted/"+id, line)

		return nil
	})
	if err != nil {
		return "", err
	}

	if left := move.DropRefs(ctx, refs); len(left) > 0 {
		line += "; left on origin: " + strings.Join(left, ", ")
	}

	return line, nil
}

// hopNotice tells the role (queued, so it reads it at its next turn) and the dispatcher (once) what became of a hop it did not see end.
func (a *area) hopNotice(s *shift.Shift, role, key, text string) {
	if err := s.QueueFrom(role, "[zmina] "+text, shift.Facts{From: "zmina"}); err != nil {
		s.Warn(fmt.Errorf("%s was not told of its hop: %w", role, err))
	}

	if _, err := s.NoteOnce(key, "zmina", text, true); err != nil {
		s.Warn(fmt.Errorf("the dispatcher was not told of the hop: %w", err))
	}
}

// hopResumeCommand takes the open hop of that id one step on now.
func (a *area) hopResumeCommand(ctx context.Context, role, id string) error {
	line, err := a.hopStep(ctx, role, id)
	if line != "" {
		a.moveLine("%s", line)
	}

	if err == nil && line == "" {
		a.moveLine("hop %s of %s: nothing to do this step; zmina ls and the events say where it is", id, role)
	}

	return err
}

// hopAbortCommand calls a hop off on the node the role leaves. One not begun yet is only dropped. One whose take was sent is called
// off only on the target's word that it took nothing (hopSettle), or, with force (the owner's hand), without it.
func (a *area) hopAbortCommand(ctx context.Context, role, id, by string, force bool) error {
	cr, err := crew.Load(a.CrewPath())
	if err != nil {
		return err
	}

	layout := cr.Layout()

	release, err := lockMove(layout, role)
	if err != nil {
		return err
	}

	defer release()

	j, open, err := move.Open(layout, role)
	if err != nil {
		return err
	}

	if !open {
		ask, ok, err := move.OpenHopAsk(layout, role)

		switch {
		case err != nil:
			return err
		case !ok || ask.ID != id:
			return fmt.Errorf("no hop %s of %s is open on this node", id, role)
		}

		err = a.WithState(func(s *shift.Shift) error {
			// Read again under the lock: a hop begun since is called off as one, not as a request.
			if j, open, err := move.Open(layout, role); err != nil {
				return err
			} else if open {
				return fmt.Errorf("hop %s of %s began meanwhile: run zmina seat hop %s %s --abort %s again", j.ID, role, role, j.To, j.ID)
			}

			if err := move.CloseHopAsk(layout, role); err != nil {
				return err
			}

			s.Log(role, "hop-dropped", id, "called off by "+by)

			return nil
		})
		if err == nil {
			a.moveLine("hop %s of %s called off before it began", id, role)
		}

		return err
	}

	switch {
	case !j.IsHop():
		return fmt.Errorf("%s has a move open (%s), not a hop: zmina seat move ends it", role, j.ID)
	case j.ID != id:
		return fmt.Errorf("the hop of %s open here is %s, not %s", role, j.ID, id)
	}

	why := "called off by " + by

	if j.Hop.TakeSent && !force {
		me, err := localnode.Open()
		if err != nil {
			return err
		}

		line, err := a.hopSettle(ctx, me, j, errors.New(why))
		if line != "" {
			a.moveLine("%s", line)
		}

		return err
	}

	if force && j.Hop.TakeSent {
		why += ", without " + j.To + "'s word on its take (--force): if it took the role, it runs there too; zmina ls on both nodes says"
	}

	line, err := a.hopAbortLocked(ctx, role, id, why)
	if line != "" {
		a.moveLine("%s", line)
	}

	return err
}

// refuseHop is the refusal of a step of a move (role/move) that would step into a hop of the role: a hop is driven by the node the
// role leaves (hopBeat) and ended by zmina seat hop, never by an owner's move. A check and a cancel pass.
func (a *area) refuseHop(call mesh.MoveCall) error {
	if call.Action == "check" || call.Action == "cancel" {
		return nil
	}

	// Only the journals beside the crew file are read: every step of every move passes here, and a load of the file is not free.
	layout := crew.Layout{Dir: filepath.Dir(a.CrewPath())}

	if j, open, _ := move.Open(layout, call.Role); open && j.IsHop() {
		return fmt.Errorf("%s is hopping to %s (hop %s): a move does not step into it; zmina seat hop %s %s --abort %s calls it off", call.Role,
			j.To, j.ID, call.Role, j.To, j.ID)
	}

	if call.Action == "begin" {
		if ask, ok, _ := move.OpenHopAsk(layout, call.Role); ok {
			return fmt.Errorf("%s is asked to hop to %s (hop %s): zmina seat hop %s %s --abort %s calls it off before a move", call.Role, ask.To,
				ask.ID, call.Role, ask.To, ask.ID)
		}
	}

	return nil
}
