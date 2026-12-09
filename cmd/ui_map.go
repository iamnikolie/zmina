package cmd

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/registry"
)

// The page's first screen is the map: every organization, its crews and each role of them, whether it works and
// where it runs. It has two sources. The organizations come from the declarations this node holds and are read at
// once, so the page draws its frame before anything else is known. The crews come from the cockpit's snapshot, cut
// down to what the map shows: the snapshot is about a megabyte, the map a few dozen kilobytes, which a phone takes
// every tick.

// uiMapOrg is one organization: its member crews, by name, the nodes the declaration puts each on, and its home node.
// The page tells a crew not read yet on a node from one that is not there.
type uiMapOrg struct {
	Name  string              `json:"name"`
	Home  string              `json:"home,omitempty"`
	Crews []string            `json:"crews"`
	Nodes map[string][]string `json:"nodes,omitempty"`
}

// uiMapTask is the task a role holds that is in progress.
type uiMapTask struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// uiMapRole is one role of one crew on one node.
type uiMapRole struct {
	Role  string `json:"role"`
	About string `json:"about,omitempty"`
	// State is up or down; Status, when up, is what its screen shows: busy, idle, waiting, shell.
	State      string `json:"state"`
	Status     string `json:"status,omitempty"`
	WaitingFor string `json:"waiting_for,omitempty"`
	Stuck      bool   `json:"stuck,omitempty"`
	// Limit is the kind of error its last turn ended on when that holds it: limit or account.
	Limit string     `json:"limit,omitempty"`
	Since time.Time  `json:"since,omitzero"`
	Task  *uiMapTask `json:"task,omitempty"`
	// On is the line its last turn started from, when that turn is about no task it holds: a talk, not a task.
	On *uiMapLine `json:"on,omitempty"`
}

// uiMapLine is the line a role's turn started from: who it came from (owner, zmina, another crew, the schedule or a
// session's name) and its first words.
type uiMapLine struct {
	From string `json:"from"`
	Head string `json:"head"`
}

// lineFrom is who a turn's opening line came from, in the map's words.
func lineFrom(o *registry.Opening) string {
	switch o.Trigger {
	case registry.TriggerOwner:
		return "owner"
	case registry.TriggerRemote:
		return "another crew"
	case registry.TriggerSchedule:
		return "schedule"
	case registry.TriggerPeer:
		if o.From != "" {
			return o.From
		}
	}

	return "zmina"
}

// uiMapCrew is one crew on one node.
type uiMapCrew struct {
	Key     string      `json:"key"`
	Name    string      `json:"name"`
	Org     string      `json:"org,omitempty"`
	Node    string      `json:"node,omitempty"`
	Remote  bool        `json:"remote,omitempty"`
	Stale   bool        `json:"stale,omitempty"`
	Stopped bool        `json:"stopped,omitempty"`
	Dormant bool        `json:"dormant,omitempty"`
	Silent  bool        `json:"silent,omitempty"`
	Spare   bool        `json:"spare,omitempty"`
	Error   string      `json:"error,omitempty"`
	Waiting int         `json:"waiting"`
	Done    int         `json:"done_today"`
	Roles   []uiMapRole `json:"roles"`
}

// uiMap is what the map's stream sends.
type uiMap struct {
	Version string      `json:"version"`
	Now     time.Time   `json:"now"`
	Self    string      `json:"self,omitempty"`
	Orgs    []uiMapOrg  `json:"orgs"`
	Crews   []uiMapCrew `json:"crews"`
	Nodes   []uiNode    `json:"nodes,omitempty"`
}

// uiOrgs are the organizations this node holds a declaration of, sorted, and those a crew file here names without
// one (their crews: the crews here that name them). A declaration that does not read is left out.
func uiOrgs() []uiMapOrg {
	out := []uiMapOrg{}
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
			out = append(out, uiMapOrg{Name: n, Home: d.Home, Crews: d.CrewNames(), Nodes: nodes})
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
			out = append(out, uiMapOrg{Name: says, Crews: []string{}})
		}

		if !slices.Contains(out[i].Crews, c.Key) {
			out[i].Crews = append(out[i].Crews, c.Key)
		}
	}

	slices.SortFunc(out, func(a, b uiMapOrg) int {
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
func mapOf(s uiSnapshot, orgs []uiMapOrg) uiMap {
	m := uiMap{Version: s.Version, Now: s.Now, Self: s.Self, Orgs: orgs, Crews: []uiMapCrew{}, Nodes: s.Nodes}

	of := map[string]string{}
	for _, o := range orgs {
		for _, c := range o.Crews {
			of[c] = o.Name
		}
	}

	held := map[[2]string]*uiMapTask{}
	active := map[[2]string]*uiMapTask{}

	for _, w := range s.Work {
		active[[2]string{w.Crew, w.ID}] = &uiMapTask{ID: w.ID, Title: w.Title}

		k := [2]string{w.Crew, w.Role}
		if w.Lane == "go" && w.Role != "" && held[k] == nil {
			held[k] = &uiMapTask{ID: w.ID, Title: w.Title}
		}
	}

	for _, c := range s.Crews {
		if c.Retired {
			continue
		}

		mc := uiMapCrew{Key: c.Key, Name: c.Name, Org: of[c.Name], Node: c.Node, Remote: c.Remote, Stale: c.Stale,
			Stopped: !c.Stopped.IsZero(), Dormant: c.Dormant, Silent: c.Silent, Spare: c.Spare, Error: c.Error,
			Waiting: c.Waiting, Done: c.DoneToday, Roles: []uiMapRole{}}
		if mc.Org == "" {
			mc.Org = c.Org
		}

		for _, r := range c.Roles {
			mr := uiMapRole{Role: r.Role, About: r.About, State: string(r.State), Since: r.Since, Stuck: r.Stuck,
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
						mr.On = &uiMapLine{From: "zmina", Head: "Starting up: reading its brief"}
					case mr.Task == nil && o.Head != "":
						mr.On = &uiMapLine{From: lineFrom(o), Head: o.Head}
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
