package meshing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/kit"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/move"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// The node a roaming role hops to: the steps of role/hop the node the role leaves sends it (mesh/rolehop.go has checked that node's
// signature for this session, its names and its sizes). take takes the role's tasks, resumes the role on the conversation the transcript
// placed here and answers its receipt with the holder record it made; poll says how a take of the hop stands; cancel calls one off.
// Each is refused unless the sender and this node are both nodes the role roams over.

// localRoleHop is a step of a hop of a roaming role sent to this node (role/hop).
func (a *area) localRoleHop(call mesh.HopCall) ([]byte, error) {
	return a.localRoleHopCtx(context.Background(), call)
}

// localRoleHopCtx is localRoleHop that gives up its fetch from origin when ctx ends.
func (a *area) localRoleHopCtx(ctx context.Context, call mesh.HopCall) ([]byte, error) {
	if err := mesh.CheckHopCall(call); err != nil {
		return nil, err
	}

	c, err := a.moveApp(call.Crew)
	if err != nil {
		return nil, move.NoCrewForMove(call.Crew, err)
	}

	me, err := localnode.Open()
	if err != nil {
		return nil, err
	}

	cr, err := crew.Load(c.CrewPath())
	if err != nil {
		return nil, err
	}

	if why := hopPeerRefusal(cr, call.Role, call.Node, me.Name); why != "" {
		return nil, errors.New(why)
	}

	var out any

	switch call.Action {
	case "take":
		out, err = c.hopTake(ctx, me.Name, call)
	case "poll":
		out, err = c.hopPoll(ctx, call)
	case "cancel":
		out, err = c.hopCancel(ctx, call)
	}

	if err != nil {
		return nil, err
	}

	return json.Marshal(out)
}

// hopPeerRefusal is why a step of a hop of role, sent by node from, is refused on node here, "" when it is not: the role roams, and
// both nodes are nodes of its place. The place is the owner's consent to a hop; no other node of the crew steps into one.
func hopPeerRefusal(cr *crew.Crew, role, from, here string) string {
	r := cr.Roles[role]

	switch {
	case !cr.Spread():
		return "this node's crew file declares no nodes: at all"
	case r == nil:
		return fmt.Sprintf("no role %q in the crew file here", role)
	case !cr.Roams(r):
		return role + " does not roam in the crew file here"
	case from == "" || from == here:
		return "a hop comes from another node of the crew"
	case !cr.MayHold(r, from) || !cr.MayHold(r, here):
		return fmt.Sprintf("%s roams over %s here: a hop between %s and %s is refused", role, strings.Join(cr.PlacesOf(r), ", "),
			txt.IfEmpty(from, "no node"), here)
	}

	return ""
}

// hopHolderRefusal is why a hop that began from node from's record at epoch may not be taken against this node's record cur, "" when
// it may: this node's record is not later than the one the hop began from, and at the same epoch names the same holder. A hop from a
// node that no longer holds the role (a later hop moved it, and this node heard of it) is refused.
func hopHolderRefusal(cur crew.Holder, from string, epoch int64) string {
	switch {
	case cur.Epoch > epoch:
		return fmt.Sprintf("the record here is later than the hop's: %s holds it at epoch %d, the hop began from %s at epoch %d", txt.IfEmpty(cur.Node, "no node"),
			cur.Epoch, from, epoch)
	case cur.Epoch == epoch && cur.Node != from:
		return fmt.Sprintf("the record here names %s at epoch %d, not %s, which the hop began from", txt.IfEmpty(cur.Node, "no node"), epoch, from)
	}

	return ""
}

// hopTake takes the work of a hop, as moveTake takes a move's: the bundle checked against this node (from the node the session proved,
// for this one, the same crew file, directory and namespace, every repository one of the crew's), the holder record here no later than
// the one the hop began from, and the conversation placed here by the hop's transfer. Then, under the role's move lock and with a marker
// kept from before its first side effect until its receipt: the branches, the tasks, the role resumed on its conversation (its tasks
// handed to it), and the receipt with the record this node takes (one epoch above the source's) — the point of no return — before the
// record is written. A take that fails before its receipt takes away what it made, the role put down; taken again it is the same answer.
func (a *area) hopTake(ctx context.Context, here string, call mesh.HopCall) (move.TakeAnswer, error) {
	cr, err := crew.Load(a.CrewPath())
	if err != nil {
		return move.TakeAnswer{}, err
	}

	layout, role := cr.Layout(), call.Role

	if rec, ok, err := move.Receipt(layout, call.Move); err != nil {
		return move.TakeAnswer{}, err
	} else if ok {
		return a.hopTaken(ctx, call, rec)
	}

	if err := move.RefuseCancelled(layout, call.Move); err != nil {
		return move.TakeAnswer{}, err
	}

	b, err := move.ParseBundle(call.Payload)
	if err != nil {
		return move.TakeAnswer{}, err
	}

	if err := hopBundleRefusal(cr, b, call, here); err != nil {
		return move.TakeAnswer{}, err
	}

	if b.Hop.Session != "" {
		if err := hopTranscriptPlaced(cr, b, call.Node); err != nil {
			return move.TakeAnswer{}, err
		}
	}

	// A repository under the source's crew directory is the same one under this node's (the two may differ: nodes.<node>.dir).
	b = hopRepos(b, move.Portable(cr.Dir))

	repos, err := takeRepos(cr, b, here)
	if err != nil {
		return move.TakeAnswer{}, err
	}

	release, err := move.Lock(layout, role, 0)
	if errors.Is(err, move.ErrBusy) {
		return move.TakeAnswer{}, fmt.Errorf("a take of hop %s is running here already: the next beat asks again", b.Move)
	}

	if err != nil {
		return move.TakeAnswer{}, err
	}

	defer release()

	// What may have happened while the lock was not held: a take that ended, a hop called off.
	if rec, ok, err := move.Receipt(layout, call.Move); err != nil {
		return move.TakeAnswer{}, err
	} else if ok {
		return a.hopTakenLocked(ctx, call, rec)
	}

	if err := move.RefuseCancelled(layout, call.Move); err != nil {
		return move.TakeAnswer{}, err
	}

	// The holder record is checked before anything is written: a take refused for it leaves this node as it was, a role it runs too.
	if err := a.ReadState(func(s *shift.Shift) error {
		cur, ok, err := s.Holder(role)

		switch {
		case err != nil:
			return err
		case !ok:
			return fmt.Errorf("%s does not roam here", role)
		}

		if why := hopHolderRefusal(cur, b.From, b.Hop.Epoch); why != "" {
			return errors.New(why)
		}

		return nil
	}); err != nil {
		return move.TakeAnswer{}, err
	}

	marker := takeMarker(b, repos)

	if err := a.markTake(marker); err != nil {
		return move.TakeAnswer{}, err
	}

	if err := a.fault("hop-taking"); err != nil {
		return move.TakeAnswer{}, err
	}

	var (
		ans       = move.TakeAnswer{Move: b.Move, Node: here, Role: role, Sum: b.After, At: time.Now().UTC()}
		receipted bool
	)

	if err := a.hopTakeWork(ctx, b, repos, &ans, &receipted); err != nil {
		// As a move's take: a process that died cleans nothing (the next take or the cancel does), one that failed before its receipt
		// takes away what it made and puts the role down here, so that it goes on where it came from.
		if !died(err) && !receipted {
			if cerr := a.WithState(func(s *shift.Shift) error { return a.cleanupTake(s, marker) }); cerr != nil {
				err = fmt.Errorf("%w (and what the take made could not be taken away: %v; the cancel of the hop does)", err, cerr)
			}
		}

		return move.TakeAnswer{}, err
	}

	move.DropTakeRefs(ctx, b, repos)

	return ans, nil
}

// hopBundleRefusal checks a hop's bundle against the request and this node: the same hop and role, from the node the session proved, for
// this node, made from the crew file this node holds (a hop changes no file), and no move of the role off this node open here. Unlike a
// move, the crew's directory and namespace may differ between the two nodes (a node's own dir: and namespace: in nodes:): the
// conversation is placed for this node's own (transcript.Place rewrites its paths), and each task's repository is checked by itself.
func hopBundleRefusal(cr *crew.Crew, b move.Bundle, call mesh.HopCall, here string) error {
	layout, role := cr.Layout(), call.Role

	switch {
	case b.Hop == nil:
		return errors.New("the bundle is no hop's: a move's goes by role/take, from the owner's node")
	case b.Move != call.Move || b.Role != role:
		return errors.New("the bundle is of another hop or another role than the request")
	case b.From != call.Node:
		return fmt.Errorf("the bundle says it comes from %s, and %s sent it", b.From, call.Node)
	case b.To != here:
		return fmt.Errorf("the bundle is for %s, not %s", b.To, here)
	case role == cr.Dispatcher:
		return errors.New(role + " is the dispatcher and does not hop")
	case move.OpenID(layout, role) != "":
		return fmt.Errorf("%s has a move off this node open here (%s)", role, move.OpenID(layout, role))
	case cr.Sum() != b.Base:
		return fmt.Errorf("crew file differs: %s holds %s, the hop was made from %s: zmina crew push %s", here, txt.Short12(cr.Sum()),
			txt.Short12(b.Base), here)
	}

	return nil
}

// hopTranscriptPlaced checks that the conversation the hop resumes the role on was placed here by the hop's transfer: the same
// conversation, from the node the hop comes from, of the role.
func hopTranscriptPlaced(cr *crew.Crew, b move.Bundle, from string) error {
	done, err := peercli.TranscriptStage(cr).Receipt(b.Hop.Transfer)
	if err != nil {
		return err
	}

	switch {
	case done == nil:
		return fmt.Errorf("the conversation of %s (transfer %s) was not placed here: it is sent before the take", b.Role, b.Hop.Transfer)
	case done.Transfer.Session != b.Hop.Session || done.Transfer.From != from || done.Transfer.Role != b.Role:
		return fmt.Errorf("transfer %s placed here is another conversation (%s of %s from %s) than the hop's", b.Hop.Transfer,
			done.Transfer.Session, done.Transfer.Role, done.Transfer.From)
	}

	return nil
}

// hopTakeWork is the hop's take once it holds the lock and has written its marker: the git, then in one section of the state lock the
// record looked at again, the tasks, the role resumed, the receipt, and the record taken. receipted says the receipt was kept.
func (a *area) hopTakeWork(ctx context.Context, b move.Bundle, repos []string, ans *move.TakeAnswer, receipted *bool) error {
	if err := takeGit(ctx, b, repos); err != nil {
		return err
	}

	if err := a.fault("hop-taken-git"); err != nil {
		return err
	}

	return a.WithState(func(s *shift.Shift) error {
		layout, role := s.Crew.Layout(), b.Role

		if err := move.RefuseCancelled(layout, b.Move); err != nil {
			return err
		}

		cur, ok, err := s.Holder(role)
		if err != nil {
			return err
		}

		if !ok {
			return fmt.Errorf("%s does not roam here", role)
		}

		if why := hopHolderRefusal(cur, b.From, b.Hop.Epoch); why != "" {
			return errors.New(why)
		}

		taken, err := takeImport(s, b, "hop from "+b.From, repos, ans)
		if err != nil {
			return err
		}

		if err := a.fault("hop-taken-import"); err != nil {
			return err
		}

		// The role runs here from now on, as this command sees the crew: its start is the take's last check. The record is written
		// only after the receipt; a take that fails before it leaves the record as it was, and the role down.
		next := crew.Holder{Node: ans.Node, Epoch: b.Hop.Epoch + 1, Hop: b.Move}
		s.Crew.SetHolder(role, next)

		started, why, err := hopStart(s, role, b.Hop.Session, taken, hopArrival(s.Crew, b, taken, ans.Node))
		if err != nil {
			s.Crew.SetHolder(role, cur)

			return err
		}

		if err := a.fault("hop-started"); err != nil {
			return err
		}

		ans.Holder, ans.Started, ans.Why = &next, started, why

		if err := move.SaveReceipt(layout, *ans); err != nil {
			return err
		}

		*receipted = true

		if err := a.fault("hop-taken-flip"); err != nil {
			return err
		}

		if err := s.TakeHolder(role, next); err != nil {
			return err
		}

		if err := move.CloseTaking(layout, role); err != nil {
			return err
		}

		text := fmt.Sprintf("%s hopped here from %s (hop %s)", role, b.From, b.Move)
		if len(taken) > 0 {
			text += ": " + strings.Join(taken, ", ")
		}

		s.Log(role, "hop-taken", b.Move, text)

		if _, err := s.NoteOnce("hop-in/"+b.Move, "zmina", text, true); err != nil {
			s.Warn(fmt.Errorf("the dispatcher was not told of the hop: %w", err))
		}

		return nil
	})
}

// hopStart starts the role here on what the hop brought: resumed on its conversation, in its own directory (where the transcript placed
// it), with the tasks the take made handed to it; with no conversation, fresh on its tasks as a moved role starts. A role that brought
// neither is not started (its keep policy says whether the ticker does). A start that fails is the take's failure: before the receipt,
// the role goes on where it came from.
func hopStart(s *shift.Shift, role, session string, taken []string, arrival string) (bool, string, error) {
	rs := s.State.Role(role)
	rs.Held, rs.Broken = false, false

	ts, err := s.MoveTasks(taken)
	if err != nil {
		return false, "", err
	}

	ts = slices.DeleteFunc(ts, func(t task.Task) bool { return !t.State.Active() })

	switch {
	case session != "":
		if err := s.UpWith(role, shift.UpOptions{Resume: session, Dir: s.Crew.Roles[role].Dir}); err != nil {
			return false, "", fmt.Errorf("%s was not resumed here on its conversation: %w", role, err)
		}

		// Its first line here says where it is: queued before its tasks' packets, so it reads it first.
		if err := s.QueueFrom(role, arrival, shift.Facts{From: "zmina"}); err != nil {
			s.Warn(fmt.Errorf("%s was not told where it hopped to: %w", role, err))
		}

		var rest []string

		for _, t := range ts {
			if _, err := s.HandTask(role, t); err != nil {
				rest = append(rest, t.ID+": "+err.Error())
			}
		}

		return true, strings.Join(rest, "; "), nil
	case len(ts) > 0:
		started, why := s.StartMoved(ts)
		if !started {
			return false, "", fmt.Errorf("%s was not started here on its tasks: %s", role, why)
		}

		return true, why, nil
	}

	return false, role + " brought no conversation and no task, so it was not started: keep: always starts it here, any other seat with zmina up " + role, nil
}

// hopTaken answers a take of a hop that has its receipt: the same answer, with what the first take may have left finished.
func (a *area) hopTaken(ctx context.Context, call mesh.HopCall, rec move.TakeAnswer) (move.TakeAnswer, error) {
	cr, err := crew.Load(a.CrewPath())
	if err != nil {
		return move.TakeAnswer{}, err
	}

	release, err := move.Lock(cr.Layout(), call.Role, 0)
	if errors.Is(err, move.ErrBusy) {
		return move.TakeAnswer{}, fmt.Errorf("a take of hop %s is finishing here: the next beat asks again", call.Move)
	}

	if err != nil {
		return move.TakeAnswer{}, err
	}

	defer release()

	return a.hopTakenLocked(ctx, call, rec)
}

// hopTakenLocked is hopTaken under the move's lock: the record the receipt names is taken (unless a later one is here already), the
// marker goes, and the hop's private refs go from origin again if the first take could not take them.
func (a *area) hopTakenLocked(ctx context.Context, call mesh.HopCall, rec move.TakeAnswer) (move.TakeAnswer, error) {
	err := a.WithState(func(s *shift.Shift) error {
		if rec.Holder != nil {
			cur, ok, err := s.Holder(call.Role)
			if err != nil {
				return err
			}

			if ok && cur.Epoch < rec.Holder.Epoch {
				if err := s.TakeHolder(call.Role, *rec.Holder); err != nil {
					return err
				}
			}
		}

		if m, ok, err := move.OpenTaking(s.Crew.Layout(), call.Role); err != nil || !ok || m.ID != call.Move {
			return err
		}

		return move.CloseTaking(s.Crew.Layout(), call.Role)
	})
	if err != nil {
		return move.TakeAnswer{}, err
	}

	if b, err := move.ParseBundle(call.Payload); err == nil && b.Move == call.Move && b.Role == call.Role {
		if cr, err := crew.Load(a.CrewPath()); err == nil {
			b = hopRepos(b, move.Portable(cr.Dir))
		}

		repos := make([]string, len(b.Tasks))
		for i, bt := range b.Tasks {
			if bt.Repo != "" {
				repos[i] = move.Expand(bt.Repo)
			}
		}

		move.DropTakeRefs(ctx, b, repos)
	}

	return rec, nil
}

// hopPoll says how a take of the hop stands here: taken (with its receipt), taking (a take runs, or one was cut short and waits for
// the next take or the cancel), aborted (called off: no take of it runs here), or none (no take of it came).
func (a *area) hopPoll(ctx context.Context, call mesh.HopCall) (move.PollAnswer, error) {
	cr, err := crew.Load(a.CrewPath())
	if err != nil {
		return move.PollAnswer{}, err
	}

	layout := cr.Layout()

	if rec, ok, err := move.Receipt(layout, call.Move); err != nil {
		return move.PollAnswer{}, err
	} else if ok {
		if rec, err = a.hopTaken(ctx, call, rec); err != nil {
			return move.PollAnswer{State: move.StateTaking, Why: err.Error()}, nil
		}

		return move.PollAnswer{State: move.StateTaken, Taken: &rec}, nil
	}

	if m, ok, err := move.OpenTaking(layout, call.Role); err != nil {
		return move.PollAnswer{}, err
	} else if ok && m.ID == call.Move {
		return move.PollAnswer{State: move.StateTaking, Why: "a take of " + call.Move + " is running here, or was cut short"}, nil
	}

	if gone, err := move.Aborted(layout, call.Move); err != nil {
		return move.PollAnswer{}, err
	} else if gone {
		return move.PollAnswer{State: move.StateAborted, Why: "the hop was called off here"}, nil
	}

	return move.PollAnswer{State: move.StateNone, Why: "no take of " + call.Move + " came here"}, nil
}

// hopCancel calls a take of the hop off here, as a move's cancel does (move_serve.go moveCancel): a take that is done is said so (and
// finished), one that runs is said so, what one that was cut short made goes, and the tombstone of the hop is left so that no take of it
// runs afterwards. A take of the hop that another node began is not this sender's to call off.
func (a *area) hopCancel(ctx context.Context, call mesh.HopCall) (move.PollAnswer, error) {
	cr, err := crew.Load(a.CrewPath())
	if err != nil {
		return move.PollAnswer{}, err
	}

	layout := cr.Layout()

	if rec, ok, err := move.Receipt(layout, call.Move); err != nil {
		return move.PollAnswer{}, err
	} else if ok {
		if rec, err = a.hopTaken(ctx, call, rec); err != nil {
			return move.PollAnswer{State: move.StateTaking, Why: err.Error()}, nil
		}

		return move.PollAnswer{State: move.StateTaken, Taken: &rec}, nil
	}

	if m, ok, err := move.OpenTaking(layout, call.Role); err != nil {
		return move.PollAnswer{}, err
	} else if ok && m.ID == call.Move && m.From != call.Node {
		return move.PollAnswer{}, fmt.Errorf("the take of %s here came from %s, not %s", call.Move, m.From, call.Node)
	}

	return a.moveCancel(mesh.MoveCall{Crew: call.Crew, Role: call.Role, Action: "cancel", Move: call.Move, By: "hop " + call.Node})
}

// hopArrival is the line a role resumed here by a hop reads first: where it is now and where it came from, its directory here, what
// the crew file says this node has, what of its kit does not resolve here, the tasks it brought under their ids here, and the way back.
func hopArrival(cr *crew.Crew, b move.Bundle, taken []string, here string) string {
	r := cr.Roles[b.Role]

	var out strings.Builder

	fmt.Fprintf(&out, "[zmina] You hopped here from %s (hop %s): you are on %s now, and this conversation goes on here. Your directory "+
		"here is %s; a path of %s in this conversation may not be here.", b.From, b.Move, here, r.Dir, b.From)

	if has := cr.HasOf(here); has != "" {
		fmt.Fprintf(&out, " %s has: %s.", here, has)
	}

	if r.Kit != nil {
		var missing []string

		for _, m := range kit.Resolve(cr.KitRoots(), cr.KitNames(r)).Missing {
			missing = append(missing, m.Kind+" "+m.Name)
		}

		if len(missing) > 0 {
			fmt.Fprintf(&out, " Not here, of your kit: %s.", strings.Join(missing, ", "))
		}
	}

	if len(taken) > 0 {
		var ts []string

		for i, id := range taken {
			if i < len(b.Tasks) {
				id += " (was " + b.From + "/" + b.Tasks[i].ID + ")"
			}

			ts = append(ts, id)
		}

		fmt.Fprintf(&out, " Your tasks here: %s.", strings.Join(ts, ", "))
	}

	fmt.Fprintf(&out, " Back: zmina seat hop %s.", b.From)

	return out.String()
}

// hopRepos is b with each task's repository that lies under the source's crew directory (b.Dir) moved under this node's, dir, both
// home-relative: a repository is the same one under the crew's directory wherever that is. Any other path stays as it was.
func hopRepos(b move.Bundle, dir string) move.Bundle {
	if b.Dir == "" || dir == "" || b.Dir == dir {
		return b
	}

	tasks := slices.Clone(b.Tasks)

	for i := range tasks {
		if rest, ok := strings.CutPrefix(tasks[i].Repo, b.Dir); ok && (rest == "" || strings.HasPrefix(rest, "/")) {
			tasks[i].Repo = dir + rest
		}
	}

	b.Tasks = tasks

	return b
}
