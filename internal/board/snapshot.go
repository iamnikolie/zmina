package board

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todolist"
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
	// Instances is how many seats the crew file gives the role, the role itself counted: 1 for a role without instances:.
	// Only the role's own row carries it (and the two after it), not its copies' (dev#2): zero, left out, there.
	Instances int `json:"instances,omitempty"`
	// NextCopy is the seat one more session of the role starts (the lowest copy that is down; the role itself is copy 1),
	// empty when none can start; CanUp then says why, in a sentence.
	NextCopy string `json:"next_copy,omitempty"`
	CanUp    string `json:"can_up,omitempty"`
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
	// State: self, fresh (read within PeerStale), stale (an older read is shown), offline (never read).
	State string `json:"state"`
	// Seen is the last good read of its crews (for a peer, the later of that and the last mesh session).
	Seen  time.Time `json:"seen,omitzero"`
	Error string    `json:"error,omitempty"`
	Crews []string  `json:"crews"`
}

func WithoutNow(raw []byte) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return raw
	}

	delete(m, "now")
	out, _ := json.Marshal(m)

	return out
}

// Work is one active piece of work as the page leads with it: what, now, where, why, and what it needs from the
// owner.
type Work struct {
	Crew    string `json:"crew"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Project string `json:"project,omitempty"`
	URL     string `json:"url,omitempty"`
	// Why is what was asked, in the owner's words; Note the task's latest note (where it stands, what it waits on).
	Why   string     `json:"why"`
	Note  string     `json:"note,omitempty"`
	State task.State `json:"state"`
	Role  string     `json:"role"`
	// RoleState, Status and Since are the role's (up/down/…, busy/idle); Now and NowAt what it last said it does.
	RoleState shift.Presence `json:"role_state"`
	Status    string         `json:"status,omitempty"`
	Since     time.Time      `json:"since,omitzero"`
	Now       string         `json:"now,omitempty"`
	NowAt     time.Time      `json:"now_at,omitzero"`
	Prompt    bool           `json:"prompt,omitempty"`
	Milestone *Milestone     `json:"milestone,omitempty"`
	// Needs is the todo item about this work, when it waits on the owner.
	Needs    *todolist.Item `json:"needs,omitempty"`
	Worktree string         `json:"worktree,omitempty"`
	Created  time.Time      `json:"created"`
	Updated  time.Time      `json:"updated"`
	// Answered and Ignored are when the owner last answered the task or set it aside on the todo.
	Answered time.Time `json:"answered,omitzero"`
	Ignored  time.Time `json:"ignored,omitzero"`
	// Lane is where the page shows it: you, go or others; On who it waits on (a role, a person, or empty).
	Lane string `json:"lane"`
	On   string `json:"on,omitempty"`
}

// Snapshot is the cockpit's state as the page reads it: every crew, its work, todo, parked items, alarms, tasks and the
// feed, across this node and its peers.
type Snapshot struct {
	Version string          `json:"version"`
	Now     time.Time       `json:"now"`
	Work    []Work          `json:"work"`
	Works   []WorkItem      `json:"works"`
	Crews   []CrewView      `json:"crews"`
	Todo    []todolist.Item `json:"todo"`
	Later   []Later         `json:"later"`
	Alarms  []Alarm         `json:"alarms"`
	Tasks   []Task          `json:"tasks"`
	Log     []Event         `json:"log"`
	// Tints is every project the page names, with its tint (p1 … p5).
	Tints map[string]string `json:"tints"`
	// Self is this node's mesh name (empty without a mesh); Nodes this node and every peer, with when each was read.
	Self  string `json:"self,omitempty"`
	Nodes []Node `json:"nodes,omitempty"`
}

// SortAll puts every list in the page's order: the todo in its order, work by what it needs, the rest by time,
// crews whose ticker stopped first.
func (snap *Snapshot) SortAll() {
	todolist.SortTodo(snap.Todo)
	// Work that needs the owner first, then what moves (busy), then the rest; newest change first.
	rank := func(w Work) int {
		switch {
		case w.Needs != nil:
			return 0
		case w.Status == "busy":
			return 1
		}

		return 2
	}
	sort.SliceStable(snap.Work, func(i, j int) bool {
		if ri, rj := rank(snap.Work[i]), rank(snap.Work[j]); ri != rj {
			return ri < rj
		}

		return snap.Work[i].Updated.After(snap.Work[j].Updated)
	})
	sort.SliceStable(snap.Tasks, func(i, j int) bool { return snap.Tasks[i].Created.After(snap.Tasks[j].Created) })
	sort.SliceStable(snap.Later, func(i, j int) bool { return snap.Later[i].Created.Before(snap.Later[j].Created) })
	sort.SliceStable(snap.Alarms, func(i, j int) bool { return snap.Alarms[i].At.Before(snap.Alarms[j].At) })
	sort.SliceStable(snap.Log, func(i, j int) bool { return snap.Log[i].TS.After(snap.Log[j].TS) })

	if len(snap.Log) > FeedMax {
		snap.Log = snap.Log[:FeedMax]
	}

	// A crew whose ticker stopped first, then the one with the most waiting on the owner, then by name.
	dead := func(c CrewView) bool { return c.LastTick.IsZero() || snap.Now.Sub(c.LastTick) > TickerDead }
	sort.SliceStable(snap.Crews, func(i, j int) bool {
		ci, cj := snap.Crews[i], snap.Crews[j]
		if dead(ci) != dead(cj) {
			return dead(ci)
		}

		if ci.Waiting != cj.Waiting {
			return ci.Waiting > cj.Waiting
		}

		return ci.Name < cj.Name
	})
}

// Projects are the project names the page shows: the work's, the todo's and the feed's.
func (s *Snapshot) Projects() []string {
	seen := map[string]bool{}

	var out []string

	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}

	for _, w := range s.Work {
		add(w.Project)
	}

	for _, it := range s.Todo {
		add(it.Project)
	}

	for _, e := range s.Log {
		add(e.Project)
	}

	return out
}
