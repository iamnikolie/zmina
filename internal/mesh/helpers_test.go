package mesh

import (
	"crypto/ed25519"
	"time"
)

// Sign issues a certificate for name and key with the owner's private key, counting for DefaultCertLife from now.
func Sign(owner ed25519.PrivateKey, name string, key ed25519.PublicKey, now time.Time) (Cert, error) {
	return SignFor(owner, name, key, now, DefaultCertLife)
}

// met records a peer that proved its certificate, the longest body it takes (0: it told none), and the nodes it told
// of: a told node is kept only with a certificate this owner signed, and only its ssh addresses. Which told nodes
// the peer reaches itself decides what this node lets it carry.
func (n *Node) met(cert Cert, told []Peer, bodyMax int, now time.Time) error {
	return n.metCapabilities(cert, told, bodyMax, false, now)
}

func (n *Node) metCapabilities(cert Cert, told []Peer, bodyMax int, reports bool, now time.Time, publications ...bool) error {
	return n.metPeer(cert, told, Peer{BodyMax: bodyMax, ReportsV1: reports,
		ReportsV2: reports && len(publications) > 0 && publications[0]}, now)
}
