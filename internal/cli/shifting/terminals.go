package shifting

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/ops/roleterm"
	"golang.org/x/term"
)

// printTerminals prints the role terminals of this node, or of a mesh peer (node), one crew/role · state a line or as JSON:
// zmina attach with no role.
func (a *area) printTerminals(ctx context.Context, node string, asJSON bool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	targets, err := roleterm.For(a.App).List(ctx, node)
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
func (a *area) meshAttach(ctx context.Context, node, crew, role string) error {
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
	tty, err := roleterm.For(a.App).Open(ctx, node, crew, role, uint16(cols), uint16(rows))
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
