package rulework

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rule"
)

// RuleCrewSyncAsk puts the crew-sync rule on a crew push ask, in the mode the crew file gives the kind as it reads now (readRule), and
// says what to tell the asker: the kind is off (an ordinary crew push ask) or set on and read as shadow.
func RuleCrewSyncAsk(c *crew.Crew, ask *asks.Ask) string {
	r := ReadRule(c, rule.KindCrewSync)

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

// CrewSideOf is a crew file as node reads it, for the rule: every role and whether node runs it, the crew's own keys a push leaves
// as they are, and every other key but the harmless ones. Nil and why when the file does not load on node and on every node it
// lists.
func CrewSideOf(dir string, raw []byte, node string) (*rule.CrewSide, string) {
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
