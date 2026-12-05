package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/rule"
)

// The crew-sync rule (see Typed asks in shadow and A kind on in skill.md): a crew push asked of the owner (todo add --rule crew-sync
// --action crew-push <node>) carries a rule; the rules pass reads the ask's two files, the one this node sends and the one the node
// holds as the ask kept it, and asks the node for the sum of its file now. In shadow nothing is signed or pushed by the rule: the
// owner's yes through a plugin is the only one that pushes. On, a yes of the rule runs the push the ask holds, once, signed with
// owner.key, as his yes would (crewSyncTake).

// ruleCrewSyncAsk puts the crew-sync rule on a crew push ask, in the mode the crew file gives the kind as it reads now (readRule), and
// says what to tell the asker: the kind is off (an ordinary crew push ask) or set on and read as shadow.
func ruleCrewSyncAsk(c *crew.Crew, ask *asks.Ask) string {
	r := readRule(c, rule.KindCrewSync)

	switch {
	case r.Mode == crew.RuleOff:
		return "rules: crew-sync is off in the crew file: asked as any crew push, no rule ran"
	case r.Mode == crew.RuleOn:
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
// as they are, and every key that gives access. Nil and why when the file does not load on node and on every node it lists.
func crewSideOf(dir string, raw []byte, node string) (*rule.CrewSide, string) {
	c, err := crew.CheckPushed(dir, raw, node)
	if err != nil {
		return nil, err.Error()
	}

	keys, err := crewSyncKeys(raw)
	if err != nil {
		return nil, err.Error()
	}

	side := &rule.CrewSide{Roles: map[string]rule.SideRole{}, Keys: keys, Access: map[string]string{}}
	dispatcherOn := c.DispatcherNodes()

	for name, r := range c.Roles {
		sr := rule.SideRole{On: c.PlacedOn(r, node), Places: strings.Join(c.PlacesOf(r), ","), Instances: max(r.Instances, 1)}
		if name == c.Dispatcher {
			sr.On, sr.Places = slices.Contains(dispatcherOn, node), strings.Join(dispatcherOn, ",")
		}

		side.Roles[name] = sr

		access(side.Access, "roles."+name+".", map[string]any{"sandbox": r.Sandbox, "approval_policy": r.ApprovalPolicy,
			"args": r.Args, "builtin": r.Builtin, "profile": r.Profile, "codex_home": r.CodexHome})
	}

	var notify any
	if len(c.Notify.Argv) > 0 || c.Notify.Shell != "" {
		notify = c.Notify
	}

	access(side.Access, "", map[string]any{"notify": notify, "namespace": c.Namespace, "claude": c.Claude, "codex": c.Codex})

	for _, p := range c.Plugins {
		actions := slices.Clone(p.Actions)
		slices.Sort(actions)
		access(side.Access, "plugins."+p.Name+".", map[string]any{"actions": actions, "run": p.Run})
	}

	return side, ""
}

// access writes each key that is set, under prefix, in one canonical form: a string quoted, anything else as JSON.
func access(into map[string]string, prefix string, keys map[string]any) {
	for k, v := range keys {
		switch v := v.(type) {
		case nil:
		case string:
			if v != "" {
				into[prefix+k] = strconv.Quote(v)
			}
		case []string:
			if len(v) > 0 {
				into[prefix+k] = canonical(v)
			}
		default:
			into[prefix+k] = canonical(v)
		}
	}
}

// crewSyncKeys is the value of each of the crew's own keys a push leaves as they are, as the file writes it (comments and layout
// aside), read from the top of the file.
func crewSyncKeys(raw []byte) (map[string]string, error) {
	var top map[string]any
	if err := yaml.Unmarshal(raw, &top); err != nil {
		return nil, fmt.Errorf("crew: %w", err)
	}

	out := map[string]string{}

	for _, k := range rule.CrewSyncKeys {
		if v, ok := top[k]; ok {
			out[k] = canonical(v)
		}
	}

	return out, nil
}

// canonical is a value as JSON (maps with their keys in order), or as Go prints it when it has no JSON form.
func canonical(v any) string {
	if b, err := json.Marshal(v); err == nil {
		return string(b)
	}

	return fmt.Sprintf("%#v", v)
}
