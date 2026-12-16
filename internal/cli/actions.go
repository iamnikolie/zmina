package cli

import "github.com/iamnikolie/zmina/internal/mesh"

// MeshTransport is how this node reaches a peer: ssh, or the test's pipes.
func (a *App) MeshTransport() mesh.Transport {
	if a.PushTransport != nil {
		return a.PushTransport
	}

	return mesh.Exec{}
}
