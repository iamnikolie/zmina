package cli

import (
	"fmt"

	"github.com/iamnikolie/zmina/internal/mesh"
)

// CrewSyncRefusal is why a push to the peer is not even tried, "" when its last session said crew_sync: a zmina from before
// the push does not know the op, so the owner's node never sends it one (the same guard as a certificate with an expiry,
// checkLife).
func CrewSyncRefusal(p mesh.Peer) string {
	switch {
	case p.Cert == nil || p.OK.IsZero():
		return fmt.Sprintf("%s: no session with it yet, so it has not said crew_sync: zmina node sync first", p.Name)
	case !p.CrewSync:
		return fmt.Sprintf("%s did not say crew_sync in its last session: a zmina from before crew push, or no session since this one "+
			"was installed: update it, then zmina node sync", p.Name)
	}

	return ""
}

// MeshTransport is how this node reaches a peer: ssh, or the test's pipes.
func (a *App) MeshTransport() mesh.Transport {
	if a.PushTransport != nil {
		return a.PushTransport
	}

	return mesh.Exec{}
}
