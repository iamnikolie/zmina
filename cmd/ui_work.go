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

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/iamnikolie/zmina/internal/work"
)

// The board shows works, the outcomes the owner receives; a work's page says what happened in it: each step in order,
// who held it, how long, what it cost and what it handed over, the works it is made of, and the totals of the whole tree.

// uiWorkItem is a work as the snapshot carries it to the board, every node's alike.
type uiWorkItem struct {
	Crew string `json:"crew"`

	work.Work

	Status work.Status `json:"status"`
	// Steps are the ids of its steps, so that the board folds them into the work's card.
	Steps []string `json:"steps"`
	// Plain is the work said for the owner (zmina plain), PlainNow what its newest open step is doing, said alike.
	Plain    *plain.Entry `json:"plain,omitempty"`
	PlainNow string       `json:"plain_now,omitempty"`
}

// plainOf is a record's plain text when there is one that passed.
func plainOf(ps *plain.Store, kind, id string) *plain.Entry {
	if e, ok := ps.Get(kind, id); ok && e.OK() {
		return &e
	}

	return nil
}

// plainNow is what the newest open step of a work is doing, said for the owner; "" when none says.
func plainNow(ps *plain.Store, steps []task.Task) string {
	var (
		now string
		at  time.Time
	)

	for _, t := range steps {
		if !t.State.Active() || t.Created.Before(at) {
			continue
		}

		if e := plainOf(ps, plain.Step, t.ID); e != nil && e.Now != "" {
			now, at = e.Now, t.Created
		}
	}

	return now
}

// worksOf is a crew's works for the snapshot: the open ones and those closed today.
func worksOf(s *shift.Shift, key string, tasks []task.Task, now time.Time) []uiWorkItem {
	works, _, _ := workStore(s.Crew).Scan()
	if len(works) == 0 {
		return nil
	}

	b := &work.Book{Node: nodeHere(), Crew: key, Works: works, Tasks: tasks, Owner: ownerQuestions(s.Crew)}
	ps := plainStore(s.Crew)

	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())

	var out []uiWorkItem

	for _, w := range works {
		if !w.State.Open() && (w.Closed == nil || w.Closed.At.Before(today)) {
			continue
		}

		steps := b.Steps(w.ID)
		it := uiWorkItem{Crew: key, Work: w, Status: b.Status(w.ID, now), Steps: []string{}, Plain: plainOf(ps, plain.Work, w.ID),
			PlainNow: plainNow(ps, steps)}

		for _, t := range steps {
			it.Steps = append(it.Steps, t.ID)
		}

		out = append(out, it)
	}

	return out
}

// uiWorkStep is one step of a work on its page.
type uiWorkStep struct {
	ID    string     `json:"id"`
	Role  string     `json:"role"`
	Title string     `json:"title"`
	State task.State `json:"state"`
	// Kind is step, review or verify; Of the step a review or a verify is of, Verdict a review's.
	Kind    string `json:"kind"`
	Of      string `json:"of,omitempty"`
	Verdict string `json:"verdict,omitempty"`
	// Start is when it was made, End when it closed (zero while open); Took the seconds between (till now while open).
	Start time.Time `json:"start"`
	End   time.Time `json:"end,omitzero"`
	Took  int64     `json:"took"`
	Cost  float64   `json:"cost"`
	Turns int       `json:"turns"`
	// Note is its latest note; Handoff what it handed over when it closed (its result), Keys its fields in their order.
	Note    string            `json:"note,omitempty"`
	Handoff map[string]string `json:"handoff,omitempty"`
	Keys    []string          `json:"keys,omitempty"`
	// Plain is the step said for the owner: what it is doing, or what it did.
	Plain *plain.Entry `json:"plain,omitempty"`
}

// uiWorkTotals are a work's totals with its parts here: steps, what they cost, how long from the first start to the last
// end (or now).
type uiWorkTotals struct {
	Steps int     `json:"steps"`
	Cost  float64 `json:"cost"`
	Turns int     `json:"turns"`
	Took  int64   `json:"took"`
}

// uiWorkPart is a work a work is made of: its status and the totals of its tree; its steps are on its own page.
type uiWorkPart struct {
	Crew   string      `json:"crew"`
	ID     string      `json:"id"`
	Title  string      `json:"title"`
	Status work.Status `json:"status"`
	// Here is false for a part kept in another crew: its page is that crew's, and its totals are not counted here.
	Here   bool         `json:"here"`
	Totals uiWorkTotals `json:"totals"`
	// Gets and Now are the part said for the owner: what he gets, what its newest open step is doing.
	Gets  string       `json:"gets,omitempty"`
	Now   string       `json:"now_plain,omitempty"`
	Parts []uiWorkPart `json:"parts"`
}

// uiWorkPage is everything the work page shows.
type uiWorkPage struct {
	Crew   string      `json:"crew"`
	Work   work.Work   `json:"work"`
	Status work.Status `json:"status"`
	// Needs are the open asks to the owner about it or one of its steps.
	Needs []todoItem   `json:"needs"`
	Parts []uiWorkPart `json:"parts"`
	Steps []uiWorkStep `json:"steps"`
	// Branches are the branches and worktrees its steps made, each with what it is now.
	Branches []workBranch `json:"branches"`
	// Own are its own steps' totals; Totals with every part here.
	Own    uiWorkTotals `json:"own"`
	Totals uiWorkTotals `json:"totals"`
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
func (a *app) workPage(key, id string, far []uiWorkItem) (uiWorkPage, error) {
	p := uiWorkPage{Crew: key, Needs: []todoItem{}, Parts: []uiWorkPart{}, Steps: []uiWorkStep{}, Branches: []workBranch{}, Met: []int{}, Links: []string{}}

	err := a.readState(func(s *shift.Shift) error {
		works, _, err := workStore(s.Crew).Scan()
		if err != nil {
			return err
		}

		tasks, _, _ := taskStore(s.Crew).Scan()
		b := &work.Book{Node: nodeHere(), Crew: key, Works: works, Tasks: tasks, Owner: ownerQuestions(s.Crew)}

		w, ok := b.Get(id)
		if !ok {
			return work.ErrNotFound
		}

		now := s.Now()
		p.ps = plainStore(s.Crew)
		p.Work, p.Status, p.Plain = w, b.Status(w.ID, now), plainOf(p.ps, plain.Work, w.ID)
		p.costs = a.treeCosts(s, b, w.ID)

		own := b.Steps(w.ID)
		for _, t := range own {
			st := stepOf(s, t, p.costs[t.ID], now)
			st.Plain = plainOf(p.ps, plain.Step, t.ID)
			p.Steps = append(p.Steps, st)
		}

		p.Branches = workBranches(own, tasks)

		sort.SliceStable(p.Steps, func(i, j int) bool { return p.Steps[i].Start.Before(p.Steps[j].Start) })
		p.metAndLinks()
		p.Own = totalsOf(p.Steps, now)
		p.Totals = p.Own

		seen := map[string]bool{w.ID: true}
		for _, part := range b.Parts(w.ID) {
			pp := p.partOf(b, key, part, now, seen)
			p.Parts = append(p.Parts, pp)
			p.Totals = addTotals(p.Totals, pp.Totals)
		}

		for _, f := range far {
			if f.Crew != key && namesParent(f.Work, key, w.ID) {
				p.Parts = append(p.Parts, uiWorkPart{Crew: f.Crew, ID: f.ID, Title: f.Title, Status: f.Status, Parts: []uiWorkPart{}})
			}
		}

		steps := map[string]bool{}
		for _, t := range p.Steps {
			steps[t.ID] = true
		}

		items, _ := todo(s.Crew, now, s.Views())
		for _, it := range items {
			if !it.decided() && (it.Work == w.ID || it.Task != "" && steps[it.Task]) {
				it.Crew, it.Plain = key, plainOf(p.ps, plain.Ask, it.ID)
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

// namesParent reports whether w names work id of crew key as its parent (crew/W-n or node/crew/W-n).
func namesParent(w work.Work, key, id string) bool {
	for _, ref := range w.Parents {
		if r, err := work.ParseRef(ref); err == nil && r.ID == id && r.Crew == key {
			return true
		}
	}

	return false
}

// partOf is a part kept here with its own parts, and the totals of its tree.
func (p *uiWorkPage) partOf(b *work.Book, key string, w work.Work, now time.Time, seen map[string]bool) uiWorkPart {
	pp := uiWorkPart{Crew: key, ID: w.ID, Title: w.Title, Status: b.Status(w.ID, now), Here: true, Parts: []uiWorkPart{},
		Now: plainNow(p.ps, b.Steps(w.ID))}
	if e := plainOf(p.ps, plain.Work, w.ID); e != nil {
		pp.Gets = e.Gets
	}

	if seen[w.ID] {
		return pp
	}

	seen[w.ID] = true

	var steps []uiWorkStep
	for _, t := range b.Steps(w.ID) {
		steps = append(steps, uiWorkStep{Start: t.Created, End: endOf(t), Cost: p.costs[t.ID].Cost, Turns: p.costs[t.ID].Turns})
	}

	pp.Totals = totalsOf(steps, now)

	for _, c := range b.Parts(w.ID) {
		cp := p.partOf(b, key, c, now, seen)
		pp.Parts = append(pp.Parts, cp)
		pp.Totals = addTotals(pp.Totals, cp.Totals)
	}

	return pp
}

// stepOf is task t as a step on the page.
func stepOf(s *shift.Shift, t task.Task, c cost.Row, now time.Time) uiWorkStep {
	st := uiWorkStep{ID: t.ID, Role: t.Role, Title: t.Headline(), State: t.State, Kind: "step", Start: t.Created, End: endOf(t),
		Cost: c.Cost, Turns: c.Turns, Note: t.Note}

	switch {
	case t.Review != nil:
		st.Kind, st.Of, st.Verdict = "review", t.Review.Of, t.Review.Verdict
	case t.Verify != nil:
		st.Kind, st.Of = "verify", t.Verify.Of
	}

	end := st.End
	if end.IsZero() {
		end = now
	}

	st.Took = int64(end.Sub(st.Start).Seconds())

	if t.Result != nil {
		if d, err := record.Load(s.Crew.StateDir(), "result", t.ID, t.Result.Revision); err == nil {
			st.Handoff = d.Values
			for _, f := range d.Shape.Sections {
				st.Keys = append(st.Keys, f.Name)
			}
		}
	}

	return st
}

// endOf is when a task closed, zero while it is open.
func endOf(t task.Task) time.Time {
	if t.State.Active() {
		return time.Time{}
	}

	if t.Closed != nil && !t.Closed.At.IsZero() {
		return t.Closed.At
	}

	return t.Updated
}

// totalsOf adds steps up: their count, cost and turns, and the time from the first start to the last end (now while one
// is open).
func totalsOf(steps []uiWorkStep, now time.Time) uiWorkTotals {
	var (
		tt          uiWorkTotals
		first, last time.Time
	)

	for _, st := range steps {
		tt.Steps++
		tt.Cost += st.Cost
		tt.Turns += st.Turns

		if first.IsZero() || st.Start.Before(first) {
			first = st.Start
		}

		end := st.End
		if end.IsZero() {
			end = now
		}

		if end.After(last) {
			last = end
		}
	}

	if !first.IsZero() {
		tt.Took = int64(last.Sub(first).Seconds())
	}

	return tt
}

// addTotals adds a part's totals to its work's; the time is the longer of the two, parts running alongside.
func addTotals(a, b uiWorkTotals) uiWorkTotals {
	return uiWorkTotals{Steps: a.Steps + b.Steps, Cost: a.Cost + b.Cost, Turns: a.Turns + b.Turns, Took: max(a.Took, b.Took)}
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
			if end := endOf(t); !end.IsZero() && now.Sub(end) > stepCostSettle {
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

		var snap uiSnapshot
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
