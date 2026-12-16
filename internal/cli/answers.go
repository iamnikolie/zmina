package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

// NoSubcommand is the Args of a command that runs on its own and has commands under it: a word after it is no
// command of its, refused as cobra refuses one at the top, with the commands meant (cobra checks only the root so).
// help alone is let by: its run prints the help, as zmina help does at the top.
func NoSubcommand(cmd *cobra.Command, args []string) error {
	if len(args) == 0 || len(args) == 1 && args[0] == "help" {
		return nil
	}

	msg := fmt.Sprintf("unknown command %q for %q", args[0], cmd.CommandPath())

	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = 2 // cobra's default, which it sets only on the way to the root's suggestions
	}

	if meant := cmd.SuggestionsFor(args[0]); len(meant) > 0 {
		msg += "\n\nDid you mean this?\n"
		for _, m := range meant {
			msg += "\t" + m + "\n"
		}
	}

	return errors.New(msg)
}

// RefuseStrayWords gives every command under root that only groups others (no run of its own) noSubcommand: a word after it
// that is none of its commands is refused, exit 1, with the commands meant, where cobra printed the help and exited 0; with
// no word, or help, it prints its help as before.
func RefuseStrayWords(root *cobra.Command) {
	for _, c := range root.Commands() {
		if c.HasSubCommands() && c.Run == nil && c.RunE == nil && c.Args == nil {
			c.Args = NoSubcommand
			c.RunE = func(cmd *cobra.Command, _ []string) error { return cmd.Help() }
		}

		RefuseStrayWords(c)
	}
}
