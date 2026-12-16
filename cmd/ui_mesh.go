package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/mesh"
)

// meshPeers is this node's name and its address book; why says when the peers cannot be read from here.
func meshPeers() (string, []mesh.Peer, string) {
	n, err := cli.OpenNode()
	if err != nil {
		return "", nil, ""
	}

	peers, _ := n.Peers()
	if !n.HoldsOwnerKey() {
		return n.Name, peers, "read from the owner's node (it holds owner.key)"
	}

	return n.Name, peers, ""
}

func meshFetch(ctx context.Context, node, kind string) ([]byte, error) {
	n, err := cli.OpenNode()
	if err != nil {
		return nil, err
	}

	return n.CrewStatus(ctx, mesh.Exec{}, node, kind)
}

// cockpitSnapshot is this node's crews and every peer's, each peer's keys named node/crew.
func (a *app) cockpitSnapshot(peers *board.PeerCache) board.Snapshot {
	snap := a.uiSnapshot()
	if peers == nil {
		board.MarkDormant(&snap)

		return snap
	}

	peers.Refresh()
	self, nodes, snaps, _ := peers.Nodes()

	snap.Self = self
	if self != "" {
		local := board.Node{Name: self, Self: true, State: "self", Seen: snap.Now, Crews: []string{}}
		for i := range snap.Crews {
			snap.Crews[i].Node = self
			local.Crews = append(local.Crews, snap.Crews[i].Key)
		}

		sort.Strings(local.Crews)
		snap.Nodes = append(snap.Nodes, local)
	}

	for _, n := range nodes {
		if p := snaps[n.Name]; p != nil {
			stale := n.State != "fresh"
			for _, cv := range p.Crews {
				n.Crews = append(n.Crews, n.Name+"/"+cv.Key)
			}

			board.MergePeer(&snap, *p, n.Name, stale)
			sort.Strings(n.Crews)
		}

		snap.Nodes = append(snap.Nodes, n)
	}

	snap.SortAll()
	board.MarkDormant(&snap)

	return snap
}

// localStatus serves crew/status to the owner's cockpit: this node's crews only, never its peers'.
func (a *app) localStatus(kind string) ([]byte, error) {
	switch kind {
	case "":
		snap := a.uiSnapshot()

		return json.Marshal(snap)
	case "cost":
		return json.Marshal(a.readUICost())
	}

	// work:<crew>/<W-n> is the page of a work of a crew here, which the owner's cockpit opens for a card of this node.
	if ref, ok := strings.CutPrefix(kind, "work:"); ok {
		key, id, ok := strings.Cut(ref, "/")
		if !ok {
			return nil, errors.New("crew status: work:<crew>/<W-n>")
		}

		c, err := a.CrewApp(key)
		if err != nil {
			return nil, err
		}

		p, err := c.workPage(key, id, nil)
		if err != nil {
			return nil, err
		}

		return json.Marshal(p)
	}

	return nil, errors.New("crew status: kind is empty, cost or work:<crew>/<W-n>")
}
