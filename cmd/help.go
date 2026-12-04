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
		fmt.Fprintf(w, "%s\n\n", root.Short)

		if line := nameLine(root); line != "" {
			fmt.Fprintf(w, "%s\n\n", line)
		}

		fmt.Fprint(w, "Usage:\n  zmina <command> [flags]\n  zmina <name> [<crew>] <command> [flags]\n\nFor the owner:\n")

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
		// The topics a word may complete to, as cobra's own help command offers them, and all.
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
			parent, err := findCommand(root, args)
			if err != nil {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}

			var topics []cobra.Completion

			if len(args) == 0 && strings.HasPrefix("all", toComplete) {
				topics = append(topics, cobra.CompletionWithDesc("all", "every command"))
			}

			for _, c := range parent.Commands() {
				if (c.IsAvailableCommand() || c == cmd) && strings.HasPrefix(c.Name(), toComplete) {
					topics = append(topics, cobra.CompletionWithDesc(c.Name(), c.Short))
				}
			}

			return topics, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && args[0] == "all" {
				full(root, nil)

				return nil
			}

			c, err := findCommand(root, args)
			if c == nil || err != nil {
				return fmt.Errorf("no command %q: zmina help all lists them", strings.Join(args, " "))
			}

			c.InitDefaultHelpFlag()
			c.InitDefaultVersionFlag()

			return c.Help()
		},
	})
}
