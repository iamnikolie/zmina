// Package planning compares ways to meet one acceptance contract under a
// deadline and finite role capacity. Its plans never dispatch work.
package planning

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/execution"
)

type Brief struct {
	Goal       string            `json:"goal"`
	Capacity   map[string]int    `json:"capacity"`
	Acceptance map[string]string `json:"acceptance"`
	Steps      []Step            `json:"steps"`
}
type Step struct {
	ID      string   `json:"id"`
	After   []string `json:"after,omitempty"`
	Choices []Choice `json:"choices"`
}
type Choice struct {
	Method     string            `json:"method"`
	Role       string            `json:"role"`
	Minutes    int               `json:"minutes"`
	Risk       int               `json:"risk"`
	Reversible *bool             `json:"reversible"`
	Cost       *int64            `json:"cost_cents"`
	Evidence   map[string]string `json:"evidence,omitempty"`
}
type Slot struct {
	Step  string   `json:"step"`
	After []string `json:"after,omitempty"`
	Choice
	Seat  int       `json:"seat"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}
type Plan struct {
	ID           string        `json:"id"`
	Start        time.Time     `json:"latest_start"`
	Slack        time.Duration `json:"-"`
	SlackMinutes float64       `json:"slack_minutes"`
	Cost         int64         `json:"cost_cents"`
	PeakRisk     int           `json:"peak_risk"`
	Irreversible int           `json:"irreversible_steps"`
	Missing      []string      `json:"missing_evidence,omitempty"`
	Feasible     bool          `json:"feasible"`
	Frontier     bool          `json:"frontier"`
	Slots        []Slot        `json:"schedule"`
}
type Comparison struct {
	Goal       string            `json:"goal"`
	Acceptance map[string]string `json:"acceptance"`
	From       time.Time         `json:"from"`
	Deadline   time.Time         `json:"deadline"`
	FinishBy   time.Time         `json:"finish_by"`
	Plans      []Plan            `json:"plans"`
}

func Compare(raw []byte, from, deadline time.Time, reserve time.Duration) (Comparison, error) {
	var b Brief
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&b); err != nil {
		return Comparison{}, err
	}
	if d.Decode(new(any)) != io.EOF {
		return Comparison{}, errors.New("expected a single JSON brief")
	}
	if from.IsZero() || deadline.IsZero() || reserve < 0 || !deadline.After(from) {
		return Comparison{}, errors.New("need a future deadline and a nonnegative reserve")
	}
	order, err := b.check()
	if err != nil {
		return Comparison{}, err
	}
	r := Comparison{Goal: b.Goal, Acceptance: b.Acceptance, From: from, Deadline: deadline, FinishBy: deadline.Add(-reserve)}
	choices := make(map[string]Choice)
	var enumerate func(int)
	enumerate = func(i int) {
		if i == len(order) {
			p := b.schedule(order, choices, from, r.FinishBy)
			r.Plans = append(r.Plans, p)
			return
		}
		s := order[i]
		for _, opt := range s.Choices {
			choices[s.ID] = opt
			enumerate(i + 1)
		}
	}
	enumerate(0)
	for i, p := range r.Plans {
		r.Plans[i].Frontier = p.Feasible && !slices.ContainsFunc(r.Plans, func(q Plan) bool {
			return q.Feasible && q.Cost <= p.Cost && q.PeakRisk <= p.PeakRisk && q.Irreversible <= p.Irreversible && q.Slack >= p.Slack && (q.Cost < p.Cost || q.PeakRisk < p.PeakRisk || q.Irreversible < p.Irreversible || q.Slack > p.Slack)
		})
	}
	slices.SortStableFunc(r.Plans, func(a, b Plan) int {
		if a.Frontier != b.Frontier {
			if a.Frontier {
				return -1
			}
			return 1
		}
		if a.Feasible != b.Feasible {
			if a.Feasible {
				return -1
			}
			return 1
		}
		return a.Start.Compare(b.Start) * -1
	})
	return r, nil
}

// check returns a stable topological order, with parallel steps in file order.
func (b Brief) check() ([]Step, error) {
	if strings.TrimSpace(b.Goal) == "" || len(b.Acceptance) == 0 || len(b.Steps) == 0 || len(b.Steps) > 128 {
		return nil, errors.New("a goal, acceptance checks and 1..128 steps are required")
	}
	for k, v := range b.Acceptance {
		if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
			return nil, errors.New("every acceptance check needs an ID and description")
		}
	}
	for role, n := range b.Capacity {
		if strings.TrimSpace(role) == "" || n < 1 || n > 128 {
			return nil, fmt.Errorf("invalid capacity for %q", role)
		}
	}
	ids := map[string]bool{}
	total := 1
	for _, s := range b.Steps {
		if strings.TrimSpace(s.ID) == "" || ids[s.ID] || len(s.Choices) == 0 {
			return nil, fmt.Errorf("duplicate, unnamed or empty step %q", s.ID)
		}
		ids[s.ID] = true
		total *= len(s.Choices)
		if total > 256 {
			return nil, errors.New("more than 256 alternative plans, narrow the choices")
		}
		methods := map[string]bool{}
		for _, c := range s.Choices {
			if strings.TrimSpace(c.Method) == "" || methods[c.Method] || b.Capacity[c.Role] == 0 || c.Minutes < 1 || c.Minutes > 525600 || c.Risk < 1 || c.Risk > 5 || c.Reversible == nil || c.Cost == nil || *c.Cost < 0 || *c.Cost > 1e12 {
				return nil, fmt.Errorf("%s: check method, capacity, minutes, risk (1..5), reversibility and cost for %q", s.ID, c.Method)
			}
			methods[c.Method] = true
			for key, item := range c.Evidence {
				if b.Acceptance[key] == "" || strings.TrimSpace(item) == "" {
					return nil, fmt.Errorf("%s: invalid evidence %q", s.ID, key)
				}
			}
		}
	}
	done := map[string]bool{}
	var order []Step
	for len(order) < len(b.Steps) {
		prev := len(order)
		for _, s := range b.Steps {
			if done[s.ID] {
				continue
			}
			for _, dep := range s.After {
				if !ids[dep] {
					return nil, fmt.Errorf("%s: unknown dependency %q", s.ID, dep)
				}
			}
			if slices.ContainsFunc(s.After, func(dep string) bool { return !done[dep] }) {
				continue
			}
			done[s.ID] = true
			order = append(order, s)
		}
		if prev == len(order) {
			return nil, errors.New("cyclic step dependency")
		}
	}
	return order, nil
}

type lane struct {
	role string
	seat int
}

// latestGap finds the latest free non-preemptive interval before the
// earliest dependent step. A seat can have gaps between existing intervals.
func latestGap(busy []Slot, end time.Time, d time.Duration) time.Time {
	for _, s := range busy {
		if end.After(s.Start) && end.Add(-d).Before(s.End) {
			end = s.Start
		}
	}
	return end
}

func (b Brief) schedule(order []Step, choices map[string]Choice, from, finish time.Time) Plan {
	p := Plan{ID: execution.Digest([]any{b, choices})[:12], Start: finish}
	due := make(map[string]time.Time)
	occupied := map[lane][]Slot{}
	covered := map[string]bool{}
	for i := len(order) - 1; i >= 0; i-- {
		s := order[i]
		c := choices[s.ID]
		end := finish
		if t, ok := due[s.ID]; ok {
			end = t
		}
		duration := time.Duration(c.Minutes) * time.Minute
		slot := Slot{Step: s.ID, After: s.After, Choice: c}
		for seat := 1; seat <= b.Capacity[c.Role]; seat++ {
			e := latestGap(occupied[lane{c.Role, seat}], end, duration)
			if slot.Seat == 0 || e.After(slot.End) {
				slot.Seat = seat
				slot.End = e
				slot.Start = e.Add(-duration)
			}
		}
		key := lane{c.Role, slot.Seat}
		occupied[key] = append(occupied[key], slot)
		slices.SortFunc(occupied[key], func(a, b Slot) int { return b.Start.Compare(a.Start) })
		for _, dep := range s.After {
			if t, ok := due[dep]; !ok || slot.Start.Before(t) {
				due[dep] = slot.Start
			}
		}
		if slot.Start.Before(p.Start) {
			p.Start = slot.Start
		}
		p.Cost += *c.Cost
		p.PeakRisk = max(p.PeakRisk, c.Risk)
		if !*c.Reversible {
			p.Irreversible++
		}
		for k := range c.Evidence {
			covered[k] = true
		}
		p.Slots = append(p.Slots, slot)
	}
	slices.SortStableFunc(p.Slots, func(a, b Slot) int { return a.Start.Compare(b.Start) })
	for _, k := range slices.Sorted(maps.Keys(b.Acceptance)) {
		if !covered[k] {
			p.Missing = append(p.Missing, k)
		}
	}
	p.Slack = p.Start.Sub(from)
	p.SlackMinutes = p.Slack.Minutes()
	p.Feasible = p.Slack >= 0 && len(p.Missing) == 0
	return p
}
