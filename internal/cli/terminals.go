package cli

import (
	"context"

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
