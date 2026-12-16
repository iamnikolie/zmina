package cmd

import (
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"

	"github.com/spf13/cobra"
)

// findCommand finds the command args name as root.Find does, going through an old name to the command it runs, the words
// after it included: help rotation abort is the help of sys rotation abort. An old name parses no words itself, so Find stops
// at it with the rest of them.
func findCommand(root *cobra.Command, args []string) (*cobra.Command, error) {
	c, rest, err := root.Find(args)
	if err != nil || c == nil {
		return c, err
	}

	if to, ok := c.Annotations[cli.AliasTo]; ok {
		c, _, err = root.Find(append(strings.Fields(to), rest...))
	}

	return c, err
}
