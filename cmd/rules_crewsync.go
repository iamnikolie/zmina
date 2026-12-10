package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/rule"
)

// The crew-sync rule (see Typed asks in shadow and A kind on in the skill reference): a crew push asked of the owner (todo add --rule crew-sync
// --action crew-push <node>) carries a rule; the rules pass reads the ask's two files, the one this node sends and the one the node
// holds as the ask kept it, and asks the node for the sum of its file now. In shadow nothing is signed or pushed by the rule: the
// owner's yes through a plugin is the only one that pushes. On, a yes of the rule runs the push the ask holds, once, signed with
// owner.key, as his yes would (crewSyncTake).

// ruleCrewSyncAsk puts the crew-sync rule on a crew push ask, in the mode the crew file gives the kind as it reads now (readRule), and
// says what to tell the asker: the kind is off (an ordinary crew push ask) or set on and read as shadow.
func ruleCrewSyncAsk(c *crew.Crew, ask *asks.Ask) string {
	r := readRule(c, rule.KindCrewSync)

	switch r.Mode {
	case crew.RuleOff:
		return "rules: crew-sync is off in the crew file: asked as any crew push, no rule ran"
	case crew.RuleOn:
		ask.Rule = &asks.Rule{Kind: rule.KindCrewSync, Mode: asks.RuleOn}

		return ""
	}

	ask.Rule = &asks.Rule{Kind: rule.KindCrewSync, Mode: asks.RuleShadow}

	if r.File == crew.RuleOn {
		return "rules: crew-sync is on in the crew file, read as shadow: " + r.Why
	}

	return ""
}

// crewSyncFacts gathers the crew-sync rule's facts of a crew push ask: the asker's marks, both files as the node reads them, and both
// files' sums now. A fact it cannot gather stays unset, and an unset fact never holds.
func (a *app) crewSyncFacts(ctx context.Context, c *crew.Crew, ask asks.Ask) rule.CrewSyncFacts {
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
		f.Sent, f.SentWhy = crewSideOf(dir, raw, act.Node)
	}

	if act.TargetFile != nil && crew.SumOf(act.TargetFile) == act.Target {
		f.There, f.ThereWhy = crewSideOf(dir, act.TargetFile, act.Node)
	} else {
		f.ThereWhy = "the ask does not hold the file of its target sum"
	}

	f.TargetNow = a.targetNow(ctx, *act, raw)

	return f
}

// targetNow is the sum of the file the node holds now, as the node tells it to a request based on no file (crew pull's: it writes
// nothing); empty when it does not answer. Once a yes pushed the ask, the node took a push based on the ask's target: that was
// its file then, and the file there now is the one pushed.
func (a *app) targetNow(ctx context.Context, act asks.Action, raw []byte) string {
	if strings.HasPrefix(act.Result, "pushed") {
		return act.Target
	}

	if raw == nil {
		return ""
	}

	me, err := openNode()
	if err != nil {
		return ""
	}

	ctx, cancel := context.WithTimeout(ctx, peerActTimeout)
	defer cancel()

	res, err := me.CrewPut(ctx, a.meshTransport(), act.Node, mesh.TerminalRequest{Crew: act.Crew, Payload: raw, Base: pullBase})

	var conflict *mesh.CrewConflict

	switch {
	case errors.As(err, &conflict):
		return conflict.Have
	case err == nil && res.Status == mesh.PutSame:
		return res.Sum
	}

	return ""
}

// crewSideOf is a crew file as node reads it, for the rule: every role and whether node runs it, the crew's own keys a push leaves
// as they are, and every other key but the harmless ones. Nil and why when the file does not load on node and on every node it
// lists.
func crewSideOf(dir string, raw []byte, node string) (*rule.CrewSide, string) {
	c, err := crew.CheckPushed(dir, raw, node)
	if err != nil {
		return nil, err.Error()
	}

	keys, other, err := crewSyncValues(raw)
	if err != nil {
		return nil, err.Error()
	}

	side := &rule.CrewSide{Roles: map[string]rule.SideRole{}, Keys: keys, Other: other}
	dispatcherOn := c.DispatcherNodes()

	for name, r := range c.Roles {
		sr := rule.SideRole{On: c.PlacedOn(r, node), Places: strings.Join(c.PlacesOf(r), ","), Instances: max(r.Instances, 1)}
		if name == c.Dispatcher {
			sr.On, sr.Places = slices.Contains(dispatcherOn, node), strings.Join(dispatcherOn, ",")
		}

		side.Roles[name] = sr
	}

	return side, ""
}

// crewSyncValues reads the top of the file as written (comments and layout aside): the value of each of the crew's own keys a push
// leaves as they are, and of every other key but the harmless ones, a role's under roles.<name>.<key>, each in one canonical form.
// It reads the file's words, not the crew zmina makes of them, so a key zmina gained after this rule is compared too.
func crewSyncValues(raw []byte) (keys, other map[string]string, err error) {
	var top map[string]any
	if err := yaml.Unmarshal(raw, &top); err != nil {
		return nil, nil, fmt.Errorf("crew: %w", err)
	}

	keys, other = map[string]string{}, map[string]string{}
	own, harmless, harmlessRole := rule.CrewSyncKeys(), rule.CrewSyncHarmless(), rule.CrewSyncHarmlessRole()

	for k, v := range top {
		switch {
		case slices.Contains(own, k):
			keys[k] = canonical(v)
		case k == "roles":
			roles, _ := v.(map[string]any)
			for name, rv := range roles {
				role, _ := rv.(map[string]any)
				for rk, x := range role {
					if !slices.Contains(harmlessRole, rk) {
						other["roles."+name+"."+rk] = canonical(x)
					}
				}
			}

			if roles == nil && v != nil {
				other["roles"] = canonical(v)
			}
		case !slices.Contains(harmless, k):
			other[k] = canonical(v)
		}
	}

	return keys, other, nil
}

// canonical is a value as JSON (maps with their keys in order), or as Go prints it when it has no JSON form.
func canonical(v any) string {
	if b, err := json.Marshal(v); err == nil {
		return string(b)
	}

	return fmt.Sprintf("%#v", v)
}
