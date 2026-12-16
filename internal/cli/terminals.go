package cli

import (
	"context"

	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
)

// TerminalHistory is a role's screen history on node: this machine's own when node is "" or this node, through the mesh
// otherwise.
func (a *App) TerminalHistory(ctx context.Context, node, key, role string, lines int) (string, error) {
	n, err := remoteTerminalNode(node)
	if err != nil {
		return "", err
	}
	if n == nil {
		return a.localTerminalHistory(key, role, lines)
	}
	return n.TerminalHistory(ctx, mesh.Exec{}, node, key, role, lines)
}

// TerminalList is the roles whose terminals node serves, as TerminalHistory reaches it.
func (a *App) TerminalList(ctx context.Context, node string) ([]mesh.TerminalTarget, error) {
	n, err := remoteTerminalNode(node)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return a.localTerminals()
	}
	return n.TerminalList(ctx, mesh.Exec{}, node)
}

// OpenTerminal opens a role's terminal on node, as TerminalHistory reaches it.
func (a *App) OpenTerminal(ctx context.Context, node, crew, role string, cols, rows uint16) (mesh.Terminal, error) {
	n, err := remoteTerminalNode(node)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return a.localTerminal(ctx, crew, role, cols, rows)
	}
	return n.OpenTerminal(ctx, mesh.Exec{}, node, crew, role, cols, rows)
}

// remoteTerminalNode returns the caller for a mesh request, or nil for a local terminal.
func remoteTerminalNode(node string) (*mesh.Node, error) {
	if node == "" {
		return nil, nil
	}
	n, err := localnode.Open()
	if err != nil {
		return nil, err
	}
	if node == n.Name {
		return nil, nil
	}
	return n, nil
}
