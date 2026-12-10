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
