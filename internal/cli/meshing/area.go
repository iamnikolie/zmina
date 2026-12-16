// Package meshing is the area of the mesh: this node and its certificates, the address book and its sync, the
// organization with its lines, dispatch, lists and shared space, lines and tells across crews and nodes with their
// receipts and reports, a role's moves, hops, roaming and twins, the courier, far closes and a lead's answers across,
// tasks asked of other nodes and their outcomes, a pass, and where roles are placed over the nodes.
package meshing

import (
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
	return func(a *cli.App) *cobra.Command { return f(&area{App: a}) }
}
