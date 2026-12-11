package board

import (
	"time"

	"github.com/iamnikolie/zmina/internal/registry"
)

// MapOrg is one organization: its member crews, by name, the nodes the declaration puts each on, and its home node.
// The page tells a crew not read yet on a node from one that is not there.
type MapOrg struct {
	Name  string              `json:"name"`
	Home  string              `json:"home,omitempty"`
	Crews []string            `json:"crews"`
	Nodes map[string][]string `json:"nodes,omitempty"`
}

// MapTask is the task a role holds that is in progress.
type MapTask struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// MapRole is one role of one crew on one node.
type MapRole struct {
	Role  string `json:"role"`
	About string `json:"about,omitempty"`
	// State is up or down; Status, when up, is what its screen shows: busy, idle, waiting, shell.
	State      string `json:"state"`
	Status     string `json:"status,omitempty"`
	WaitingFor string `json:"waiting_for,omitempty"`
	Stuck      bool   `json:"stuck,omitempty"`
	// Limit is the kind of error its last turn ended on when that holds it: limit or account.
	Limit string    `json:"limit,omitempty"`
	Since time.Time `json:"since,omitzero"`
	Task  *MapTask  `json:"task,omitempty"`
	// On is the line its last turn started from, when that turn is about no task it holds: a talk, not a task.
	On *MapLine `json:"on,omitempty"`
	// Instances, NextCopy and CanUp are the role's (Role's): how many seats it has and what one more session would start.
	Instances int    `json:"instances,omitempty"`
	NextCopy  string `json:"next_copy,omitempty"`
	CanUp     string `json:"can_up,omitempty"`
}

// MapLine is the line a role's turn started from: who it came from (owner, zmina, another crew, the schedule or a
// session's name) and its first words.
type MapLine struct {
	From string `json:"from"`
	Head string `json:"head"`
}

// LineFrom is who a turn's opening line came from, in the map's words.
func LineFrom(o *registry.Opening) string {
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

// MapCrew is one crew on one node.
type MapCrew struct {
	Key     string    `json:"key"`
	Name    string    `json:"name"`
	Org     string    `json:"org,omitempty"`
	Node    string    `json:"node,omitempty"`
	Remote  bool      `json:"remote,omitempty"`
	Stale   bool      `json:"stale,omitempty"`
	Stopped bool      `json:"stopped,omitempty"`
	Dormant bool      `json:"dormant,omitempty"`
	Silent  bool      `json:"silent,omitempty"`
	Spare   bool      `json:"spare,omitempty"`
	Error   string    `json:"error,omitempty"`
	Waiting int       `json:"waiting"`
	Done    int       `json:"done_today"`
	Roles   []MapRole `json:"roles"`
}

// Map is what the map's stream sends.
type Map struct {
	Version string    `json:"version"`
	Now     time.Time `json:"now"`
	Self    string    `json:"self,omitempty"`
	Orgs    []MapOrg  `json:"orgs"`
	Crews   []MapCrew `json:"crews"`
	Nodes   []Node    `json:"nodes,omitempty"`
}

// MapOf cuts the snapshot down to the map. A crew's organization is the declaration that lists its name, else the one
// its file names. Retired crews leave; a role's task is the first in-progress task it holds.
func MapOf(s Snapshot, orgs []MapOrg) Map {
	m := Map{Version: s.Version, Now: s.Now, Self: s.Self, Orgs: orgs, Crews: []MapCrew{}, Nodes: s.Nodes}

	of := map[string]string{}
	for _, o := range orgs {
		for _, c := range o.Crews {
			of[c] = o.Name
		}
	}

	held := map[[2]string]*MapTask{}
	active := map[[2]string]*MapTask{}

	for _, w := range s.Work {
		active[[2]string{w.Crew, w.ID}] = &MapTask{ID: w.ID, Title: w.Title}

		k := [2]string{w.Crew, w.Role}
		if w.Lane == "go" && w.Role != "" && held[k] == nil {
			held[k] = &MapTask{ID: w.ID, Title: w.Title}
		}
	}

	for _, c := range s.Crews {
		if c.Retired {
			continue
		}

		mc := MapCrew{Key: c.Key, Name: c.Name, Org: of[c.Name], Node: c.Node, Remote: c.Remote, Stale: c.Stale,
			Stopped: !c.Stopped.IsZero(), Dormant: c.Dormant, Silent: c.Silent, Spare: c.Spare, Error: c.Error,
			Waiting: c.Waiting, Done: c.DoneToday, Roles: []MapRole{}}
		if mc.Org == "" {
			mc.Org = c.Org
		}

		for _, r := range c.Roles {
			mr := MapRole{Role: r.Role, About: r.About, State: string(r.State), Since: r.Since, Stuck: r.Stuck,
				Task: held[[2]string{c.Key, r.Role}], Instances: r.Instances, NextCopy: r.NextCopy, CanUp: r.CanUp}
			if mr.State == "up" {
				mr.Status, mr.WaitingFor, mr.Limit = r.Status, r.WaitingFor, r.TurnErrorKind

				// The line its turn started from says what the turn is about: a task still open, else a talk when it holds
				// no task in progress.
				if o := r.Opened; o != nil {
					switch t := active[[2]string{c.Key, o.Task}]; {
					case t != nil:
						mr.Task = t
					case mr.Task == nil && r.Booting:
						mr.On = &MapLine{From: "zmina", Head: "Starting up: reading its brief"}
					case mr.Task == nil && o.Head != "":
						mr.On = &MapLine{From: LineFrom(o), Head: o.Head}
					}
				}
			}

			mc.Roles = append(mc.Roles, mr)
		}

		m.Crews = append(m.Crews, mc)
	}

	return m
}
