// Package learning is the area of what a crew learns: zmina learn (the daily pass, the retro, sharing lessons with
// other crews), zmina lesson (the lessons a role is given, and their pruning) and zmina memory (the roles' memory
// files), with the work each one does on the ticker's beat.
package learning

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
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
	commands.AddBeat("lessons", beat((*area).lessonsBeat))
	commands.AddBeat("prune", beat((*area).pruneBeat))
	commands.AddBeat("learn", beat((*area).learnBeat))
	commands.AddBeat("memory", beat((*area).memoryBeat))
}
