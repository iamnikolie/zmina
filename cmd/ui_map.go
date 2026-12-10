package cmd

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/iamnikolie/zmina/internal/board"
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

	if me, err := openNode(); err == nil {
		store := orgStore()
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

	for _, c := range uiCrews("") {
		says := crewFileOrg(c.Path)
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

// mapOf cuts the snapshot down to the map. A crew's organization is the declaration that lists its name, else the one
// its file names. Retired crews leave; a role's task is the first in-progress task it holds.
func mapOf(s uiSnapshot, orgs []board.MapOrg) board.Map {
	m := board.Map{Version: s.Version, Now: s.Now, Self: s.Self, Orgs: orgs, Crews: []board.MapCrew{}, Nodes: s.Nodes}

	of := map[string]string{}
	for _, o := range orgs {
		for _, c := range o.Crews {
			of[c] = o.Name
		}
	}

	held := map[[2]string]*board.MapTask{}
	active := map[[2]string]*board.MapTask{}

	for _, w := range s.Work {
		active[[2]string{w.Crew, w.ID}] = &board.MapTask{ID: w.ID, Title: w.Title}

		k := [2]string{w.Crew, w.Role}
		if w.Lane == "go" && w.Role != "" && held[k] == nil {
			held[k] = &board.MapTask{ID: w.ID, Title: w.Title}
		}
	}

	for _, c := range s.Crews {
		if c.Retired {
			continue
		}

		mc := board.MapCrew{Key: c.Key, Name: c.Name, Org: of[c.Name], Node: c.Node, Remote: c.Remote, Stale: c.Stale,
			Stopped: !c.Stopped.IsZero(), Dormant: c.Dormant, Silent: c.Silent, Spare: c.Spare, Error: c.Error,
			Waiting: c.Waiting, Done: c.DoneToday, Roles: []board.MapRole{}}
		if mc.Org == "" {
			mc.Org = c.Org
		}

		for _, r := range c.Roles {
			mr := board.MapRole{Role: r.Role, About: r.About, State: string(r.State), Since: r.Since, Stuck: r.Stuck,
				Task: held[[2]string{c.Key, r.Role}]}
			if mr.State == "up" {
				mr.Status, mr.WaitingFor, mr.Limit = r.Status, r.WaitingFor, r.TurnErrorKind

				// The line its turn started from says what the turn is about: a task still open, else a talk when it holds
				// no task in progress.
				if o := r.Opened; o != nil {
					switch t := active[[2]string{c.Key, o.Task}]; {
					case t != nil:
						mr.Task = t
					case mr.Task == nil && r.Booting:
						mr.On = &board.MapLine{From: "zmina", Head: "Starting up: reading its brief"}
					case mr.Task == nil && o.Head != "":
						mr.On = &board.MapLine{From: board.LineFrom(o), Head: o.Head}
					}
				}
			}

			mc.Roles = append(mc.Roles, mr)
		}

		m.Crews = append(m.Crews, mc)
	}

	return m
}

// uiMapJSON turns the cockpit snapshot's JSON into the map's; a snapshot that does not read gives an empty map.
func uiMapJSON(raw []byte) []byte {
	var s uiSnapshot
	_ = json.Unmarshal(raw, &s)

	out, _ := json.Marshal(mapOf(s, uiOrgs()))

	return out
}

// uiMapRoutes adds the organizations, read at once, and the map's stream, cut from the shared snapshot.
func (a *app) uiMapRoutes(mux *http.ServeMux, shared func() []byte) {
	mux.HandleFunc("GET /api/orgs", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, uiOrgs()) })
	mux.HandleFunc("GET /api/map/stream", func(w http.ResponseWriter, r *http.Request) {
		a.uiStream(w, r, func() []byte { return uiMapJSON(shared()) })
	})
}
