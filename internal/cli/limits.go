package cli

import (
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
)

// LimitsSnapshot is how full the plans are as the beat judges the crew's thresholds by: read here, outside the state lock,
// because a Codex rollout is found by walking a directory and agy is a program to run. A plan no role of the crew bills is not read (a
// crew with no Codex seat never walks ~/.codex, one with no antigravity seat never runs agy). A crew whose thresholds are all off and that paces no scheduled run reads nothing, and the report is
// empty: the beat still ends a hold that is on the book (the share was turned off, or its reset time passed). Nil: the beat judges none, because the crew
// file does not load; the holds already on the book still hold until their reset time.
func (a *App) LimitsSnapshot(now time.Time) *limits.Report {
	c, err := a.LoadCrew()
	if err != nil {
		return nil
	}

	// The beat's first shift is built over this crew, not over a second parse of the file.
	a.CrewOnce = c

	if !c.LimitsThresholds().Any() && !PacesSchedules(c) {
		return &limits.Report{Policy: c.LimitsPolicy()}
	}

	var homes []limits.Home

	for _, name := range c.Names() {
		if c.Roles[name].IsCodex() {
			homes = c.CodexHomes()

			break
		}
	}

	r, err := limits.CollectCached(c.Layout().Limits(), homes, c.LimitsPolicy(), now)
	if err != nil {
		fmt.Fprintln(a.Err, "zmina: warning:", err)
	}

	// agy is asked only by a crew with an antigravity seat, and at most once every five minutes.
	if err := r.AddAntigravity(c.Layout().Limits(), c.AgyBin(), false, now); err != nil {
		fmt.Fprintln(a.Err, "zmina: warning:", err)
	}

	return &r
}

// PacesSchedules reports whether a scheduled run of the crew waits on the weekly pace: a role with a schedule, not pace: off, whose
// plan the crew file paces.
func PacesSchedules(c *crew.Crew) bool {
	p := c.LimitsPolicy()

	for _, name := range c.Names() {
		if r := c.Roles[name]; r.Scheduled() != nil && !r.Unpaced() && p.Paced(shift.PlanOf(r)) {
			return true
		}
	}

	return false
}

// PricesPath is the override file of the price table.
func PricesPath() string { return crew.ExpandHome("~/.zmina/prices.json") }

// BudgetOver is a crossed budget: its key in the state and the note the dispatcher hears.
type BudgetOver struct{ Key, Note string }
