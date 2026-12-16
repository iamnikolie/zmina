// Package reading is the area of commands that read for a role at a small cost: zmina read, grep, map, the read
// guard a role's hook runs, and zmina skill, the agent reference and the role texts zmina ships.
package reading

import (
	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
)

// area is the run as this area's commands see it.
type area struct{ *cli.App }

// commands are the area's commands (and its work for the beat), each added by its own file.
var commands cli.Registry

// Area is what the area adds to the run, for cmd to compose.
func Area() *cli.Registry { return &commands }

// build is a constructor over the area as one over the run: the same run, wrapped.
func build(f func(*area) *cobra.Command) func(*cli.App) *cobra.Command {
	return func(a *cli.App) *cobra.Command { return f(&area{a}) }
}
