package limits

import (
	"fmt"
	"math"
	"time"
)

// The lengths of the long windows the pace is read on: Claude's 7 days and Codex's week are both a week.
const weekLength = 7 * 24 * time.Hour

// Pace is how a plan's long window (Claude's 7 days, Codex's week) is spent against the share of it gone: the pace line is the
// share of the window's time gone, and a plan above it spends faster than the window lasts. Scheduled and loop work goes only
// while its plan is not above the line; work the owner or a role asks for is not paced.
type Pace struct {
	Plan   Plan   `json:"plan"`
	Window string `json:"window"`
	// Used is the percent of the window spent; for an estimated pace it is the line itself.
	Used float64 `json:"used"`
	// Line is the percent of the window's time gone at the moment the pace was read.
	Line float64 `json:"line"`
	// Resets is when the window ends: the reading's reset, or for a stale reading the reset it would have now (a week on, as
	// many times as it passed).
	Resets time.Time `json:"resets"`
	// Estimated is set when the reading is stale (its reset passed, or it is older than StaleAfter): the plan is counted on the
	// line, neither under nor above it, so a plan whose sessions sleep does not keep loop work back.
	Estimated bool `json:"estimated,omitempty"`
}

// Ahead reports whether the plan spends faster than its window lasts: its share used is above the share of time gone. An
// estimated pace is never ahead.
func (p Pace) Ahead() bool { return !p.Estimated && p.Used > p.Line }

// String is the pace as `zmina limits` says it: `claude 41% with 37% of the week gone: ahead of pace`, `codex unknown, 52% of the
// week gone: counted on pace`.
func (p Pace) String() string {
	gone := fmt.Sprintf("%.0f%% of the week gone", math.Floor(p.Line))

	switch {
	case p.Estimated:
		return fmt.Sprintf("%s unknown, %s: counted on pace", p.Plan, gone)
	case p.Ahead():
		return fmt.Sprintf("%s %.0f%% with %s: ahead of pace", p.Plan, math.Round(p.Used), gone)
	}

	return fmt.Sprintf("%s %.0f%% with %s: under pace", p.Plan, math.Round(p.Used), gone)
}

// paceOf is the pace of one long window, read at at and judged at now; false when the window was never read or gave no reset,
// for then there is no line to read it against.
func paceOf(plan Plan, window string, w *Window, now time.Time) (Pace, bool) {
	if w == nil || w.Resets == nil {
		return Pace{}, false
	}

	reset := *w.Resets
	if !reset.After(now) {
		// A reset that passed: the window it ended was followed by others of the same length.
		periods := now.Sub(reset)/weekLength + 1
		reset = reset.Add(periods * weekLength)
	}

	left := reset.Sub(now)
	if left > weekLength {
		left = weekLength
	}

	p := Pace{Plan: plan, Window: window, Used: w.Used, Resets: reset}
	p.Line = 100 * (1 - float64(left)/float64(weekLength))

	if w.Stale {
		p.Used, p.Estimated = p.Line, true
	}

	return p, true
}

// Paces are the paces of both plans' long windows as of now, Claude's first; a plan with no reading or no reset has none. The
// report's windows must already be judged (Collect does it).
func (r Report) Paces(now time.Time) []Pace {
	var out []Pace

	if c := r.Claude; c != nil {
		if p, ok := paceOf(PlanClaude, WindowSevenDay, c.SevenDay, now); ok {
			out = append(out, p)
		}
	}

	if c := r.Codex; c != nil {
		if p, ok := paceOf(PlanCodex, WindowWeek, c.Week, now); ok {
			out = append(out, p)
		}
	}

	return out
}

// PaceOf is the pace of one plan in the report; false when it has none.
func (r Report) PaceOf(plan Plan) (Pace, bool) {
	for _, p := range r.Pace {
		if p.Plan == plan {
			return p, true
		}
	}

	return Pace{}, false
}

// Paced reports whether the policy paces a plan's scheduled and loop work.
func (p Policy) Paced(plan Plan) bool {
	switch plan {
	case PlanClaude:
		return p.Claude.Pace
	case PlanCodex:
		return p.Codex.Pace
	}

	return false
}

// LoopWaits reports whether scheduled or loop work for a plan waits at the report's pace: the policy paces the plan and the plan is
// ahead of pace. A plan with no pace (no reading, no reset) does not keep it back: nothing is guessed against it.
func (r Report) LoopWaits(plan Plan) (Pace, bool) {
	if !r.Policy.Paced(plan) {
		return Pace{}, false
	}

	p, ok := r.PaceOf(plan)

	return p, ok && p.Ahead()
}
