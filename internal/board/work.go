package board

import (
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
)

// WorkItem is a work as the snapshot carries it to the board, every node's alike.
type WorkItem struct {
	Crew string `json:"crew"`

	work.Work

	Status       work.Status `json:"status"`
	AnsweredWait bool        `json:"answered_wait,omitempty"`
	// Steps are the ids of its steps, so that the board folds them into the work's card.
	Steps []string `json:"steps"`
	// Plain is the work said for the owner (zmina plain), PlainNow what its newest open step is doing, said alike.
	Plain    *plain.Entry `json:"plain,omitempty"`
	PlainNow string       `json:"plain_now,omitempty"`
}

// PlainOf is a record's plain text when there is one that passed.
func PlainOf(ps *plain.Store, kind, id string) *plain.Entry {
	if e, ok := ps.Get(kind, id); ok && e.OK() {
		return &e
	}

	return nil
}

// PlainNow is what the newest open step of a work is doing, said for the owner; "" when none says.
func PlainNow(ps *plain.Store, steps []task.Task) string {
	var (
		now string
		at  time.Time
	)

	for _, t := range steps {
		if !t.State.Active() || t.Created.Before(at) {
			continue
		}

		if e := PlainOf(ps, plain.Step, t.ID); e != nil && e.Now != "" {
			now, at = e.Now, t.Created
		}
	}

	return now
}

// WorkStep is one step of a work on its page.
type WorkStep struct {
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
	// ResultRevision lets the receiving node verify a peer's handoff against the closure.
	ResultRevision string `json:"result_revision,omitempty"`
	// Plain is the step said for the owner: what it is doing, or what it did.
	Plain *plain.Entry `json:"plain,omitempty"`
}

// WorkTotals are a work's totals with its parts here: steps, what they cost, how long from the first start to the last
// end (or now).
type WorkTotals struct {
	Steps int     `json:"steps"`
	Cost  float64 `json:"cost"`
	Turns int     `json:"turns"`
	Took  int64   `json:"took"`
}

// WorkPart is a work a work is made of: its status and the totals of its tree; its steps are on its own page.
type WorkPart struct {
	Crew   string      `json:"crew"`
	ID     string      `json:"id"`
	Title  string      `json:"title"`
	Status work.Status `json:"status"`
	// Here is false for a part kept in another crew: its page is that crew's, and its totals are not counted here.
	Here   bool       `json:"here"`
	Totals WorkTotals `json:"totals"`
	// Gets and Now are the part said for the owner: what he gets, what its newest open step is doing.
	Gets  string     `json:"gets,omitempty"`
	Now   string     `json:"now_plain,omitempty"`
	Parts []WorkPart `json:"parts"`
}

// NamesParent reports whether w names work id of crew key as its parent (crew/W-n or node/crew/W-n).
func NamesParent(w work.Work, key, id string) bool {
	for _, ref := range w.Parents {
		if r, err := work.ParseRef(ref); err == nil && r.ID == id && r.Crew == key {
			return true
		}
	}

	return false
}

// StepOf is task t as a step on the page.
func StepOf(s *shift.Shift, t task.Task, c cost.Row, now time.Time) WorkStep {
	st := WorkStep{ID: t.ID, Role: t.Role, Title: t.Headline(), State: t.State, Kind: "step", Start: t.Created, End: EndOf(t),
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

	st.Handoff, st.Keys = StepHandoff(s.Crew.StateDir(), t)
	if st.Handoff != nil {
		st.ResultRevision = t.Result.Revision
	}

	return st
}

// EndOf is when a task closed, zero while it is open.
func EndOf(t task.Task) time.Time {
	if t.State.Active() {
		return time.Time{}
	}

	if t.Closed != nil && !t.Closed.At.IsZero() {
		return t.Closed.At
	}

	return t.Updated
}

// TotalsOf adds steps up: their count, cost and turns, and the time from the first start to the last end (now while one
// is open).
func TotalsOf(steps []WorkStep, now time.Time) WorkTotals {
	var (
		tt          WorkTotals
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

// AddTotals adds a part's totals to its work's; the time is the longer of the two, parts running alongside.
func AddTotals(a, b WorkTotals) WorkTotals {
	return WorkTotals{Steps: a.Steps + b.Steps, Cost: a.Cost + b.Cost, Turns: a.Turns + b.Turns, Took: max(a.Took, b.Took)}
}

// WorksOf is a crew's works for the snapshot: the open ones and those closed today.
func WorksOf(s *shift.Shift, key string, tasks []task.Task, now time.Time) []WorkItem {
	works, _, _ := (&work.Store{Dir: s.Crew.Layout().Works()}).Scan()
	if len(works) == 0 {
		return nil
	}

	b := workops.Book(s.Crew, mesh.NameIn(crew.ExpandHome("~/.zmina/mesh")), key, works, tasks)
	ps := plain.In(s.Crew.StateDir())

	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())

	store := &asks.Store{Dir: s.Crew.Layout().Asks(), Rename: s.Crew.Canonical}
	var out []WorkItem

	for _, w := range works {
		if !w.State.Open() && (w.Closed == nil || w.Closed.At.Before(today)) {
			continue
		}

		steps := b.Steps(w.ID)
		it := WorkItem{Crew: key, Work: w, Status: b.Status(w.ID, now), Steps: []string{}, Plain: PlainOf(ps, plain.Work, w.ID),
			PlainNow: PlainNow(ps, steps)}

		if it.Status.WaitsOn == work.OnOwner && b.Owner[w.ID] == "" {
			it.AnsweredWait = ownerWaitAnswered(b, w, now, store, map[string]bool{})
		}
		for _, t := range steps {
			it.Steps = append(it.Steps, t.ID)
		}

		out = append(out, it)
	}

	return out
}
