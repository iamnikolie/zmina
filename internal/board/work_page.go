package board

import (
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/usage"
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
	p.Met = []int{}
	p.Links = []string{}
	met, seen := map[int]bool{}, map[string]bool{}

	checklist := ""
	if p.Plain != nil && p.Plain.ID == p.Work.ID && p.Plain.DoneWhen == p.Work.DoneWhen {
		checklist = p.Plain.CheckRevision()
	}

	for i := range p.Steps {
		st := &p.Steps[i]
		// Older peers read the task's latest result even for a delivered work.
		// Drop unverified text and marks along with its links.
		if rev, pinned := authorRevision(p.Work, st.ID); pinned && (st.ResultRevision != rev || rev == "" && st.Handoff != nil) {
			st.Handoff, st.Keys, st.Plain, st.Note, st.ResultRevision = nil, nil, nil, "", ""
			continue
		}
		if checklist != "" && st.State == task.Done && st.Plain != nil && st.Plain.OK() &&
			st.Plain.WorkID == p.Work.ID && st.Plain.Checklist == checklist {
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

// TreeCosts is what each step of work id and of its parts here cost, read once from the turns since the first of them.
func TreeCosts(s *shift.Shift, b *work.Book, id string, crewKey func() string) map[string]cost.Row {
	out := map[string]cost.Row{}
	ids := map[string]bool{}
	settled := map[string]bool{}
	now := s.Now()
	since := now
	seen := map[string]bool{}

	var walk func(string)
	walk = func(w string) {
		if seen[w] {
			return
		}

		seen[w] = true

		for _, t := range b.Steps(w) {
			// A step closed a while ago cost what it cost: once read, it is not read again.
			if end := EndOf(t); !end.IsZero() && now.Sub(end) > stepCostSettle {
				if row, ok := stepCosts.Load(s.Crew.Path + "\x00" + t.ID); ok {
					out[t.ID] = row.(cost.Row)

					continue
				}

				settled[t.ID] = true
			}

			ids[t.ID] = true
			if t.Created.Before(since) {
				since = t.Created
			}
		}

		for _, p := range b.Parts(w) {
			walk(p.ID)
		}
	}

	walk(id)

	if len(ids) == 0 {
		return out
	}

	prices, err := cost.Load(crew.ExpandHome("~/.zmina/prices.json"))
	if err != nil {
		return out
	}

	cells, problems := usage.Cells([]usage.Crew{{Key: crewKey(), Path: s.Crew.Path}}, "", since.Add(-time.Minute), prices)

	by := map[string][]cost.Cell{}
	for _, c := range cells {
		if ids[c.Task] {
			by[c.Task] = append(by[c.Task], c)
		}
	}

	for t := range ids {
		row := cost.Total(by[t])
		if len(by[t]) > 0 {
			out[t] = row
		}

		if settled[t] && len(problems) == 0 {
			stepCosts.Store(s.Crew.Path+"\x00"+t, row)
		}
	}

	return out
}

// stepCosts keeps what each settled step cost, by crew and step, for the cockpit's life: reading the sessions' usage
// again for every page took seconds. stepCostSettle is how long after a step closes its last turns may still be written.
var stepCosts sync.Map

const stepCostSettle = 10 * time.Minute
