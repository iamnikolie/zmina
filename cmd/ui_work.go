package cmd

import (
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// A piece of work is more than one task: a review of it is a task of its own, a fix after the review another, and each
// may sit with another role. The work page puts them together: the task, the tasks around it, one timeline of all of
// them, and what they cost.

// uiWorkLink is a task around the one shown, and how it relates to it.
type uiWorkLink struct {
	ID    string     `json:"id"`
	Role  string     `json:"role"`
	Title string     `json:"title"`
	State task.State `json:"state"`
	// Rel is what it is to the task shown: reviewed (the work this one reviews), review (a review of it), follow-up (a
	// later task that names it), earlier (a task it names).
	Rel     string    `json:"rel"`
	Verdict string    `json:"verdict,omitempty"`
	Created time.Time `json:"created"`
	Cost    float64   `json:"cost"`
	Turns   int       `json:"turns"`
}

// uiWorkEvent is one line of the work's timeline.
type uiWorkEvent struct {
	events.Event

	// Own is false for an event of a task around the one shown.
	Own bool `json:"own"`
}

// uiWorkPage is everything the work page shows.
type uiWorkPage struct {
	Crew       string           `json:"crew"`
	Task       task.Task        `json:"task"`
	Result     *record.Document `json:"result,omitempty"`
	Checkpoint *record.Document `json:"checkpoint,omitempty"`
	Links      []uiWorkLink     `json:"links"`
	Timeline   []uiWorkEvent    `json:"timeline"`
	// Roles are the roles that worked on it or the tasks around it, first to last.
	Roles []string `json:"roles"`
	// Cost and Turns are the task's own; Total and TotalTurns with the tasks around it.
	Cost       float64 `json:"cost"`
	Turns      int     `json:"turns"`
	Total      float64 `json:"total"`
	TotalTurns int     `json:"total_turns"`
	// CostLine is task show's cost line, with the shared turns and the budget.
	CostLine string `json:"cost_line"`
}

// workLinksMax is how many tasks around one the page lists, the nearest in time first.
const workLinksMax = 40

var taskIDRe = regexp.MustCompile(`\b[A-Z]{1,3}-\d+\b`)

// workLinks finds the tasks around t among all: its reviews, the work it reviews, later tasks that name it, and the
// tasks it names.
func workLinks(t task.Task, all []task.Task) []uiWorkLink {
	var out []uiWorkLink

	seen := map[string]bool{t.ID: true}
	add := func(o task.Task, rel string) {
		if seen[o.ID] {
			return
		}

		seen[o.ID] = true
		l := uiWorkLink{ID: o.ID, Role: o.Role, Title: o.Title, State: o.State, Rel: rel, Created: o.Created}

		if o.Review != nil {
			l.Verdict = o.Review.Verdict
		}

		out = append(out, l)
	}

	byID := map[string]task.Task{}
	for _, o := range all {
		byID[o.ID] = o
	}

	if t.Review != nil {
		if o, ok := byID[t.Review.Of]; ok {
			add(o, "reviewed")
		}
	}

	for _, o := range all {
		if o.Review != nil && o.Review.Of == t.ID {
			add(o, "review")
		}
	}

	named := regexp.MustCompile(`\b` + regexp.QuoteMeta(t.ID) + `\b`)
	for _, o := range all {
		if o.Created.After(t.Created) && named.MatchString(o.Asked) {
			add(o, "follow-up")
		}
	}

	for _, id := range taskIDRe.FindAllString(t.Asked, -1) {
		if o, ok := byID[id]; ok {
			add(o, "earlier")
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })

	if len(out) > workLinksMax {
		out = out[:workLinksMax]
	}

	return out
}

// workPage reads the page for task id of the crew a (whose key is key).
func (a *app) workPage(key, id string) (uiWorkPage, error) {
	p := uiWorkPage{Crew: key}

	err := a.readState(func(s *shift.Shift) error {
		store := taskStore(s.Crew)

		t, err := store.Get(id)
		if err != nil {
			return err
		}

		p.Task = t

		if t.Result != nil {
			if d, err := record.Load(s.Crew.StateDir(), "result", t.ID, t.Result.Revision); err == nil {
				p.Result = &d
			}
		}

		if t.Checkpoint != nil {
			if d, err := record.Load(s.Crew.StateDir(), "checkpoint", t.ID, t.Checkpoint.Revision); err == nil {
				p.Checkpoint = &d
			}
		}

		all, _, _ := store.Scan()
		p.Links = workLinks(t, all)

		ids := map[string]bool{t.ID: true}
		first := t.Created

		for _, l := range p.Links {
			ids[l.ID] = true

			if l.Created.Before(first) {
				first = l.Created
			}
		}

		evs, _ := eventLog(s.Crew).Read(events.Filter{Since: first.Add(-time.Minute)})
		for _, e := range evs {
			if ids[e.Task] {
				p.Timeline = append(p.Timeline, uiWorkEvent{Event: e, Own: e.Task == t.ID})
			}
		}

		p.Roles = workRoles(t, p.Timeline)
		a.workCost(&p, s, first)

		return nil
	})

	return p, err
}

// workRoles are the roles that held the work or a task around it, in the order they first show, instance marks off.
func workRoles(t task.Task, timeline []uiWorkEvent) []string {
	var out []string

	add := func(r string) {
		r, _, _ = strings.Cut(r, "#")
		if r != "" && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}

	add(t.Role)

	for _, e := range timeline {
		if e.Event.Event == "assign-started" || e.Event.Event == "accepted" || e.Event.Event == "checkpoint" || e.Event.Event == "result" {
			add(e.Role)
		}
	}

	return out
}

// workCost is what the task and the tasks around it cost, read once from the turns since the first of them.
func (a *app) workCost(p *uiWorkPage, s *shift.Shift, since time.Time) {
	p.CostLine = strings.TrimPrefix(a.taskCost(p.Task, s), "cost: ")

	prices, err := cost.Load(pricesPath())
	if err != nil {
		return
	}

	cells, _ := usageCells([]uiCrew{{Key: a.crewKey(), Path: s.Crew.Path}}, "", since.Add(-time.Minute), prices)

	by := map[string][]cost.Cell{}
	for _, c := range cells {
		by[c.Task] = append(by[c.Task], c)
	}

	own := cost.Total(by[p.Task.ID])
	p.Cost, p.Turns = own.Cost, own.Turns
	p.Total, p.TotalTurns = own.Cost, own.Turns

	for i := range p.Links {
		r := cost.Total(by[p.Links[i].ID])
		p.Links[i].Cost, p.Links[i].Turns = r.Cost, r.Turns
		p.Total += r.Cost
		p.TotalTurns += r.Turns
	}
}

// uiWorkRoute serves the work page's data: GET /api/work?crew=&id=.
func (a *app) uiWorkRoute(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/work", func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("crew")

		c, err := a.crewApp(key)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)

			return
		}

		p, err := c.workPage(key, r.URL.Query().Get("id"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)

			return
		}

		writeJSON(w, p)
	})
}
