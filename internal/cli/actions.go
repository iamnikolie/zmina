package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
)

// PushSetup is what a push from an ask sends and through what: this node, the crew's key there, this node's file.
type PushSetup struct {
	Me  *mesh.Node
	Key string
	Raw []byte
}

// ActionSetup checks what crew push checks before it sends anything, for a push to target: the owner's node, a node of this
// crew's nodes: that is not this one and has said crew_sync, a file within the cap that loads for every node, and the crew's key.
func (a *App) ActionSetup(target string) (PushSetup, error) {
	cr, err := a.LoadCrew()
	if err != nil {
		return PushSetup{}, err
	}

	me, err := OpenNode()
	if err != nil {
		return PushSetup{}, err
	}

	if !me.HoldsOwnerKey() {
		return PushSetup{}, errors.New("a crew push is signed with owner.key, which only the owner's node holds: it is asked and run there")
	}

	switch {
	case !cr.Spread():
		return PushSetup{}, errors.New("this crew's file declares no nodes:, so there is nothing to push")
	case target == me.Name:
		return PushSetup{}, fmt.Errorf("%s is this node", target)
	case !cr.HasNode(target):
		return PushSetup{}, fmt.Errorf("%s is not one of nodes: (%s)", target, strings.Join(cr.NodeNames(), ", "))
	}

	if why := CrewSyncRefusal(PeerOf(me, target)); why != "" {
		return PushSetup{}, errors.New(why)
	}

	raw, err := os.ReadFile(cr.Path)
	if err != nil {
		return PushSetup{}, fmt.Errorf("crew: %w", err)
	}

	if len(raw) > mesh.CrewFileMax {
		return PushSetup{}, fmt.Errorf("the crew file is %d bytes: a push carries at most %d", len(raw), mesh.CrewFileMax)
	}

	key, err := a.PushKey()
	if err != nil {
		return PushSetup{}, err
	}

	if _, err := crew.CheckPushed(filepath.Dir(cr.Path), raw, target); err != nil {
		return PushSetup{}, fmt.Errorf("this crew's file is not sent: %w", err)
	}

	return PushSetup{Me: me, Key: key, Raw: raw}, nil
}

// MeshTransport is how this node reaches a peer: ssh, or the test's pipes.
func (a *App) MeshTransport() mesh.Transport {
	if a.PushTransport != nil {
		return a.PushTransport
	}

	return mesh.Exec{}
}

// ActionRun is a yes the checks let through: the ask, its action, and what to send.
type ActionRun struct {
	ID, Via, Task string
	Act           asks.Action
	Set           PushSetup
}

// ActionWhy is what a yes to the crew push act is run with, and why it cannot be run ("" when it can): what crew push checks before
// it sends (actionSetup), then the ask's files against this node's now: the crew, this node's file the one the yes was given to, the
// target file the one of its sum, the diff the one of the files and whole.
func (a *App) ActionWhy(act asks.Action) (PushSetup, string) {
	set, err := a.ActionSetup(act.Node)

	switch {
	case err != nil:
		return set, err.Error()
	case set.Key != act.Crew:
		return set, fmt.Sprintf("the ask is for crew %s, this is %s", act.Crew, set.Key)
	case crew.SumOf(set.Raw) != act.Source:
		return set, fmt.Sprintf("drift: this node's file is %s now, not %s the yes was given to", txt.Short12(crew.SumOf(set.Raw)),
			txt.Short12(act.Source))
	case crew.SumOf(act.TargetFile) != act.Target:
		return set, "the ask does not hold together: its target file is not the one of its sum"
	}

	switch diff, whole := todoflow.ActionDiff(act.Node, act.Crew, act.TargetFile, set.Raw); {
	case diff != act.Diff:
		return set, "the ask does not hold together: its diff is not the one of its files"
	case !whole:
		return set, "the diff of its files is not whole (too different to show line by line, a character it could not show, or too " +
			"long): zmina crew push " + act.Node + " in a terminal"
	}

	return set, ""
}

// ActionPush sends the file once and says how it ended: pushed, refused (the file there is not the one the owner saw replaced:
// nothing written, with the difference against the file there now), or failed.
func (a *App) ActionPush(ctx context.Context, run *ActionRun) (result, diff string) {
	ctx, cancel := context.WithTimeout(ctx, PeerActTimeout)
	defer cancel()

	act, set := run.Act, run.Set

	res, err := set.Me.CrewPut(ctx, a.MeshTransport(), act.Node, mesh.TerminalRequest{Crew: act.Crew, Payload: set.Raw, Base: act.Target})

	var conflict *mesh.CrewConflict

	switch {
	case errors.As(err, &conflict):
		if conflict.Current != nil {
			diff, _ = todoflow.ActionDiff(act.Node, act.Crew, conflict.Current, set.Raw)
		}

		return fmt.Sprintf("refused: drift: %s's file is %s now, not %s the yes was given to; nothing was written", act.Node,
			txt.Short12(txt.OrNone(conflict.Have)), txt.Short12(act.Target)), diff
	case err != nil:
		return "failed: " + mesh.Plain(err.Error()), ""
	case res.Sum != crew.SumOf(set.Raw):
		return fmt.Sprintf("failed: %s answers that it holds %s after the push, which is not the file sent (%s)", act.Node, txt.Short12(res.Sum),
			txt.Short12(crew.SumOf(set.Raw))), ""
	}

	for _, w := range res.Warnings {
		fmt.Fprintf(a.Err, "zmina: warning: %s: %s\n", act.Node, mesh.Plain(w))
	}

	if err := set.Me.MarkPushed(act.Node, act.Crew, res.Sum); err != nil {
		fmt.Fprintf(a.Err, "zmina: warning: the sum of the file now on %s could not be kept (%v): the next push to it asks for --base\n", act.Node, err)
	}

	return PushedLine(act.Node, act.Crew, res), ""
}

// ActionInFlight is how long an action whose yes is being run (asks.ActionPushing) may stand so before a plugin is told
// of the ask as it stands (a push that never came back: its process was killed).
const ActionInFlight = 3 * PeerActTimeout
