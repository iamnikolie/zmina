package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
)

// The board shows works, the outcomes the owner receives; a work's page says what happened in it: each step in order,
// who held it, how long, what it cost and what it handed over, the works it is made of, and the totals of the whole tree.

// worksOf is a crew's works for the snapshot: the open ones and those closed today.
func worksOf(s *shift.Shift, key string, tasks []task.Task, now time.Time) []board.WorkItem {
	works, _, _ := workStore(s.Crew).Scan()
	if len(works) == 0 {
		return nil
	}

	b := &work.Book{Node: nodeHere(), Crew: key, Works: works, Tasks: tasks, Owner: workops.OwnerQuestions(s.Crew)}
	ps := plainStore(s.Crew)

	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())

	var out []board.WorkItem

	for _, w := range works {
		if !w.State.Open() && (w.Closed == nil || w.Closed.At.Before(today)) {
			continue
		}

		steps := b.Steps(w.ID)
		it := board.WorkItem{Crew: key, Work: w, Status: b.Status(w.ID, now), Steps: []string{}, Plain: board.PlainOf(ps, plain.Work, w.ID),
			PlainNow: board.PlainNow(ps, steps)}

		for _, t := range steps {
			it.Steps = append(it.Steps, t.ID)
		}

		out = append(out, it)
	}

	return out
}

// uiWorkPage is everything the work page shows.
type uiWorkPage struct {
	Crew   string      `json:"crew"`
	Work   work.Work   `json:"work"`
	Status work.Status `json:"status"`
	// Needs are the open asks to the owner about it or one of its steps.
	Needs []todolist.Item  `json:"needs"`
	Parts []board.WorkPart `json:"parts"`
	Steps []board.WorkStep `json:"steps"`
	// Branches are the branches and worktrees its steps made, each with what it is now.
	Branches []workops.WorkBranch `json:"branches"`
	// Own are its own steps' totals; Totals with every part here.
	Own    board.WorkTotals `json:"own"`
	Totals board.WorkTotals `json:"totals"`
	// Plain is the work said for the owner; Met the lines of its done check (Plain.Checks) a closed step showed met; Links
	// the addresses its steps handed over, oldest first.
	Plain *plain.Entry `json:"plain,omitempty"`
	Met   []int        `json:"met"`
	Links []string     `json:"links"`

	costs map[string]cost.Row
	ps    *plain.Store
}

// linkRe is an address in a handoff.
var linkRe = regexp.MustCompile(`https?://[^\s<>()\[\]"'` + "`" + `]+`)

// workPage reads the page of work id of the crew a (whose key is key); far are the works the snapshot carries from every
// crew, for the parts kept elsewhere.
func (a *app) workPage(key, id string, far []board.WorkItem) (uiWorkPage, error) {
	p := uiWorkPage{Crew: key, Needs: []todolist.Item{}, Parts: []board.WorkPart{}, Steps: []board.WorkStep{}, Branches: []workops.WorkBranch{}, Met: []int{}, Links: []string{}}

	err := a.readState(func(s *shift.Shift) error {
		works, _, err := workStore(s.Crew).Scan()
		if err != nil {
			return err
		}

		tasks, _, _ := taskStore(s.Crew).Scan()
		b := &work.Book{Node: nodeHere(), Crew: key, Works: works, Tasks: tasks, Owner: workops.OwnerQuestions(s.Crew)}

		w, ok := b.Get(id)
		if !ok {
			return work.ErrNotFound
		}

		now := s.Now()
		p.ps = plainStore(s.Crew)
		p.Work, p.Status, p.Plain = w, b.Status(w.ID, now), board.PlainOf(p.ps, plain.Work, w.ID)
		p.costs = a.treeCosts(s, b, w.ID)

		own := b.Steps(w.ID)
		for _, t := range own {
			st := board.StepOf(s, t, p.costs[t.ID], now)
			st.Plain = board.PlainOf(p.ps, plain.Step, t.ID)
			p.Steps = append(p.Steps, st)
		}

		p.Branches = workops.WorkBranches(own, tasks)

		sort.SliceStable(p.Steps, func(i, j int) bool { return p.Steps[i].Start.Before(p.Steps[j].Start) })
		p.metAndLinks()
		p.Own = board.TotalsOf(p.Steps, now)
		p.Totals = p.Own

		seen := map[string]bool{w.ID: true}
		for _, part := range b.Parts(w.ID) {
			pp := p.partOf(b, key, part, now, seen)
			p.Parts = append(p.Parts, pp)
			p.Totals = board.AddTotals(p.Totals, pp.Totals)
		}

		for _, f := range far {
			if f.Crew != key && board.NamesParent(f.Work, key, w.ID) {
				p.Parts = append(p.Parts, board.WorkPart{Crew: f.Crew, ID: f.ID, Title: f.Title, Status: f.Status, Parts: []board.WorkPart{}})
			}
		}

		steps := map[string]bool{}
		for _, t := range p.Steps {
			steps[t.ID] = true
		}

		items, _ := todolist.Todo(s.Crew, now, s.Views())
		for _, it := range items {
			if !it.Decided() && (it.Work == w.ID || it.Task != "" && steps[it.Task]) {
				it.Crew, it.Plain = key, board.PlainOf(p.ps, plain.Ask, it.ID)
				p.Needs = append(p.Needs, it)
			}
		}

		return nil
	})

	return p, err
}

// metAndLinks gathers what the closed steps showed: the done-check lines they met, while the work's lines are the ones
// they were held to, and the addresses they handed over.
func (p *uiWorkPage) metAndLinks() {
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

// partOf is a part kept here with its own parts, and the totals of its tree.
func (p *uiWorkPage) partOf(b *work.Book, key string, w work.Work, now time.Time, seen map[string]bool) board.WorkPart {
	pp := board.WorkPart{Crew: key, ID: w.ID, Title: w.Title, Status: b.Status(w.ID, now), Here: true, Parts: []board.WorkPart{},
		Now: board.PlainNow(p.ps, b.Steps(w.ID))}
	if e := board.PlainOf(p.ps, plain.Work, w.ID); e != nil {
		pp.Gets = e.Gets
	}

	if seen[w.ID] {
		return pp
	}

	seen[w.ID] = true

	var steps []board.WorkStep
	for _, t := range b.Steps(w.ID) {
		steps = append(steps, board.WorkStep{Start: t.Created, End: board.EndOf(t), Cost: p.costs[t.ID].Cost, Turns: p.costs[t.ID].Turns})
	}

	pp.Totals = board.TotalsOf(steps, now)

	for _, c := range b.Parts(w.ID) {
		cp := p.partOf(b, key, c, now, seen)
		pp.Parts = append(pp.Parts, cp)
		pp.Totals = board.AddTotals(pp.Totals, cp.Totals)
	}

	return pp
}

// treeCosts is what each step of work id and of its parts here cost, read once from the turns since the first of them.
func (a *app) treeCosts(s *shift.Shift, b *work.Book, id string) map[string]cost.Row {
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
			if end := board.EndOf(t); !end.IsZero() && now.Sub(end) > stepCostSettle {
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

	prices, err := cost.Load(pricesPath())
	if err != nil {
		return out
	}

	cells, problems := usage.Cells([]uiCrew{{Key: a.crewKey(), Path: s.Crew.Path}}, "", since.Add(-time.Minute), prices)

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

// uiWorkRoute serves the work page's data: GET /api/work?crew=&id=W-n.
func (a *app) uiWorkRoute(mux *http.ServeMux, shared func() []byte) {
	mux.HandleFunc("GET /api/work", func(w http.ResponseWriter, r *http.Request) {
		key, id := r.URL.Query().Get("crew"), strings.TrimSpace(r.URL.Query().Get("id"))

		c, err := a.crewApp(key)
		if err != nil {
			// A crew of another node: that node reads the page.
			if node, crew, far := strings.Cut(key, "/"); far {
				ctx, cancel := context.WithTimeout(r.Context(), uiPeerCostTimeout)
				defer cancel()

				raw, ferr := meshFetch(ctx, node, "work:"+crew+"/"+id)
				if ferr == nil {
					var p uiWorkPage
					if json.Unmarshal(raw, &p) == nil {
						p.Crew = key
						writeJSON(w, p)

						return
					}
				}

				if ferr != nil {
					err = ferr
				}
			}

			http.Error(w, err.Error(), http.StatusNotFound)

			return
		}

		var snap board.Snapshot
		if shared != nil {
			_ = json.Unmarshal(shared(), &snap)
		}

		p, err := c.workPage(key, id, snap.Works)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)

			return
		}

		writeJSON(w, p)
	})
}
