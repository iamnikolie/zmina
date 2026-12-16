package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// terminalAliases keeps the old names: terminal ls [node] is attach [--node node], terminal attach is attach.
func (a *app) terminalAliases() *cobra.Command {
	c := &cobra.Command{Use: "terminal", Short: "Old name of zmina attach", Hidden: true}
	list := a.AliasCommand("ls", "attach")
	run := list.RunE
	list.RunE = func(cmd *cobra.Command, args []string) error {
		words, err := terminalListWords(cmd.Root().PersistentFlags(), args)
		if err != nil {
			cmd.SilenceErrors = false
			return err
		}
		return run(cmd, words)
	}
	c.AddCommand(list, a.AliasCommand("attach", "attach"))
	return c
}

// terminalListWords turns terminal ls's words into attach's: its one node goes as --node. The words come unparsed, so a
// persistent flag's value (--crew <file>) stays with its flag.
func terminalListWords(flags *pflag.FlagSet, args []string) ([]string, error) {
	words, nodes := []string{}, 0
	for i := 0; i < len(args); i++ {
		w := args[i]
		if strings.HasPrefix(w, "-") {
			words = append(words, w)
			name := strings.TrimLeft(w, "-")
			f := flags.Lookup(name)
			if f == nil && len(name) == 1 {
				f = flags.ShorthandLookup(name)
			}
			if f != nil && f.NoOptDefVal == "" && !strings.Contains(w, "=") && i+1 < len(args) {
				i++
				words = append(words, args[i])
			}
			continue
		}
		nodes++
		words = append(words, "--node="+w)
	}
	if nodes > 1 {
		return nil, fmt.Errorf("accepts at most 1 arg(s), received %d", nodes)
	}
	return words, nil
}
