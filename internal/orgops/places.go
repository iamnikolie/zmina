package orgops

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/space"
)

// Place is one member crew on one node, where the organization's pages read it: File is its crew file when the node
// is this one; Err says why it cannot be read at all. The overview reads each place; the organization's lists build on
// the same places.
type Place struct {
	Crew, Node, File string
	Err              error
}

// Places are the places of members: a crew on each node the declaration binds it to, in its order, else (a crew bound
// to no node, a lone crew) here. A crew is read here only from its one file on this node.
func Places(decl *org.Declaration, members []string, paths map[string][]string, here string) []Place {
	var out []Place

	for _, c := range members {
		var nodes []string
		if decl != nil {
			nodes = decl.Crews[c].Nodes
		}

		if len(nodes) == 0 {
			nodes = []string{here}
		}

		for _, n := range nodes {
			p := Place{Crew: c, Node: n}

			switch files := paths[c]; {
			case n != here:
			case len(files) == 1:
				p.File = files[0]
			case len(files) > 1:
				p.Err = fmt.Errorf("two crews are named %s here, %s", c, strings.Join(files, " and "))
			default:
				p.Err = errors.New("its crew file is not on this node")
			}

			out = append(out, p)
		}
	}

	return out
}

// AtPlaces reads every place with read, a result each in the same order: the places here (and those not to be read at
// all) one after another, the far ones at once, so nodes that do not answer cost one wait, not one each.
func AtPlaces[T any](places []Place, read func(Place) T) []T {
	out := make([]T, len(places))

	var wg sync.WaitGroup

	for i, p := range places {
		if p.Err != nil || p.File != "" {
			out[i] = read(p)

			continue
		}

		wg.Go(func() { out[i] = read(p) })
	}

	wg.Wait()

	return out
}

// RolesUp are the roles of views that are up.
func RolesUp(views []shift.View) []string {
	var out []string

	for _, v := range views {
		if v.State == shift.PresenceUp {
			out = append(out, v.Role)
		}
	}

	return out
}

// LiveFiles replays revs, oldest first, to the files the space holds after them, each with the revision that changed it
// last.
func LiveFiles(revs []space.Revision) map[string]space.Revision {
	live := map[string]space.Revision{}

	for _, r := range revs {
		for _, it := range r.Items {
			switch it.Action {
			case "mv":
				delete(live, it.From)
				live[it.Path] = r
			case "put":
				live[it.Path] = r
			case "rm":
				delete(live, it.Path)
			}
		}
	}

	return live
}
