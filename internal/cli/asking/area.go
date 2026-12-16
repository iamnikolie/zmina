// Package asking is the area of what waits on the owner: the to-do with its asks, actions and the lead's lift, the
// decisions made, and the parked list with its sweep.
package asking

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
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
	commands.AddBeat("todo", beat((*area).todoBeat))
	commands.AddBeat("later-sweep", beat((*area).laterSweepBeat))
}

// LedgerScan reads the task ledger as a sweep's scan does, and gives what came into it after the scan in a role's way
// (an open sweep, a task the role was handed, a task file that does not read): "" when nothing.
func LedgerScan(c *crew.Crew) (func(role string) string, error) {
	v := readLedger(c)

	return func(role string) string { return sweepRaced(c, v, role) }, v.err
}
