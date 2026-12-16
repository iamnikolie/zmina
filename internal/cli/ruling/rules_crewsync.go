package ruling

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewpush"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
)

// The crew-sync rule (see Typed asks in shadow and A kind on in the skill reference): a crew push asked of the owner (todo add --rule crew-sync
// --action crew-push <node>) carries a rule; the rules pass reads the ask's two files, the one this node sends and the one the node
// holds as the ask kept it, and asks the node for the sum of its file now. In shadow nothing is signed or pushed by the rule: the
// owner's yes through a plugin is the only one that pushes. On, a yes of the rule runs the push the ask holds, once, signed with
// owner.key, as his yes would (crewSyncTake).

// crewSyncFacts gathers the crew-sync rule's facts of a crew push ask: the asker's marks, both files as the node reads them, and both
// files' sums now. A fact it cannot gather stays unset, and an unset fact never holds.
func (a *area) crewSyncFacts(ctx context.Context, c *crew.Crew, ask asks.Ask) rule.CrewSyncFacts {
	f := rule.CrewSyncFacts{Decide: ask.Class == asks.Decide, Security: ask.Security}

	act := ask.Action
	if act == nil || act.Kind != asks.ActionCrewPush {
		f.SentWhy, f.ThereWhy = "the ask is no crew push", "the ask is no crew push"

		return f
	}

	f.Node, f.Source, f.Target = act.Node, act.Source, act.Target
	dir := filepath.Dir(c.Path)

	raw, err := os.ReadFile(c.Path)
	if err != nil {
		f.SentWhy = err.Error()
	} else {
		f.SourceNow = crew.SumOf(raw)
		f.Sent, f.SentWhy = rulework.CrewSideOf(dir, raw, act.Node)
	}

	if act.TargetFile != nil && crew.SumOf(act.TargetFile) == act.Target {
		f.There, f.ThereWhy = rulework.CrewSideOf(dir, act.TargetFile, act.Node)
	} else {
		f.ThereWhy = "the ask does not hold the file of its target sum"
	}

	f.TargetNow = a.targetNow(ctx, *act, raw)

	return f
}

// targetNow is the sum of the file the node holds now, as the node tells it to a request based on no file (crew pull's: it writes
// nothing); empty when it does not answer. Once a yes pushed the ask, the node took a push based on the ask's target: that was
// its file then, and the file there now is the one pushed.
func (a *area) targetNow(ctx context.Context, act asks.Action, raw []byte) string {
	if strings.HasPrefix(act.Result, "pushed") {
		return act.Target
	}

	if raw == nil {
		return ""
	}

	me, err := localnode.Open()
	if err != nil {
		return ""
	}

	ctx, cancel := context.WithTimeout(ctx, peercli.PeerActTimeout)
	defer cancel()

	res, err := me.CrewPut(ctx, a.MeshTransport(), act.Node, mesh.TerminalRequest{Crew: act.Crew, Payload: raw, Base: crewpush.PullBase})

	var conflict *mesh.CrewConflict

	switch {
	case errors.As(err, &conflict):
		return conflict.Have
	case err == nil && res.Status == mesh.PutSame:
		return res.Sum
	}

	return ""
}
