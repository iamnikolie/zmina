// Package ruling is the area of the owner's rules and criteria: zmina rules (what zmina may decide in the owner's
// place, by kind of work), the criteria a checker holds drafts to, and how a task is routed to a seat.
package ruling

import (
	"context"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/rulework"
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
	commands.AddBeat("rules", beat(func(a *area, _ time.Time) { a.ruleBeat() }))
	commands.AddBeat("seat-back", beat(func(a *area, _ time.Time) { a.seatBackBeat() }))
}

// Pass is one pass of the rules over a run, as zmina _rules runs it: the takes that stopped before their end are ended,
// then every typed ask that waits for its facts is gathered. It returns the lines the pass says.
func Pass(ctx context.Context, run *cli.App) ([]string, error) { return (&area{run}).rulesPass(ctx) }

// Gather gathers the facts of one typed ask (id) with env, and keeps its rule's verdict, as a pass does.
func Gather(ctx context.Context, run *cli.App, c *crew.Crew, env loop.Env, id string) (string, error) {
	return (&area{run}).gatherRule(ctx, c, env, id)
}

// HostFor is the host the seat rule reads memory of in a run (RuleHost, or this machine).
func HostFor(run *cli.App) rulework.RuleHost { return (&area{run}).hostForRules() }
