package cmd

import (
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"

	"github.com/spf13/cobra"
)

// ownerLines are the owner's page's line for each of ownerCommands, short enough to read at a glance; the command's
// whole description stays in zmina help <command> and zmina <command> --help.
var ownerLines = map[string]string{
	"ls":        "The roles: who is up, who is down",
	"attach":    "Open a role's terminal",
	"peek":      "A role's state and the last lines of its screen",
	"send":      "Type a line into a role's prompt, or queue it",
	"decisions": "Rank pending choices and inspect changes or commitments",
	"todo":      "What waits on the owner: decisions, checks, waiting tasks",
	"later":     "The parked list: decisions and ideas put aside",
	"remind":    "Set a reminder for you, a role or another crew",
	"show":      "Any id in words: T-, A-, L-, S-, R-, LS-",
	"log":       "What happened on the shift, an event a line",
	"doc":       "Documents: versioned reports for the owner",
	"ui":        "Open the live status page of every crew",
	"usage":     "What the work cost: turns, tokens, dollars",
	"limits":    "How full the plans are, and what the crew does then",
	"up":        "Start roles (--all: every one down; --shift: lift a stop)",
	"down":      "End roles (--all except dispatcher, --shift includes it)",
}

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
				fmt.Fprintf(w, "  %-*s  %s\n", width, n, ownerLines[n])
			}
		}

		fmt.Fprintln(w, "\nTry zmina demo offline or browse starter crews with zmina template list")
		fmt.Fprintln(w, "Every command: zmina help all · one: zmina help <command> · for agents: zmina skill")
	})

	root.SetHelpCommand(&cobra.Command{
		Use:     "help [all | command]",
		Short:   "The owner's commands; help all lists every command, help <command> one",
		GroupID: "setup",
		// The topics a word may complete to, as cobra's own help command offers them, and all.
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
			parent, err := cli.FindCommand(root, args)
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

			c, err := cli.FindCommand(root, args)
			if c == nil || err != nil {
				return fmt.Errorf("no command %q: zmina help all lists them", strings.Join(args, " "))
			}

			c.InitDefaultHelpFlag()
			c.InitDefaultVersionFlag()

			return c.Help()
		},
	})
}
