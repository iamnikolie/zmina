package acceptance

import (
	"errors"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/work"
)

type Reading struct {
	Metric   string    `json:"metric"`
	Unit     string    `json:"unit"`
	Value    *float64  `json:"value"`
	Observed time.Time `json:"observed_at"`
	Source   string    `json:"source"`
}

type Measurement struct {
	Reading
	Delivery string  `json:"delivery"`
	Delta    float64 `json:"delta"`
	Met      bool    `json:"target_met"`
}

type Due struct {
	Key      string    `json:"key"`
	Date     time.Time `json:"date"`
	Pending  bool      `json:"pending"`
	Reminder string    `json:"reminder,omitempty"`
	Observed time.Time `json:"observed_at,omitzero"`
}

type Report struct {
	Work          string       `json:"work"`
	State         work.State   `json:"state"`
	Requested     time.Time    `json:"requested_at"`
	RequestSource string       `json:"request_source"`
	Closed        time.Time    `json:"closed_at,omitzero"`
	Confirmed     time.Time    `json:"confirmed_at,omitzero"`
	LeadSeconds   *float64     `json:"request_to_confirmation_seconds,omitempty"`
	Approved      string       `json:"approved_record,omitempty"`
	Goal          *Goal        `json:"goal,omitempty"`
	Checks        []Due        `json:"checks,omitempty"`
	Latest        *Measurement `json:"latest,omitempty"`
}

// ReportFor keeps an unconfirmed manual closure distinct from a work
// verified against an acceptance plan. Unknown request times use creation.
func ReportFor(w work.Work, r Record, now time.Time) Report {
	out := Report{Work: w.ID, State: w.State, Requested: w.Created, RequestSource: "work creation", Goal: r.Plan.Goal}
	if !r.Plan.Requested.IsZero() {
		out.Requested = r.Plan.Requested
		out.RequestSource = "owner"
	}
	if w.Closed == nil {
		return out
	}
	out.Closed = w.Closed.At
	if w.State != work.Done || w.Closed.Acceptance == "" {
		return out
	}
	out.Confirmed = w.Closed.At
	out.Approved = w.Closed.Acceptance
	lead := out.Confirmed.Sub(out.Requested).Seconds()
	if lead >= 0 && !out.Requested.IsZero() {
		out.LeadSeconds = &lead
	}
	g := out.Goal
	if g == nil {
		return out
	}
	for _, m := range r.Measures {
		if m.Delivery == out.Approved && (out.Latest == nil || m.Observed.After(out.Latest.Observed)) {
			out.Latest = &m
		}
	}
	out.Checks = []Due{{Key: "week", Date: out.Confirmed.Add(7 * 24 * time.Hour)}, {Key: "target", Date: g.Due}}
	for i := range out.Checks {
		d := &out.Checks[i]
		d.Reminder = r.Reminders[ReminderKey(out.Approved, d.Key)]
		if out.Latest != nil && !out.Latest.Observed.Before(d.Date) {
			d.Observed = out.Latest.Observed
		}
		d.Pending = d.Observed.IsZero() && !now.Before(d.Date)
	}
	return out
}

func ReminderKey(delivery, kind string) string { return "acceptance/" + delivery + "/" + kind }

// Measure is a post-delivery reading supplied by the owner from a named
// source. No value is inferred from completion, revenue or user activity.
func (r *Record) Measure(w work.Work, v Reading, now time.Time) error {
	report := ReportFor(w, *r, now)
	g := report.Goal
	if g == nil || report.Confirmed.IsZero() {
		return errors.New("need an independently confirmed delivery with a goal")
	}
	if v.Metric != g.Metric || v.Unit != g.Unit || v.Value == nil || strings.TrimSpace(v.Source) == "" {
		return errors.New("reading must match the metric and unit and name a value and source")
	}
	if v.Observed.Before(report.Confirmed) || v.Observed.After(now) {
		return errors.New("observation must be between delivery and now")
	}
	for _, m := range r.Measures {
		if m.Delivery == report.Approved && m.Observed.Equal(v.Observed) {
			if digest(m.Reading) == digest(v) {
				return nil
			}
			return errors.New("another reading is already recorded at this time")
		}
	}
	met := *v.Value >= *g.Target
	if *g.Target < *g.Baseline {
		met = *v.Value <= *g.Target
	}
	r.Measures = append(r.Measures, Measurement{Reading: v, Delivery: report.Approved, Delta: *v.Value - *g.Baseline, Met: met})
	return nil
}
