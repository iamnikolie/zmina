package usage

import (
	"maps"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/route"
)

// Ask is what a role's questions to the owner came to in the 7 days its ask_budget counts: how many it put to him
// itself, how many of them lapsed unanswered (spent for nothing), and its budget (0: none).
type Ask struct {
	Node   string `json:"node,omitempty"`
	Crew   string `json:"crew"`
	Role   string `json:"role"`
	Asked  int    `json:"asked"`
	Lapsed int    `json:"lapsed,omitempty"`
	Budget int    `json:"budget,omitempty"`
}

// Asks is each role's spend of its ask_budget now, crew by crew: every role that asked the owner in the last 7 days or
// had a question lapse in them, and every role with a budget, at 0 when it asked nothing. It is the budget's week whatever window usage is asked for.
func Asks(crews []Crew, node string, now time.Time) []Ask {
	var out []Ask

	for _, uc := range crews {
		c, err := crew.Load(uc.Path)
		if err != nil {
			continue
		}

		all, _, err := (&asks.Store{Dir: c.Layout().Asks(), Rename: c.Canonical}).Scan()
		if err != nil {
			continue
		}

		base := func(n string) string { return route.Base(c.Canonical(n)) }

		roles := map[string]bool{}

		for _, a := range all {
			if asked, wasted := a.InBudgetWeek(now); asked || wasted {
				roles[base(a.By)] = true
			}
		}

		for name, r := range c.Roles {
			if r.AskBudgetLimit() > 0 {
				roles[name] = true
			}
		}

		for _, role := range slices.Sorted(maps.Keys(roles)) {
			asked, lapsed := asks.Spent(all, role, now, base)

			u := Ask{Node: node, Crew: uc.Key, Role: role, Asked: asked, Lapsed: lapsed}
			if r, err := c.Role(role); err == nil {
				u.Budget = r.AskBudgetLimit()
			}

			out = append(out, u)
		}
	}

	return out
}
