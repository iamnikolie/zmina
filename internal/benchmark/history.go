// Package benchmark measures matched work. Observed tasks and controlled
// identical-input trials are reported separately.
package benchmark

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/task"
)

type History struct {
	Terminal     int      `json:"terminal"`
	Unattributed int      `json:"unattributed"`
	Mixed        int      `json:"mixed"`
	Unmatched    int      `json:"unmatched"`
	Matched      int      `json:"matched"`
	Rows         []Row    `json:"rows"`
	Problems     []string `json:"problems,omitempty"`
}

type Row struct {
	VerifiedReviews   int     `json:"verified_reviews"`
	VerifiedFindings  int     `json:"verified_findings"`
	ForwardedFindings int     `json:"forwarded_findings"`
	Stratum           string  `json:"stratum"`
	Role              string  `json:"role"`
	Model             string  `json:"model"`
	Tasks             int     `json:"tasks"`
	Done              int     `json:"done"`
	Checked           int     `json:"checked"`
	Reached           int     `json:"reached"`
	Minutes           float64 `json:"total_minutes"`
	Cost              float64 `json:"priced_dollars"`
	Unpriced          int     `json:"unpriced_turns"`
}

func stratum(t task.Task) string {
	kind := "other"
	switch {
	case t.Review != nil:
		kind = fmt.Sprintf("review-%s-round-%d", t.Review.Depth, t.Review.Round)
	case t.Verify != nil:
		kind = "verify"
	case t.Worktree != "":
		kind = "change"
	case t.Repo != "":
		kind = "repository"
	}
	size := "short"
	if n := len(strings.Fields(t.Asked)); n > 100 {
		size = "long"
	} else if n > 25 {
		size = "medium"
	}
	scope := sha256.Sum256([]byte(t.Repo + "\x00" + t.Project))
	return fmt.Sprintf("%s/%s/%s/criteria-%d/check-%t/%x", kind, t.ClassOf(), size, len(t.Criteria), t.Check != nil, scope[:6])
}

// Match excludes ongoing work, partial observation windows, multiple
// actors or models on one task, and tasks with no equivalent comparison.
// This is descriptive evidence. A passed check is not a quality label.
func Match(tasks []task.Task, cells []cost.Cell, from time.Time) History {
	var h History
	type pair struct{ role, model string }
	type spend struct {
		cost     float64
		unpriced int
	}
	attributed := make(map[string]map[pair]spend)
	for _, c := range cells {
		if !task.ValidID(c.Task) || c.Turns <= 0 {
			continue
		}
		if attributed[c.Task] == nil {
			attributed[c.Task] = make(map[pair]spend)
		}
		key := pair{c.Role, c.Model}
		s := attributed[c.Task][key]
		s.cost += c.Cost
		s.unpriced += c.Unpriced
		attributed[c.Task][key] = s
	}
	groups := make(map[string]map[pair]*Row)
	for _, t := range tasks {
		if t.Created.Before(from) || t.Closed == nil || t.Closed.At.Before(t.Created) || (t.State != task.Done && t.State != task.Dropped) {
			continue
		}
		h.Terminal++
		by := attributed[t.ID]
		if len(by) == 0 {
			h.Unattributed++
			continue
		}
		if len(by) > 1 {
			h.Mixed++
			continue
		}
		for k, sp := range by {
			if k.role == "" || k.model == "" || k.role != t.Role {
				h.Unattributed++
				continue
			}
			name := stratum(t)
			if groups[name] == nil {
				groups[name] = map[pair]*Row{}
			}
			r := groups[name][k]
			if r == nil {
				r = &Row{Stratum: name, Role: k.role, Model: k.model}
				groups[name][k] = r
			}
			r.Tasks++
			if t.State == task.Done {
				r.Done++
				if review := t.Review; review != nil && review.Verify != nil {
					v := review.Verify
					if v.Task != "" && v.Outcome != "" && v.Outcome != task.VerifyUnverified {
						r.VerifiedReviews++
						r.VerifiedFindings += v.Findings
						r.ForwardedFindings += len(v.Sent)
					}
				}
				if c := t.Closed.Check; c != nil && c.Passed() && !c.Nothing() && !c.Environment() && t.Closed.Unchecked == nil {
					r.Checked++
				}
				if t.Reached != nil {
					r.Reached++
				}
			}
			r.Minutes += t.Closed.At.Sub(t.Created).Minutes()
			r.Cost += sp.cost
			r.Unpriced += sp.unpriced
		}
	}
	for _, name := range slices.Sorted(maps.Keys(groups)) {
		g := groups[name]
		for _, r := range g {
			if len(g) < 2 {
				h.Unmatched += r.Tasks
				continue
			}
			h.Matched += r.Tasks
			h.Rows = append(h.Rows, *r)
		}
	}
	slices.SortFunc(h.Rows, func(a, b Row) int {
		return slices.Compare([]string{a.Stratum, a.Role, a.Model}, []string{b.Stratum, b.Role, b.Model})
	})
	return h
}
