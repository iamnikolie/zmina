package cli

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

	"golang.org/x/term"
	"github.com/iamnikolie/zmina/internal/mesh"
)

// TerminalHistory is a role's screen history on node: this machine's own when node is "" or this node, through the mesh
// otherwise.
func (a *App) TerminalHistory(ctx context.Context, node, key, role string, lines int) (string, error) {
	if here, err := a.isHere(node); err != nil || here {
		if err != nil {
			return "", err
		}

		return a.Local(a).History(key, role, lines)
	}

	n, err := OpenNode()
	if err != nil {
		return "", err
	}

	return n.TerminalHistory(ctx, mesh.Exec{}, node, key, role, lines)
}

// TerminalList is the roles whose terminals node serves, as TerminalHistory reaches it.
func (a *App) TerminalList(ctx context.Context, node string) ([]mesh.TerminalTarget, error) {
	if here, err := a.isHere(node); err != nil || here {
		if err != nil {
			return nil, err
		}

		return a.Local(a).List()
	}

	n, err := OpenNode()
	if err != nil {
		return nil, err
	}

	return n.TerminalList(ctx, mesh.Exec{}, node)
}

// OpenTerminal opens a role's terminal on node, as TerminalHistory reaches it.
func (a *App) OpenTerminal(ctx context.Context, node, crew, role string, cols, rows uint16) (mesh.Terminal, error) {
	if here, err := a.isHere(node); err != nil || here {
		if err != nil {
			return nil, err
		}

		return a.Local(a).Open(ctx, crew, role, cols, rows)
	}

	n, err := OpenNode()
	if err != nil {
		return nil, err
	}

	return n.OpenTerminal(ctx, mesh.Exec{}, node, crew, role, cols, rows)
}

// isHere says whether node is this machine: "" or this node's own name.
func (a *App) isHere(node string) (bool, error) {
	if node == "" {
		return true, nil
	}

	n, err := OpenNode()
	if err != nil {
		return false, err
	}

	return node == n.Name, nil
}

// PrintTerminals prints the role terminals of this node, or of a mesh peer (node), one crew/role · state a line or as JSON:
// zmina attach with no role.
func (a *App) PrintTerminals(ctx context.Context, node string, asJSON bool) error {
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

// MeshAttach attaches this terminal to a role's tmux client over the mesh (zmina attach <role> --node): the way to a
// node reached only through a relay, or one that calls in. Detach with Ctrl-B then D.
func (a *App) MeshAttach(ctx context.Context, node, crew, role string) error {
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
