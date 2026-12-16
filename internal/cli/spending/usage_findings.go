package spending

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/usage"
)

// printFindings says what share of the verified findings was held back from the authors, by verdict and by reviewer.
func printFindings(out io.Writer, reviews []usage.Review, manyCrews bool) {
	if len(reviews) == 0 {
		return
	}

	var (
		verified, total, held, unverified, unsent int
		reviewers                                 []string
	)

	kinds := map[string]int{}
	byTotal, byHeld := map[string]int{}, map[string]int{}

	for _, r := range reviews {
		if r.Outcome == task.VerifyUnverified {
			unverified++
			unsent += r.Findings

			continue
		}

		who := r.Reviewer
		if manyCrews {
			who = crewLabel(r.Node, r.Crew) + "/" + who
		}

		if _, ok := byTotal[who]; !ok {
			reviewers = append(reviewers, who)
		}

		n := 0
		for k, v := range r.Held {
			kinds[k] += v
			n += v
		}

		verified++
		total += r.Findings
		held += n
		byTotal[who] += r.Findings
		byHeld[who] += n
	}

	var line strings.Builder

	line.WriteString("\nReview findings: ")

	if verified > 0 {
		fmt.Fprintf(&line, "%d in %d verified %s, %d held back (%d%%)", total, verified, txt.Plural(verified, "reject", "rejects"), held,
			held*100/max(total, 1))

		var parts []string

		for _, k := range task.FindingVerdicts {
			if kinds[k] > 0 {
				parts = append(parts, fmt.Sprintf("%s %d", k, kinds[k]))
			}
		}

		if len(parts) > 0 {
			line.WriteString(": " + strings.Join(parts, ", "))
		}
	}

	if unverified > 0 {
		if verified > 0 {
			line.WriteString("; ")
		}

		fmt.Fprintf(&line, "unverified %d %s (%d findings sent as written)", unverified, txt.Plural(unverified, "reject", "rejects"), unsent)
	}

	if len(reviewers) > 0 {
		slices.Sort(reviewers)

		parts := make([]string, 0, len(reviewers))
		for _, who := range reviewers {
			parts = append(parts, fmt.Sprintf("%s %d/%d", who, byHeld[who], byTotal[who]))
		}

		line.WriteString("; held back by reviewer: " + strings.Join(parts, ", "))
	}

	fmt.Fprintln(out, line.String()+".")
}
