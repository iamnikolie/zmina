package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/mesh"
)

// KnownNode refuses a line for a node that is neither this one nor in its address book: no round would ever hand it to
// anyone, so it would wait in the outbox for good. The refusal names the nodes and this node's crews; what names the
// command.
func KnownNode(me *mesh.Node, to mesh.Address, what string) error {
	if to.Node == me.Name {
		return nil
	}

	book, err := me.Peers()
	if err != nil {
		return err
	}

	nodes := []string{me.Name + " (this node)"}

	for _, p := range book {
		if p.Name == to.Node {
			return nil
		}

		nodes = append(nodes, p.Name)
	}

	return fmt.Errorf("%s to %s: no node %s in this node's address book, so the line would wait in the outbox and never leave; "+
		"nothing is queued. Nodes: %s; crews here: %s. A node not met yet is added first: zmina node peer add", what, to, to.Node,
		strings.Join(nodes, ", "), strings.Join(CrewKeys(), ", "))
}

// Queued says whether the line id still waits in this node's outbox.
func Queued(me *mesh.Node, id string) bool {
	out, _ := me.Outbox()

	return slices.ContainsFunc(out, func(e mesh.Envelope) bool { return e.ID == id })
}
