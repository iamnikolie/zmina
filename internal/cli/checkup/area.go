// Package checkup is the area of zmina's checks on itself and its upkeep: zmina doctor, kit, the recovery report, the
// demo and templates, and the beat's upkeep (retention, the version note, the disk, the Go build cache, the daily cleanup).
package checkup

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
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
	commands.AddUnder("sys", build((*area).retentionCommand))
	commands.AddBeat("retention", beat((*area).retentionBeat))
	commands.AddBeat("versions", beat((*area).versionBeat))
	commands.AddBeat("disk", beat((*area).diskBeat))
	commands.AddBeat("gocache", beat((*area).goCacheBeat))
	commands.AddUnder("sys", build((*area).cleanupCommand))
	commands.AddBeat("cleanup", beat((*area).cleanupBeat))
	commands.AddBeat("kit-probe", beat((*area).kitProbeBeat))

	// Checks that other areas' tests read on their own.
	commands.AddCheck("rules", func(_ *cli.App, c *crew.Crew, _ *shift.State, add cli.Add) { checkRules(c, add) })
	commands.AddCheck("rank", func(_ *cli.App, c *crew.Crew, _ *shift.State, add cli.Add) { checkRank(c, add) })
	commands.AddCheck("selfjudged", func(_ *cli.App, c *crew.Crew, _ *shift.State, add cli.Add) { checkSelfJudged(c, add) })
	commands.AddCheck("node", func(a *cli.App, _ *crew.Crew, _ *shift.State, add cli.Add) { (&area{a}).checkNode(add) })
}
