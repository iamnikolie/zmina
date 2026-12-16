package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"
)

// printTerminals prints the role terminals of this node, or of a mesh peer (node), one crew/role · state a line or as JSON:
// zmina attach with no role.
func (a *app) printTerminals(ctx context.Context, node string, asJSON bool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	targets, err := a.TerminalList(ctx, node)
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(a.Out).Encode(targets)
	}
	for _, t := range targets {
		fmt.Fprintf(a.Out, "%s/%s · %s\n", t.Crew, t.Role, t.State)
	}
	return nil
}

// meshAttach attaches this terminal to a role's tmux client over the mesh (zmina attach <role> --node): the way to a
// node reached only through a relay, or one that calls in. Detach with Ctrl-B then D.
func (a *app) meshAttach(ctx context.Context, node, crew, role string) error {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return errors.New("attach --node needs a terminal")
	}
	cols, rows, err := term.GetSize(fd)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	tty, err := a.OpenTerminal(ctx, node, crew, role, uint16(cols), uint16(rows))
	if err != nil {
		return err
	}
	defer func() { _ = tty.Close() }()
	old, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer func() { _ = term.Restore(fd, old) }()
	sizes := make(chan os.Signal, 1)
	signal.Notify(sizes, syscall.SIGWINCH)
	defer signal.Stop(sizes)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-sizes:
				if x, y, e := term.GetSize(fd); e == nil {
					_ = tty.Resize(uint16(x), uint16(y))
				}
			}
		}
	}()
	go func() { _, _ = io.Copy(tty, os.Stdin) }()
	_, err = io.Copy(a.Out, tty)
	return err
}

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
