package cmd

import "github.com/spf13/cobra"

// movedCommands are the old top-level names of the rare commands that moved under a word of their own: retire under crew,
// deployed under task, connect under ui, move under seat, space under org. Each runs the new command, as an old name does.
func movedCommands(a *app) []*cobra.Command {
	return []*cobra.Command{
		a.AliasCommand("retire", "crew", "retire"),
		a.AliasCommand("deployed", "task", "deployed"),
		a.AliasCommand("connect", "ui", "connect"),
		a.AliasCommand("move", "seat", "move"),
		a.AliasCommand("space", "org", "space"),
	}
}
