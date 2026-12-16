package messaging

import (
	"github.com/spf13/cobra"
)

// inboxAliases are the old names of lines show: zmina inbox, inbox ls and inbox show.
func (a *area) inboxAliases() *cobra.Command {
	c := a.AliasCommand("inbox", "lines", "show")
	c.AddCommand(a.AliasCommand("ls", "lines", "show"), a.AliasCommand("show", "lines", "show"))

	return c
}
