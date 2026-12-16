// Package spending is the area of what a crew spends and how fast: usage, limits and their holds, the pace of
// background work, the budget, the morning summary, flow, report and benchmark.
package spending

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
)

// area is the run as this area's commands see it.
type area struct{ *cli.App }

// commands are the area's commands and its work for the beat, each added by its own file.
var commands cli.Registry

// Area is what the area adds to the run, for cmd to compose.
func Area() *cli.Registry { return &commands }

// build is a constructor over the area as one over the run: the same run, wrapped.
func build(f func(*area) *cobra.Command) func(*cli.App) *cobra.Command {
	return func(a *cli.App) *cobra.Command { return f(&area{a}) }
}

// beat is work for the beat over the area as over the run.
func beat(f func(*area, time.Time)) func(*cli.App, time.Time) {
	return func(a *cli.App, now time.Time) { f(&area{a}, now) }
}

func init() {
	commands.AddCompose(func(a *cli.App, s *shift.Shift) { s.ScoutTask = (&area{a}).scoutTask })
	commands.AddBeat("budget", beat((*area).budgetTick))
	commands.AddBeat("morning", beat((*area).morningTick))
	commands.AddBeat("pace", beat(func(a *area, _ time.Time) { a.paceBeat() }))
}
