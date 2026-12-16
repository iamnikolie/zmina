package spending

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/usage"
)

// printAsks says how many questions each role put to the owner in the last 7 days, against its ask_budget where it has one,
// and how many of them lapsed unanswered; the most asked first. Nothing when no role asked and none has a budget.
func printAsks(out io.Writer, as []usage.Ask, manyCrews bool) {
	if len(as) == 0 {
		return
	}

	as = slices.Clone(as)
	slices.SortStableFunc(as, func(a, b usage.Ask) int { return b.Asked - a.Asked })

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
