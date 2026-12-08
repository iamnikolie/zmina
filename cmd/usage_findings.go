package cmd

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/task"
)

// usageReview is a review that rejected under auto_review's verify, closed in the window, and what became of its findings:
// how many it had, how many reached the author, and the held-back ones counted by verdict.
type usageReview struct {
	Node     string         `json:"node,omitempty"`
	Crew     string         `json:"crew"`
	Review   string         `json:"review"`
	Reviewer string         `json:"reviewer"`
	At       time.Time      `json:"at"`
	Outcome  string         `json:"outcome"`
	Findings int            `json:"findings"`
	Sent     int            `json:"sent"`
	Held     map[string]int `json:"held,omitempty"`
}

// usageFindings reads the crews' review tasks for the rejects whose findings were verified (or could not be) since a time.
func usageFindings(crews []uiCrew, node string, since time.Time) []usageReview {
	var out []usageReview

	for _, uc := range crews {
		c, err := crew.Load(uc.Path)
		if err != nil {
			continue
		}

		all, err := taskStore(c).All()
		if err != nil {
			continue
		}

		for _, t := range all {
			r := t.Review
			if r == nil || r.Verify == nil || r.Verify.Outcome == "" || t.Closed == nil || t.Closed.At.Before(since) {
				continue
			}

			// A pass with no verify task verified nothing: its only finding named a planted defect (review_plant.go).
			if r.Verify.Outcome == task.VerifyPass && r.Verify.Task == "" {
				continue
			}

			u := usageReview{Node: node, Crew: uc.Key, Review: t.ID, Reviewer: route.Base(t.Role), At: t.Closed.At,
				Outcome: r.Verify.Outcome, Findings: r.Verify.Findings, Sent: len(r.Verify.Sent)}

			// Unverified findings all went to the author as written.
			if r.Verify.Outcome == task.VerifyUnverified {
				u.Sent = r.Verify.Findings
			}

			for _, h := range r.Verify.Held {
				if u.Held == nil {
					u.Held = map[string]int{}
				}

				u.Held[h.Verdict]++
			}

			out = append(out, u)
		}
	}

	return out
}

// printFindings says what share of the verified findings was held back from the authors, by verdict and by reviewer.
func printFindings(out io.Writer, reviews []usageReview, manyCrews bool) {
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
		fmt.Fprintf(&line, "%d in %d verified %s, %d held back (%d%%)", total, verified, plural(verified, "reject", "rejects"), held,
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

		fmt.Fprintf(&line, "unverified %d %s (%d findings sent as written)", unverified, plural(unverified, "reject", "rejects"), unsent)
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
