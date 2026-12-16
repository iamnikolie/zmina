// Package localnode discovers the crews on this machine and reports their health to mesh peers.
package localnode

import (
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/txt"
)

// OtherCrews names the crews called key this node knows of, each with how it stands, leaving out skip. A node's
// default crew is every node's first crew, so that name says nothing and none are listed for it.
func OtherCrews(key string, skip mesh.Address) []string {
	if key == "" || key == "default" {
		return nil
	}

	me, err := mesh.Open(MeshDir())
	if err != nil {
		return nil
	}

	var out []string

	// Asked about a crew elsewhere, this node's crew of that name counts; asked about this one, it is the one asked of.
	if here := (mesh.Address{Node: me.Name, Crew: key}); skip.Node != "" && skip != here {
		if c, err := LocalCrew(key); err == nil {
			if h, ok := HealthOf(c); ok {
				out = append(out, here.String()+" ("+h.Why()+")")
			}
		}
	}

	book, _ := me.Peers()
	now := time.Now()

	for _, p := range book {
		for _, h := range p.Crews {
			if h.Crew != key || (mesh.Address{Node: p.Name, Crew: key}) == skip {
				continue
			}

			out = append(out, fmt.Sprintf("%s/%s (%s%s)", p.Name, key, h.Why(), SeenAgo(p.CrewsAt, now)))
		}
	}

	return out
}

// heldWithin is how old what a peer told of the roles it has up may be before it is no evidence of what runs there now: the
// ticker syncs every minute, so a peer silent this long is not known to run anything.
const heldWithin = 10 * time.Minute

// PeersHeld is which other nodes lately told the roles of the crew called key up, role -> node names, from the address book.
func PeersHeld(key string, now time.Time) map[string][]string {
	me, err := mesh.Open(MeshDir())
	if err != nil {
		return nil
	}

	book, _ := me.Peers()
	out := map[string][]string{}

	for _, p := range book {
		if p.CrewsAt.IsZero() || now.Sub(p.CrewsAt) > heldWithin {
			continue
		}

		for _, h := range p.Crews {
			if h.Crew != key {
				continue
			}

			for _, role := range h.Held {
				out[role] = append(out[role], p.Name)
			}
		}
	}

	return out
}

// SeenWithin is how old what a peer told may be before it is said to be old, and before tell asks again.
const SeenWithin = 2 * time.Minute

func SeenAgo(at, now time.Time) string {
	if d := now.Sub(at); d > SeenWithin {
		return ", as of " + txt.Age(d) + " ago"
	}

	return ""
}
