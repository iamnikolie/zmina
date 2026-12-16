package cockpit

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
)

// The board shows works, the outcomes the owner receives; a work's page says what happened in it: each step in order,
// who held it, how long, what it cost and what it handed over, the works it is made of, and the totals of the whole tree.

// workPage reads the page of work id of the crew a (whose key is key); far are the works the snapshot carries from every
// crew, for the parts kept elsewhere.
func (a *area) workPage(key, id string, far []board.WorkItem) (board.WorkPage, error) {
	p := board.WorkPage{Crew: key, Needs: []todolist.Item{}, Parts: []board.WorkPart{}, Steps: []board.WorkStep{}, Branches: []workops.WorkBranch{}, Met: []int{}, Links: []string{}}

	err := a.ReadState(func(s *shift.Shift) error {
		works, _, err := worklist.WorkStore(s.Crew).Scan()
		if err != nil {
			return err
		}

		tasks, _, _ := cli.TaskStore(s.Crew).Scan()
		b := workops.Book(s.Crew, localnode.NodeHere(), key, works, tasks)

		w, ok := b.Get(id)
		if !ok {
			return work.ErrNotFound
		}

		now := s.Now()
		p.PS = plainStore(s.Crew)
		p.Work, p.Status = w, b.Status(w.ID, now)
		lang, checklist := plainLang(s.Crew), ""
		if e, ok := p.PS.Fresh(plain.Work, w.ID, plainWorkPrint(lang, w)); ok && e.OK() {
			p.Plain, checklist = &e, e.CheckRevision()
		}
		p.Costs = board.TreeCosts(s, b, w.ID, a.CrewKey)

		own := b.Steps(w.ID)
		for _, current := range own {
			t, _ := board.DeliveredStep(w, current)
			st := board.StepOf(s, t, p.Costs[t.ID], now)
			scope := ""
			if !t.State.Active() {
				scope = w.ID
			}
			if e, ok := p.PS.ForWork(scope).Fresh(plain.Step, t.ID, plainStepPrint(lang, t, scope, checklist)); ok && e.OK() {
				st.Plain = &e
			}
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
			if it.Waits() && (it.AboutWork(w.ID) || it.Task != "" && steps[it.Task]) {
				it.Crew, it.Plain = key, board.PlainOf(p.PS, plain.Ask, it.ID)
				p.Needs = append(p.Needs, it)
			}
		}

		return nil
	})

	return p, err
}

// uiWorkRoute serves the work page's data: GET /api/work?crew=&id=W-n.
func (a *area) uiWorkRoute(mux *http.ServeMux, shared func() []byte) {
	mux.HandleFunc("GET /api/work", func(w http.ResponseWriter, r *http.Request) {
		key, id := r.URL.Query().Get("crew"), strings.TrimSpace(r.URL.Query().Get("id"))

		c, err := a.crewArea(key)
		if err != nil {
			// A crew of another node: that node reads the page.
			if node, crew, far := strings.Cut(key, "/"); far {
				ctx, cancel := context.WithTimeout(r.Context(), board.PeerCostTimeout)
				defer cancel()

				raw, ferr := MeshFetch(ctx, node, "work:"+crew+"/"+id)
				if ferr == nil {
					var p board.WorkPage
					if json.Unmarshal(raw, &p) == nil {
						p.Crew = key
						// An older peer can send indexes with no work or checklist binding.
						p.MetAndLinks()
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
