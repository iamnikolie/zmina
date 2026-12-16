package orgview

import (
	"maps"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/crewname"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/txt"
)

func CoordHere(crewKey string) string {
	return txt.IfEmpty(localnode.NodeHere(), "here") + "/" + crewKey
}

// CoordPlaces follows only places the caller explicitly includes. Ledger
// text never supplies a command, address, selection or file to read.
func CoordPlaces(a *cli.App, include []string, org string, local bool) ([]orgops.Place, error) {
	here := CoordHere(a.CrewKey())
	node, key, _ := strings.Cut(here, "/")
	places := map[string]orgops.Place{}
	if local {
		places[here] = orgops.Place{Node: node, Crew: key, File: a.CrewPath()}
	}
	if org != "" {
		o, err := crewname.OpenOrg(org)
		if err != nil {
			return nil, err
		}
		for _, p := range o.Places {
			name := p.Node + "/" + p.Crew
			if name != here {
				places[name] = p
			}
		}
	}
	for _, raw := range include {
		name, err := coord.Place(raw, node)
		if err != nil {
			return nil, err
		}
		if _, exists := places[name]; exists {
			continue
		}
		n, k, _ := strings.Cut(name, "/")
		p := orgops.Place{Node: n, Crew: k}
		if n == node {
			crewFile, err := localnode.LocalCrew(k)
			p.File, p.Err = crewFile.Path, err
		}
		places[name] = p
	}
	var out []orgops.Place
	for _, name := range slices.Sorted(maps.Keys(places)) {
		out = append(out, places[name])
	}
	return out, nil
}
