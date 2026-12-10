package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
)

// The board shows works, the outcomes the owner receives; a work's page says what happened in it: each step in order,
// who held it, how long, what it cost and what it handed over, the works it is made of, and the totals of the whole tree.

// workPage reads the page of work id of the crew a (whose key is key); far are the works the snapshot carries from every
// crew, for the parts kept elsewhere.
func (a *app) workPage(key, id string, far []board.WorkItem) (board.WorkPage, error) {
	p := board.WorkPage{Crew: key, Needs: []todolist.Item{}, Parts: []board.WorkPart{}, Steps: []board.WorkStep{}, Branches: []workops.WorkBranch{}, Met: []int{}, Links: []string{}}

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
		p.PS = plainStore(s.Crew)
		p.Work, p.Status, p.Plain = w, b.Status(w.ID, now), board.PlainOf(p.PS, plain.Work, w.ID)
		p.Costs = a.treeCosts(s, b, w.ID)

		own := b.Steps(w.ID)
		for _, t := range own {
			st := board.StepOf(s, t, p.Costs[t.ID], now)
			st.Plain = board.PlainOf(p.PS, plain.Step, t.ID)
			p.Steps = append(p.Steps, st)
		}

		p.Branches = workops.WorkBranches(own, tasks)

		sort.SliceStable(p.Steps, func(i, j int) bool { return p.Steps[i].Start.Before(p.Steps[j].Start) })
		p.MetAndLinks()
		p.Own = board.TotalsOf(p.Steps, now)
		p.Totals = p.Own

		seen := map[string]bool{w.ID: true}
		for _, part := range b.Parts(w.ID) {
			pp := p.PartOf(b, key, part, now, seen)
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
				it.Crew, it.Plain = key, board.PlainOf(p.PS, plain.Ask, it.ID)
				p.Needs = append(p.Needs, it)
			}
		}

		return nil
	})

	return p, err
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
				ctx, cancel := context.WithTimeout(r.Context(), board.PeerCostTimeout)
				defer cancel()

				raw, ferr := meshFetch(ctx, node, "work:"+crew+"/"+id)
				if ferr == nil {
					var p board.WorkPage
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
