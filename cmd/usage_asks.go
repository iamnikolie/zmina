package cmd

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/route"
)

// usageAsk is what a role's questions to the owner came to in the 7 days its ask_budget counts: how many it put to him
// itself, how many of them lapsed unanswered (spent for nothing), and its budget (0: none).
type usageAsk struct {
	Node   string `json:"node,omitempty"`
	Crew   string `json:"crew"`
	Role   string `json:"role"`
	Asked  int    `json:"asked"`
	Lapsed int    `json:"lapsed,omitempty"`
	Budget int    `json:"budget,omitempty"`
}

// usageAsks is each role's spend of its ask_budget now, crew by crew: every role that asked the owner in the last 7 days or
// had a question lapse in them, and every role with a budget, at 0 when it asked nothing. It is the budget's week whatever window usage is asked for.
func usageAsks(crews []uiCrew, node string, now time.Time) []usageAsk {
	var out []usageAsk

	for _, uc := range crews {
		c, err := crew.Load(uc.Path)
		if err != nil {
			continue
		}

		all, _, err := askStore(c).Scan()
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

			u := usageAsk{Node: node, Crew: uc.Key, Role: role, Asked: asked, Lapsed: lapsed}
			if r, err := c.Role(role); err == nil {
				u.Budget = r.AskBudgetLimit()
			}

			out = append(out, u)
		}
	}

	return out
}

// printAsks says how many questions each role put to the owner in the last 7 days, against its ask_budget where it has one,
// and how many of them lapsed unanswered; the most asked first. Nothing when no role asked and none has a budget.
func printAsks(out io.Writer, as []usageAsk, manyCrews bool) {
	if len(as) == 0 {
		return
	}

	as = slices.Clone(as)
	slices.SortStableFunc(as, func(a, b usageAsk) int { return b.Asked - a.Asked })

	parts := make([]string, 0, len(as))

	for _, a := range as {
		key := a.Role
		if manyCrews {
			key = crewLabel(a.Node, a.Crew) + " " + a.Role
		}

		part := fmt.Sprintf("%s %d", key, a.Asked)
		if a.Budget > 0 {
			part += fmt.Sprintf(" of %d", a.Budget)
		}

		if a.Lapsed > 0 {
			part += fmt.Sprintf(" (%d lapsed unanswered)", a.Lapsed)
		}

		parts = append(parts, part)
	}

	fmt.Fprintf(out, "\nAsks to the owner, last 7 days: %s.\n", strings.Join(parts, ", "))
}
