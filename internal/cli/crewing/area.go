// Package crewing is the area of the crew file and its seats: the crew's versions and putting one back, the file sent to a
// node and taken from one, the clone it is in and shared over git with the nodes, and a seat added, changed, merged,
// placed, promoted or removed.
package crewing

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/mesh"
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

func init() {
	// The clone the crew file is in is fetched now and then, so that the next beat sees it behind its remote; the file goes
	// on from there by itself: its commits pushed, a peer's other file fetched at once, a start the commits ask of this node.
	commands.AddBeat("source-fetch", func(a *cli.App, now time.Time) { (&area{a}).sourceFetchBeat(now) })
	commands.AddBeat("source-share", func(a *cli.App, now time.Time) { a.PrintTick((&area{a}).sourceShareBeat(now)) })
}

// CrewPut is a crew file put here from a node of the mesh (zmina crew push from there), over run.
func CrewPut(run *cli.App) func(key string, payload []byte, base string, create bool, by string) (mesh.CrewPutResult, error) {
	return (&area{run}).localCrewPut
}

// The crew file this node takes from a peer is what the area answers for the mesh.
func init() {
	commands.AddServices(func(a *cli.App, svc *mesh.TerminalServices) { svc.CrewPut = (&area{a}).localCrewPut })
}
