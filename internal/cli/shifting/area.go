// Package shifting is the area of the shift itself: init, ls, up, down and restart of the roles, peek and explain of one,
// attach to its terminal, the ticker that beats the shift and its launchd and systemd units, watches, rotations, the
// state file and its lock, and a crew retired.
package shifting

import (
	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
)

// area is the run as this area's commands see it.
type area struct{ *cli.App }

// commands are the area's commands, each added by its own file.
var commands cli.Registry

// Area is what the area adds to the run, for cmd to compose.
func Area() *cli.Registry { return &commands }

// build is a constructor over the area as one over the run: the same run, wrapped.
func build(f func(*area) *cobra.Command) func(*cli.App) *cobra.Command {
	return func(a *cli.App) *cobra.Command { return f(&area{a}) }
}

func init() {
	commands.AddUnder("sys", build((*area).stateCommand))
	commands.AddUnder("sys", build((*area).lockCommand))
	commands.AddUnder("sys", build((*area).rotationCommand))
	commands.AddUnder("crew", build((*area).retireCommand))
}
