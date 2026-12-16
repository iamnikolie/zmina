package cockpit

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/org"
)

// The page's first screen is the map: every organization, its crews and each role of them, whether it works and
// where it runs. It has two sources. The organizations come from the declarations this node holds and are read at
// once, so the page draws its frame before anything else is known. The crews come from the cockpit's snapshot, cut
// down to what the map shows: the snapshot is about a megabyte, the map a few dozen kilobytes, which a phone takes
// every tick.

// uiOrgs are the organizations this node holds a declaration of, sorted, and those a crew file here names without
// one (their crews: the crews here that name them). A declaration that does not read is left out.
func uiOrgs() []board.MapOrg {
	out := []board.MapOrg{}
	seen := map[string]int{}

	if me, err := localnode.Open(); err == nil {
		store := localnode.OrgStore()
		names, _ := store.Names()

		for _, n := range names {
			d, err := store.Load(n, me.Owner)
			if err != nil {
				continue
			}

			nodes := map[string][]string{}
			for c, m := range d.Crews {
				nodes[c] = m.Nodes
			}

			seen[n] = len(out)
			out = append(out, board.MapOrg{Name: n, Home: d.Home, Crews: d.CrewNames(), Nodes: nodes})
		}
	}

	for _, c := range localnode.LocalCrews("") {
		says := localnode.CrewFileOrg(c.Path)
		if says == "" || !org.ValidName(says) {
			continue
		}

		i, ok := seen[says]
		if !ok {
			i = len(out)
			seen[says] = i
			out = append(out, board.MapOrg{Name: says, Crews: []string{}})
		}

		if !slices.Contains(out[i].Crews, c.Key) {
			out[i].Crews = append(out[i].Crews, c.Key)
		}
	}

	slices.SortFunc(out, func(a, b board.MapOrg) int {
		if a.Name < b.Name {
			return -1
		}

		if a.Name > b.Name {
			return 1
		}

		return 0
	})

	return out
}

// uiMapJSON turns the cockpit snapshot's JSON into the map's; a snapshot that does not read gives an empty map.
func uiMapJSON(raw []byte) []byte {
	var s board.Snapshot
	_ = json.Unmarshal(raw, &s)

	out, _ := json.Marshal(board.MapOf(s, uiOrgs()))

	return out
}

// uiMapRoutes adds the organizations, read at once, and the map's stream, cut from the shared snapshot.
func (a *area) uiMapRoutes(mux *http.ServeMux, shared func() []byte) {
	mux.HandleFunc("GET /api/orgs", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, uiOrgs()) })
	mux.HandleFunc("GET /api/map/stream", func(w http.ResponseWriter, r *http.Request) {
		a.uiStream(w, r, func() []byte { return uiMapJSON(shared()) })
	})
}
