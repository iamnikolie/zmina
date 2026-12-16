package cockpit

import (
	"context"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
)

// PeerCrew reads a page's crew key that names a crew of another node, <node>/<crew>, as the cockpit labels a peer's
// crews; ok false for this node's own crews.
func PeerCrew(key string) (node, crew string, ok bool) {
	node, crew, ok = strings.Cut(key, "/")
	if !ok || node == "" || crew == "" {
		return "", "", false
	}

	me, err := localnode.Open()
	if err != nil || node == me.Name {
		return "", "", false
	}

	return node, crew, true
}

// PeerAct sends the owner's answer to the node the item lives on, signed with the owner's key: that node does it as
// its own page would, and says what it did.
func PeerAct(ctx context.Context, node, op string, req mesh.TerminalRequest) (string, error) {
	me, err := localnode.Open()
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(ctx, peercli.PeerActTimeout)
	defer cancel()

	line, err := me.Act(ctx, mesh.Exec{}, node, op, req)
	if err != nil {
		return "", fmt.Errorf("%s: %w", node, err)
	}

	return line, nil
}

// MeshPeers is this node's name and its address book; why says when the peers cannot be read from here.
func MeshPeers() (string, []mesh.Peer, string) {
	n, err := localnode.Open()
	if err != nil {
		return "", nil, ""
	}

	peers, _ := n.Peers()
	if !n.HoldsOwnerKey() {
		return n.Name, peers, "read from the owner's node (it holds owner.key)"
	}

	return n.Name, peers, ""
}

func MeshFetch(ctx context.Context, node, kind string) ([]byte, error) {
	n, err := localnode.Open()
	if err != nil {
		return nil, err
	}

	return n.CrewStatus(ctx, mesh.Exec{}, node, kind)
}
