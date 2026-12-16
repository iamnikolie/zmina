// Package peercli addresses a peer and runs commands there using the mesh transport.
package peercli

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/mesh"
)

// PeerOf is the address book's entry for a node; a node not in it takes what an older zmina takes.
func PeerOf(me *mesh.Node, name string) mesh.Peer {
	book, _ := me.Peers()
	for _, p := range book {
		if p.Name == name {
			return p
		}
	}

	return mesh.Peer{Name: name}
}

// CertLine says where a certificate stands, and what to run when it should be renewed. level is ok, warn or fail.
func CertLine(c mesh.Cert, now time.Time) (level, text string) {
	state, at := c.State(now)
	renew := "on the owner's node run zmina node renew " + c.Name

	switch state {
	case mesh.CertValid:
		return "ok", fmt.Sprintf("expires %s (%s)", at.UTC().Format(time.DateOnly), InDays(at, now))
	case mesh.CertExpiring:
		return "warn", fmt.Sprintf("expires %s (%s): %s", at.UTC().Format(time.DateOnly), InDays(at, now), renew)
	case mesh.CertExpired:
		if at.IsZero() {
			return "fail", "its expiry does not read: " + renew
		}

		return "fail", fmt.Sprintf("expired %s (%s): it opens no session: %s", at.UTC().Format(time.DateOnly), InDays(at, now), renew)
	}

	return "warn", "no expiry (issued before certificates expired): it counts, and never runs out; once every node runs a " +
		"zmina that reads expiries, " + renew
}

// InDays is how far off a time is, in whole days (to the nearest), in words.
func InDays(at, now time.Time) string {
	days := int(math.Round(at.Sub(now).Hours() / 24))

	switch {
	case days == 0:
		return "today"
	case days == 1:
		return "in 1 day"
	case days == -1:
		return "1 day ago"
	case days < 0:
		return fmt.Sprintf("%d days ago", -days)
	}

	return fmt.Sprintf("in %d days", days)
}

// SplitAddress reads a <node>/<crew> address at the head of args: the address and the rest, ok false when the first
// argument names no address (a role of this crew, as before).
func SplitAddress(args []string) (mesh.Address, []string, bool, error) {
	if len(args) == 0 || !strings.Contains(args[0], "/") {
		return mesh.Address{}, args, false, nil
	}

	ad, err := mesh.ParseAddress(args[0])
	if err != nil || ad.Crew == "" {
		return mesh.Address{}, nil, false, fmt.Errorf("address %q: want <node>/<crew> (zmina node ls)", args[0])
	}

	return ad, args[1:], true, nil
}

func OlderPeer(p mesh.Peer) string {
	if p.StoresLong() {
		return ""
	}

	return fmt.Sprintf(" (it has not said it takes more: an older zmina, or not met directly; a zmina that stores "+
		"long lines takes %d)", mesh.BodyMax)
}
