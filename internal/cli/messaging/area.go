// Package messaging is the area of the lines a crew's roles are sent on this node: a role's lines and their queue (lines
// ls, retry, drop, unacked), acks, what a role said, notes for the dispatcher, reminders, alarms and a role put to sleep.
// Lines across crews and nodes are the mesh's.
package messaging

import (
	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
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

// The old names of the lines' commands: zmina queue (lines ls, retry, drop), pending (lines unacked) and inbox (lines
// show).
func init() {
	commands.Add(cli.GroupSetup, build((*area).queueAliases))
	commands.Add(cli.GroupSetup, func(a *cli.App) *cobra.Command { return a.AliasCommand("pending", "lines", "unacked") })
	commands.Add(cli.GroupSetup, func(a *cli.App) *cobra.Command { return a.InboxAliases() })
}

// Rang is what the beat does with an alarm that rang, over run: the line it says (cli.App.Rang).
func Rang(run *cli.App, r shift.Rung) (string, error) { return (&area{run}).rang(r) }
