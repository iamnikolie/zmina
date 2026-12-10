package todoflow

import (
	"fmt"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// BudgetAsk holds a question a role puts to the owner itself against its role's ask_budget: it marks the ask as counted
// (asks.Ask.Budgeted) and, when the role has put as many in the last 7 days as its budget allows, refuses a look with
// what to do instead. A decide always goes, counted. What it says beside the refusal (the last question left, a
// decide past the budget) comes back as said. It is the budget of the role whose session asks (By), whatever role --from
// names; the owner's hand, a question to a lead and a typed ask are none of this (the caller passes none of the last two).
func BudgetAsk(s *shift.Shift, ask *asks.Ask) (said string, err error) {
	// Only a role of this crew spends a budget: the owner's hand, a session of another crew and a name the crew does not
	// know ask as before.
	role := route.Base(s.Crew.Canonical(ask.By))

	r, err := s.Crew.Role(role)
	if err != nil {
		return "", nil //nolint:nilerr // a name the crew does not know has no budget, and its question goes as before
	}

	ask.Budgeted = true

	if r.AskBudgetLimit() == 0 {
		return "", nil
	}

	limit := r.AskBudgetLimit()

	all, _, err := askStore(s.Crew).Scan()
	if err != nil {
		return "", err
	}

	asked, lapsed := asks.Spent(all, role, s.Now(), func(n string) string { return route.Base(s.Crew.Canonical(n)) })

	switch {
	case asked < limit-1:
		return "", nil
	case asked == limit-1:
		return fmt.Sprintf("the last of %s's %d questions to the owner in 7 days (ask_budget)", role, limit), nil
	case ask.Class == asks.Decide:
		return fmt.Sprintf("%s is past its ask_budget (%d in 7 days): a question only the owner may settle goes all the same",
			role, limit), nil
	}

	wasted := ""
	if lapsed > 0 {
		wasted = fmt.Sprintf(" (%d of its questions lapsed unanswered)", lapsed)
	}

	s.Log(role, "ask-over-budget", ask.Task, fmt.Sprintf("%d of %d in 7 days: %s", asked, limit, txt.Clip(ask.Text, 120)))

	return "", fmt.Errorf("%s has put %d %s to the owner in 7 days%s, its ask_budget is %d: decide it yourself and "+
		"record it (zmina todo decided \"<what you decided>\" --reason \"<why>\"), or take it to the dispatcher (zmina send %s "+
		"--when-idle …); a question only the owner may settle, now, goes with --decide", role, asked,
		txt.Plural(asked, "question", "questions"), wasted, limit, s.Crew.Dispatcher)
}
