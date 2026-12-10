package usage

import (
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/task"
)

// Review is a review that rejected under auto_review's verify, closed in the window, and what became of its findings:
// how many it had, how many reached the author, and the held-back ones counted by verdict.
type Review struct {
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

// Findings reads the crews' review tasks for the rejects whose findings were verified (or could not be) since a time.
func Findings(crews []Crew, node string, since time.Time) []Review {
	var out []Review

	for _, uc := range crews {
		c, err := crew.Load(uc.Path)
		if err != nil {
			continue
		}

		all, err := (&task.Store{Dir: c.Layout().Tasks(), Rename: c.Canonical}).All()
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

			u := Review{Node: node, Crew: uc.Key, Review: t.ID, Reviewer: route.Base(t.Role), At: t.Closed.At,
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
