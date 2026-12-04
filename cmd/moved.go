package cmd

import "github.com/spf13/cobra"

// movedCommands are the old top-level names of the rare commands that moved under a word of their own: retire under crew,
// deployed under task, connect under ui, move under seat, space under org. Each runs the new command, as an old name does.
func movedCommands(a *app) []*cobra.Command {
	return []*cobra.Command{
		a.aliasCommand("retire", "crew", "retire"),
		a.aliasCommand("deployed", "task", "deployed"),
		a.aliasCommand("connect", "ui", "connect"),
		a.aliasCommand("move", "seat", "move"),
		a.aliasCommand("space", "org", "space"),
	}
}
