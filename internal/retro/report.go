// Package retro summarizes completed weeks of ledger evidence. Inputs stay
// local. Only counts, fixed labels, roles and record IDs travel between crews.
package retro

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

const Format = 1

type Window struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end_exclusive"`
}

func Weeks(now time.Time, last string, n int) (Window, error) {
	if n < 1 || n > 16 {
		return Window{}, fmt.Errorf("--weeks must be between 1 and 16")
	}
	end, _ := time.Parse(time.DateOnly, learn.Monday(now, time.UTC))
	if last != "" {
		monday, err := time.Parse(time.DateOnly, last)
		if err != nil || monday.Weekday() != time.Monday || !monday.Before(end) {
			return Window{}, fmt.Errorf("--week must name the Monday of a completed UTC week")
		}
		end = monday.AddDate(0, 0, 7)
	}
	return Window{end.AddDate(0, 0, -7*n), end}, nil
}

func (w Window) includes(t time.Time) bool { return !t.Before(w.Start) && t.Before(w.End) }

type Input struct {
	Tasks        []task.Task
	Works        []work.Work
	Asks         []asks.Ask
	Later        []later.Item
	Entries      []coord.Entry
	Events       []events.Event
	DefaultCheck bool
}

type Week struct {
	Monday    string         `json:"monday"`
	EventDays int            `json:"event_days"`
	Done      int            `json:"tasks_done"`
	Delivered int            `json:"finished_works"`
	Accepted  int            `json:"acceptance_receipts"`
	Decisions int            `json:"open_decisions"`
	Overdue   int            `json:"aging_decisions"`
	Findings  int            `json:"new_findings"`
	Technical int            `json:"open_finding_lists"`
	Signals   map[string]int `json:"signals,omitempty"`
}

type Evidence struct {
	Kind          string   `json:"kind"`
	Role          string   `json:"role,omitempty"`
	Count         int      `json:"count"`
	Examples      []string `json:"examples,omitempty"`
	Days          int      `json:"days,omitempty"`
	Reworked      int      `json:"reworked,omitempty"`
	Other         int      `json:"other_tasks,omitempty"`
	OtherReworked int      `json:"other_reworked,omitempty"`
	Suggestion    string   `json:"suggestion"`
}

type Debt struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Since     time.Time `json:"since"`
	Count     int       `json:"count"`
	Decisions []string  `json:"decisions,omitempty"`
	Rework    []string  `json:"rework,omitempty"`
}

type Crew struct {
	Version       int        `json:"version"`
	Probe         string     `json:"probe,omitempty"`
	At            time.Time  `json:"observed"`
	Place         string     `json:"place"`
	Window        Window     `json:"window"`
	Weeks         []Week     `json:"weeks"`
	Briefs        []Evidence `json:"briefs"`
	Policies      []Evidence `json:"policies"`
	Procedures    []Evidence `json:"procedures"`
	Debt          []Debt     `json:"debt_now"`
	Finished      []string   `json:"finished_works"`
	Commitments   []string   `json:"open_works_now"`
	OpenDecisions []string   `json:"owner_decisions_now"`
	Problems      []string   `json:"problems"`
}

type Report struct {
	Org      string    `json:"org,omitempty"`
	Window   Window    `json:"window"`
	At       time.Time `json:"observed"`
	Crews    []Crew    `json:"crews"`
	Totals   []Week    `json:"totals"`
	Problems []string  `json:"problems"`
}

func weeks(w Window) []Week {
	var out []Week
	for start := w.Start; start.Before(w.End); start = start.AddDate(0, 0, 7) {
		out = append(out, Week{Monday: start.Format(time.DateOnly), Signals: map[string]int{}})
	}
	return out
}

func Collect(org string, w Window, now time.Time, crews []Crew, problems []string) Report {
	r := Report{Org: org, Window: w, At: now, Crews: crews, Totals: weeks(w), Problems: problems}
	for _, c := range crews {
		for _, p := range c.Problems {
			r.Problems = append(r.Problems, c.Place+": "+p)
		}
		for i, v := range c.Weeks {
			t := &r.Totals[i]
			t.Done += v.Done
			t.Delivered += v.Delivered
			t.Accepted += v.Accepted
			t.Decisions += v.Decisions
			t.Overdue += v.Overdue
			t.Technical += v.Technical
			t.Findings += v.Findings
			t.EventDays += v.EventDays
			for k, n := range v.Signals {
				t.Signals[k] += n
			}
		}
	}
	return r
}

func (c Crew) Validate(place, probe string, w Window, now time.Time) error {
	if c.Version != Format || c.Place != place || c.Probe != probe || probe == "" || c.Window != w || c.At.Before(now.Add(-coord.Fresh)) || c.At.After(now.Add(coord.ClockSkew)) {
		return fmt.Errorf("wrong, unsupported or stale retrospective")
	}
	expected := weeks(w)
	if len(c.Weeks) != len(expected) {
		return fmt.Errorf("incomplete retrospective")
	}
	for i, row := range c.Weeks {
		if row.Monday != expected[i].Monday || row.EventDays < 0 || row.EventDays > 7 || min(row.Done, row.Delivered, row.Accepted, row.Decisions, row.Overdue, row.Findings, row.Technical) < 0 {
			return fmt.Errorf("invalid retrospective week")
		}
	}
	return nil
}

// An open item's close date is unknown. A closed item's last ledger update
// approximates its close for the historical backlog, never for a permission.
func outstanding(created, updated, end time.Time, open bool) bool {
	return !created.IsZero() && created.Before(end) && (open || !updated.Before(end))
}

func decision(a asks.Ask) bool {
	// Without a recommendation even an explicit --decide or --security
	// request is stored as a check. Earlier decisions may have no class.
	return a.ForOwner() && a.Kind != asks.Decided && (a.Decides() || a.Kind == asks.Decision && !a.Looks())
}

func agedAt(a asks.Ask) time.Time {
	if !a.Until.IsZero() {
		return a.Until
	}
	return a.Created.AddDate(0, 0, 7)
}

// Analyze uses the same observable signal definitions and first partial day
// exclusion as learn counts. Never identify a violation by a missing event.
func Analyze(place, probe string, w Window, now time.Time, in Input) Crew {
	c := Crew{Version: Format, Place: place, Probe: probe, At: now, Window: w, Weeks: weeks(w)}
	rows := learn.Count(in.Events, time.UTC, place, "", w.Start.Format(time.DateOnly), w.End.AddDate(0, 0, -1).Format(time.DateOnly))
	for n := range c.Weeks {
		start := w.Start.AddDate(0, 0, n*7)
		end := start.AddDate(0, 0, 7)
		week := &c.Weeks[n]
		period := Window{start, end}
		for _, r := range rows {
			if r.Day < week.Monday || r.Day >= end.Format(time.DateOnly) {
				continue
			}
			week.EventDays++
			for signal := range r.Counts {
				week.Signals[signal] += r.Total(signal)
			}
		}
		for _, t := range in.Tasks {
			if t.State == task.Done && t.Closed != nil && period.includes(t.Closed.At) && t.Review == nil && t.Verify == nil {
				week.Done++
			}
		}
		for _, item := range in.Works {
			if item.State == work.Done && item.Closed != nil && period.includes(item.Closed.At) && len(item.Parents) == 0 {
				week.Delivered++
				c.Finished = append(c.Finished, item.ID)
			}
		}
		for _, e := range in.Entries {
			if e.Action == "accept" && period.includes(e.At) {
				week.Accepted++
			}
		}
		for _, a := range in.Asks {
			if decision(a) && outstanding(a.Created, a.Updated, end, a.Open()) {
				week.Decisions++
				if agedAt(a).Before(end) {
					week.Overdue++
				}
			}
		}
		for _, it := range in.Later {
			if strings.HasPrefix(it.Key, "review-minors:") && outstanding(it.Created, it.Updated, end, it.Open()) {
				week.Technical++
			}
		}
	}
	if len(rows) < len(c.Weeks)*7 {
		c.Problems = append(c.Problems, fmt.Sprintf("retained events cover %d of %d days", len(rows), len(c.Weeks)*7))
	}
	first := w.End
	if len(rows) > 0 {
		first, _ = time.Parse(time.DateOnly, rows[0].Day)
	}
	c.countFindings(in.Events, first)
	rework := c.patterns(in, first)
	c.backlog(in, rework)
	return c
}

// The successful review-minors event is emitted once per review. A
// previously parked line or a failed append adds no debt to this total.
var parkedFindings = regexp.MustCompile(`^([1-9][0-9]{0,5}) minor findings? of T-[0-9]+ parked in L-[0-9]+( |$)`)

func (c *Crew) countFindings(evs []events.Event, first time.Time) {
	seen := map[string]bool{}
	for _, e := range evs {
		if e.Event != "review-minors" || !task.ValidID(e.Task) || e.TS.Before(first) || !c.Window.includes(e.TS) || seen[e.Task] {
			continue
		}
		if parts := parkedFindings.FindStringSubmatch(e.Detail); parts != nil {
			seen[e.Task] = true
			n, _ := strconv.Atoi(parts[1])
			i := int(e.TS.Sub(c.Window.Start) / (7 * 24 * time.Hour))
			c.Weeks[i].Findings += n
		}
	}
}

func (c *Crew) backlog(in Input, rework map[string]bool) {
	for _, item := range in.Works {
		if item.State.Open() && len(item.Parents) == 0 {
			c.Commitments = append(c.Commitments, item.ID)
		}
	}
	decisions := map[string][]string{}
	for _, a := range in.Asks {
		if decision(a) && task.ValidID(a.Task) && c.Window.includes(a.Created) {
			decisions[a.Task] = append(decisions[a.Task], a.ID)
		}
		if !decision(a) || !a.Open() {
			continue
		}
		c.OpenDecisions = append(c.OpenDecisions, a.ID)
		if !a.Created.IsZero() && agedAt(a).Before(c.At) {
			c.Debt = append(c.Debt, Debt{ID: a.ID, Kind: "owner decision", Since: agedAt(a), Count: 1})
		}
	}
	for _, it := range in.Later {
		if !it.Open() || !strings.HasPrefix(it.Key, "review-minors:") {
			continue
		}
		debt := Debt{ID: it.ID, Kind: "deferred findings", Since: it.Created}
		for line := range strings.SplitSeq(it.Text, "\n") {
			if rest, ok := strings.CutPrefix(line, "- "); ok {
				id, _, _ := strings.Cut(rest, " ")
				if !task.ValidID(id) {
					continue
				}
				debt.Count++
				for _, ask := range decisions[id] {
					if !slices.Contains(debt.Decisions, ask) {
						debt.Decisions = append(debt.Decisions, ask)
					}
				}
				if rework[id] && !slices.Contains(debt.Rework, id) {
					debt.Rework = append(debt.Rework, id)
				}
			}
		}
		c.Debt = append(c.Debt, debt)
	}
	slices.SortFunc(c.Debt, func(a, b Debt) int { return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.ID, b.ID)) })
}
