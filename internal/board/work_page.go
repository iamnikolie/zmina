package board

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
)

// WorkPage is everything the work page shows.
type WorkPage struct {
	Crew   string      `json:"crew"`
	Work   work.Work   `json:"work"`
	Status work.Status `json:"status"`
	// Needs are the open asks to the owner about it or one of its steps.
	Needs []todolist.Item `json:"needs"`
	Parts []WorkPart      `json:"parts"`
	Steps []WorkStep      `json:"steps"`
	// Branches are the branches and worktrees its steps made, each with what it is now.
	Branches []workops.WorkBranch `json:"branches"`
	// Own are its own steps' totals; Totals with every part here.
	Own    WorkTotals `json:"own"`
	Totals WorkTotals `json:"totals"`
	// Plain is the work said for the owner; Met the lines of its done check (Plain.Checks) a closed step showed met; Links
	// the addresses its steps handed over, oldest first.
	Plain *plain.Entry `json:"plain,omitempty"`
	Met   []int        `json:"met"`
	Links []string     `json:"links"`

	// Costs and PS are what the page is made from, not what it says.
	Costs map[string]cost.Row `json:"-"`
	PS    *plain.Store        `json:"-"`
}

// linkRe is an address in a handoff.
var linkRe = regexp.MustCompile(`https?://[^\s<>()\[\]"'` + "`" + `]+`)

// MetAndLinks gathers what the closed steps showed: the done-check lines they met, while the work's lines are the ones
// they were held to, and the addresses they handed over.
func (p *WorkPage) MetAndLinks() {
	met, seen := map[int]bool{}, map[string]bool{}

	for _, st := range p.Steps {
		if st.Plain != nil && p.Plain != nil {
			for _, i := range st.Plain.Met {
				if i >= 0 && i < len(p.Plain.Checks) && !met[i] {
					met[i] = true
					p.Met = append(p.Met, i)
				}
			}
		}

		for _, k := range st.Keys {
			for _, l := range linkRe.FindAllString(st.Handoff[k], -1) {
				l = strings.TrimRight(l, ".,;:!?")
				if !seen[l] {
					seen[l] = true
					p.Links = append(p.Links, l)
				}
			}
		}
	}

	sort.Ints(p.Met)
}

// PartOf is a part kept here with its own parts, and the totals of its tree.
func (p *WorkPage) PartOf(b *work.Book, key string, w work.Work, now time.Time, seen map[string]bool) WorkPart {
	pp := WorkPart{Crew: key, ID: w.ID, Title: w.Title, Status: b.Status(w.ID, now), Here: true, Parts: []WorkPart{},
		Now: PlainNow(p.PS, b.Steps(w.ID))}
	if e := PlainOf(p.PS, plain.Work, w.ID); e != nil {
		pp.Gets = e.Gets
	}

	if seen[w.ID] {
		return pp
	}

	seen[w.ID] = true

	var steps []WorkStep
	for _, t := range b.Steps(w.ID) {
		steps = append(steps, WorkStep{Start: t.Created, End: EndOf(t), Cost: p.Costs[t.ID].Cost, Turns: p.Costs[t.ID].Turns})
	}

	pp.Totals = TotalsOf(steps, now)

	for _, c := range b.Parts(w.ID) {
		cp := p.PartOf(b, key, c, now, seen)
		pp.Parts = append(pp.Parts, cp)
		pp.Totals = AddTotals(pp.Totals, cp.Totals)
	}

	return pp
}
