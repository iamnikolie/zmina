package board

import (
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// Role is a role as the page shows it.
type Role struct {
	shift.View
	// Stuck is a busy role past stuck_minutes; Milestone the latest note on the first task it holds.
	Stuck     bool       `json:"stuck,omitempty"`
	Milestone *Milestone `json:"milestone,omitempty"`
	Icon      string     `json:"icon"`
	// Booting is set while the turn the role is in began with its own boot line: it is starting up, not on a talk.
	Booting bool `json:"booting,omitempty"`
}

// Milestone is the latest note on a task, with when it was written.
type Milestone struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// Done is a task closed as done today, as the Done today list shows it.
type Done struct {
	ID    string    `json:"id"`
	Title string    `json:"title"`
	Role  string    `json:"role,omitempty"`
	At    time.Time `json:"at"`
	// Project is where the task was done.
	Project string `json:"project,omitempty"`
	// Review is a review or a verify: a check of a step, not a step of its own.
	Review bool `json:"review,omitempty"`
}

// CrewView is one crew's header and roles.
type CrewView struct {
	Key      string    `json:"key"`
	Name     string    `json:"name"`
	LastTick time.Time `json:"last_tick,omitzero"`
	Stopped  time.Time `json:"stopped,omitzero"`
	Stuck    int       `json:"stuck_minutes"`
	Roles    []Role    `json:"roles"`
	// Waiting is how many todo items wait on the owner (not the decided ones); DoneToday how many tasks it closed as done today; Error why it
	// could not be read.
	Waiting   int `json:"waiting"`
	DoneToday int `json:"done_today"`
	// OwnerLang is the crew file's owner_lang: the language its work is explained to the owner in.
	OwnerLang string `json:"owner_lang,omitempty"`
	// Done are the tasks it closed as done today, newest first: what the Done today readout counts and opens.
	Done  []Done `json:"done,omitempty"`
	Error string `json:"error,omitempty"`
	// Node is the mesh node the crew runs on (empty without a mesh); Remote a peer's crew, read over the mesh and
	// shown read-only; Stale when that read is older than it should be; Dormant a crew stopped on purpose with
	// nothing waiting on the owner, folded away on the page.
	Node    string `json:"node,omitempty"`
	Remote  bool   `json:"remote,omitempty"`
	Stale   bool   `json:"stale,omitempty"`
	Dormant bool   `json:"dormant,omitempty"`
	// Silent is a crew not stopped whose ticker has not beaten for an hour: it stays on the page, marked.
	Silent bool `json:"silent,omitempty"`
	// Spare is the owner's standby crew (spare: true): no ticker by design, never red. Retired is a crew the owner
	// retired (zmina retire), MovedTo the crew it went on as: it leaves the page.
	Spare bool `json:"spare,omitempty"`
	// Dispatcher is the crew's dispatcher role: where the page's Talk goes for the crew.
	Dispatcher string `json:"dispatcher,omitempty"`
	// Org is the organization the crew file names (org:), as written there: the page groups its map by it. It is
	// what the file says, not whether the owner's declaration admits the crew.
	Org     string `json:"org,omitempty"`
	Retired bool   `json:"retired,omitempty"`
	MovedTo string `json:"moved_to,omitempty"`
}

// Each list across crews carries the crew's key.
type (
	Later struct {
		Crew string `json:"crew"`
		later.Item
	}
	Task struct {
		Crew string `json:"crew"`
		task.Task
	}
	Alarm struct {
		Crew string `json:"crew"`
		alarm.Alarm
		// For is whom it rings for in words: you, a role, another crew.
		For string `json:"for"`
		// Undelivered says, in the words of zmina remind ls, that it went off and its notify or tell is not out yet,
		// or never went out.
		Undelivered string `json:"undelivered,omitempty"`
	}
	Event struct {
		Crew string `json:"crew"`
		events.Event
		// Project and Title are the event's task's, when it has one.
		Project string `json:"project,omitempty"`
		Title   string `json:"title,omitempty"`
	}
)

// Where the page shows a piece of work: it waits on the owner (its todo item stands for it), it goes (in work, or
// waiting on a role of the crew), or it waits on someone outside the crew (or the owner set it aside).
const (
	LaneYou    = "you"
	LaneGo     = "go"
	LaneOthers = "others"
)

// FeedEvents are the events the page's feed tells; the rest (beats, keys, roles going up and down, a watch's notes
// to the dispatcher) stay in zmina log.
var FeedEvents = map[string]bool{"task": true, "asked": true, "answered": true, "later": true, "blocked": true,
	"watch-failed": true, "start": true, "stop": true, "alarm": true, "sleep": true}

// FeedMax is how many events the feed gets across crews.
const FeedMax = 80

// TickerDead is how long a crew's ticker may be silent before the page shows it stopped.
const TickerDead = 2 * time.Minute

// Lane is where the page shows an active task, and who it waits on: a waiting task on the owner's todo is the
// todo item's; one the owner answered waits on the dispatcher; one set aside or waiting on a person outside the
// crew waits on others; open work, and work waiting on a role of the crew, goes.
func Lane(t task.Task, onTodo bool, c *crew.Crew) (string, string) {
	if t.State != task.Waiting {
		return LaneGo, ""
	}

	switch {
	case c.OnOthers(t.On):
		if _, ok := c.Roles[t.On]; ok {
			return LaneGo, t.On
		}

		return LaneOthers, t.On
	case onTodo:
		return LaneYou, ""
	case t.Ignored.After(t.Updated):
		return LaneOthers, ""
	}

	return LaneGo, c.Dispatcher
}

// RoleIcon maps a role name to one of the page's line icons; crew files name roles freely (zmina-dev is a developer
// too), the rest are generic.
func RoleIcon(role string) string {
	base, _, _ := shift.SplitInstance(role)

	switch {
	case base == "dispatcher", base == "designer", base == "director":
		return base
	case strings.Contains(base, "dev"):
		return "developer"
	case strings.HasPrefix(base, "review"):
		return "reviewer"
	}

	return "generic"
}

// Booting reports whether the line the role's turn began with is its boot line (the crew file's boot:, or the default
// pointer at its AGENT.md): the line kept is clipped, and zmina may add to the boot, so either may start the other.
func Booting(s *shift.Shift, v shift.View) bool {
	if v.Opened == nil || s.Crew == nil {
		return false
	}

	r, err := s.Crew.Role(route.Base(v.Role))
	if err != nil {
		return false
	}

	boot, head := strings.TrimSpace(r.Boot), strings.TrimSpace(v.Opened.Head)

	return boot != "" && head != "" && (strings.HasPrefix(head, boot) || strings.HasPrefix(boot, head))
}

// Node is one node of the mesh as the page shows it: this one, or a peer with when it was last read.
type Node struct {
	Name string `json:"name"`
	Self bool   `json:"self,omitempty"`
	// State: self, fresh (read within uiPeerStale), stale (an older read is shown), offline (never read).
	State string `json:"state"`
	// Seen is the last good read of its crews (for a peer, the later of that and the last mesh session).
	Seen  time.Time `json:"seen,omitzero"`
	Error string    `json:"error,omitempty"`
	Crews []string  `json:"crews"`
}
