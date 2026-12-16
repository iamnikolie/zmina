package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

// AliasCommand is an old name kept for a command that moved: hidden, it runs the new command (to: its words, and any flags
// it is given) on the same command tree with the arguments it was given, so its output, errors and exit code are the new
// command's. Then it says `zmina <old> is now zmina <new>` on the error stream, at most once a day for each crew and name
// (aliasNoticeDue) and never when the run was a hook's or the ticker's (aliasQuiet). Its parent is the caller's: an old name
// may sit under any command.
func (a *App) AliasCommand(old string, to ...string) *cobra.Command {
	return &cobra.Command{
		Use:         old,
		Short:       "Old name of zmina " + strings.Join(to, " "),
		Hidden:      true,
		Annotations: map[string]string{AliasTo: strings.Join(to, " ")},
		// The new command parses every flag, --help, --crew and --config among them.
		DisableFlagParsing: true,
		// The new command's run has printed its error already.
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			root := cmd.Root()
			root.SetArgs(append(append([]string{}, to...), args...))
			err := root.ExecuteContext(cmd.Context())
			a.OldNameNotice(cmd, strings.Join(to, " "))

			return err
		},
	}
}

// AliasTo is the annotation an old name keeps its new command's words in, for findCommand.
const AliasTo = "zmina-alias-to"

// InboxAliases are the old names of lines show: zmina inbox, inbox ls and inbox show.
func (a *App) InboxAliases() *cobra.Command {
	c := a.AliasCommand("inbox", "lines", "show")
	c.AddCommand(a.AliasCommand("ls", "lines", "show"), a.AliasCommand("show", "lines", "show"))

	return c
}
