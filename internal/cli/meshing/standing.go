package meshing

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
)

// crewStanding is what this node knows of how a crew stands, and how old that is; ok false when it knows nothing (an
// older zmina, a node never met, a crew it did not name).
func crewStanding(me *mesh.Node, to mesh.Address) (mesh.CrewHealth, time.Time, bool) {
	return standingIn(me.Name, peercli.PeerOf(me, to.Node), to)
}

// standingIn is CrewStanding from this node's name and the book's entry for the destination's node.
func standingIn(node string, p mesh.Peer, to mesh.Address) (mesh.CrewHealth, time.Time, bool) {
	if to.Node == node {
		c, err := localnode.LocalCrew(to.Crew)
		if err != nil {
			return mesh.CrewHealth{}, time.Time{}, false
		}

		h, ok := localnode.HealthOf(c)

		return h, time.Now(), ok
	}

	key := to.Crew
	if key == "" {
		key = "default"
		if len(p.Crews) == 1 {
			key = p.Crews[0].Crew
		}
	}

	i := slices.IndexFunc(p.Crews, func(h mesh.CrewHealth) bool { return h.Crew == key })
	if i < 0 {
		return mesh.CrewHealth{}, time.Time{}, false
	}

	return p.Crews[i], p.CrewsAt, true
}

// notRunning is plain tell's refusal, and report's warning: where the crew stands, where a live one is if the owner
// said or a crew of its name is known, and how to queue on purpose.
func notRunning(to mesh.Address, h mesh.CrewHealth, at time.Time) string {
	line := fmt.Sprintf("%s is not running: %s%s; a line would wait there until someone starts it",
		to, h.Why(), localnode.SeenAgo(at, time.Now()))

	if h.MovedTo != "" {
		line += ". Its live crew: " + h.MovedTo
	}

	if others := localnode.OtherCrews(h.Crew, to); len(others) > 0 {
		line += ". Other crews of that name: " + strings.Join(others, ", ") + " (one name does not prove one crew)"
	}

	return line
}
