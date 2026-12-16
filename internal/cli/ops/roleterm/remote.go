package roleterm

import (
	"context"

	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
)

// History is a role's screen history on node: this machine's own when node is "" or this node, through the mesh
// otherwise.
func (a Terminals) History(ctx context.Context, node, key, role string, lines int) (string, error) {
	n, err := remoteTerminalNode(node)
	if err != nil {
		return "", err
	}
	if n == nil {
		return a.history(key, role, lines)
	}
	return n.TerminalHistory(ctx, mesh.Exec{}, node, key, role, lines)
}

// List is the roles whose terminals node serves, using the same node resolution as History.
func (a Terminals) List(ctx context.Context, node string) ([]mesh.TerminalTarget, error) {
	n, err := remoteTerminalNode(node)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return a.list()
	}
	return n.TerminalList(ctx, mesh.Exec{}, node)
}

// Open opens a role's terminal on node, using the same node resolution as History.
func (a Terminals) Open(ctx context.Context, node, crew, role string, cols, rows uint16) (mesh.Terminal, error) {
	n, err := remoteTerminalNode(node)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return a.open(ctx, crew, role, cols, rows)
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
