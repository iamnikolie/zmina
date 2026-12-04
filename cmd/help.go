package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// ownerHelp makes zmina and zmina --help the owner's page: his commands (ownerCommands) and one line to the rest; zmina help
// all is the whole list, by group, with the flags. Every other command's help is cobra's, as it was.
func (a *app) ownerHelp(root *cobra.Command) {
	full := root.HelpFunc()

	root.SetHelpFunc(func(c *cobra.Command, args []string) {
		if c != root {
			full(c, args)

			return
		}

		w := c.OutOrStdout()
		fmt.Fprintf(w, "%s\n\nUsage:\n  zmina <command> [flags]\n\nFor the owner:\n", root.Short)

		width := 0
		for _, n := range ownerCommands {
			width = max(width, len(n))
		}

		for _, n := range ownerCommands {
			if s, _, err := root.Find([]string{n}); err == nil && s != root {
				fmt.Fprintf(w, "  %-*s  %s\n", width, n, s.Short)
			}
		}

		fmt.Fprintln(w, "\nEvery command: zmina help all · one: zmina help <command> · for agents: zmina skill")
	})

	root.SetHelpCommand(&cobra.Command{
		Use:     "help [all | command]",
		Short:   "The owner's commands; help all lists every command, help <command> one",
		GroupID: "setup",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && args[0] == "all" {
				full(root, nil)

				return nil
			}

			c, _, err := root.Find(args)
			if c == nil || err != nil {
				return fmt.Errorf("no command %q: zmina help all lists them", strings.Join(args, " "))
			}

			c.InitDefaultHelpFlag()
			c.InitDefaultVersionFlag()

			return c.Help()
		},
	})
}
