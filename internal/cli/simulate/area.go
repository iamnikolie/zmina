// Package simulate is the area of zmina sys sim: whole shifts of a crew run against a simulated world (its clock,
// tmux, peers and faults), each command line through a fresh root that cmd's run gives it (cli.App.Root).
package simulate

import (
	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
)

// area is the run as this area's commands see it.
type area struct{ *cli.App }

// commands are the area's commands, each added by its own file.
var commands cli.Registry

// Commands are the area's commands, for cmd to add: sim hangs under sys.
func Commands() []cli.Command { return commands.Commands() }

// build is a constructor over the area as one over the run: the same run, wrapped.
func build(f func(*area) *cobra.Command) func(*cli.App) *cobra.Command {
	return func(a *cli.App) *cobra.Command { return f(&area{a}) }
}

func init() { commands.AddUnder("sys", build((*area).simCommand)) }
