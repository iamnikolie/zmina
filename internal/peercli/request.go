package peercli

import (
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/space"
)

// AcrossLine is a line, or a request for a task, queued for a role on another node, to hand over once the crew lock is let
// go.
type AcrossLine struct {
	Me   *mesh.Node
	Env  mesh.Envelope
	Rec  message.CrewLineOut
	Node string
	// Space are the files of the organization's shared space a line between crews names, at their revisions.
	Space []space.Ref
}

// FarRef is a task or an ask named on another node of the crew: <node>/T-<n>, <node>/A-<n>. here says the node is this one: id is
// then the local one.
type FarRef struct {
	Node, ID string
	Here     bool
}
