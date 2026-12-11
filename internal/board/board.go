package board

import (
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/work"
)

// The board's columns, left to right: what waits on the owner, what a role is at now, what is handed and waits its
// turn or someone else, and what was done today.
const (
	BoardYou   = "you"
	BoardWork  = "work"
	BoardQueue = "queue"
	BoardDone  = "done"
	// BoardResult is an informational receipt in Todo's Results list, independent of today's cards.
	BoardResult = "result"
)

// Card is one piece of work on the board: a task, a talk (a role at work on a line that is about no task) or an
// ask of the owner's that no task carries.
type Card struct {
	Impact *todolist.Impact `json:"impact,omitempty"`
	Key    string           `json:"key"`
	// At is the crew's key on this page (node/crew for another node's), which the card's details are asked by.
	At     string `json:"at"`
	Kind   string `json:"kind"` // work | task | talk | ask
	Column string `json:"column"`
	ID     string `json:"id,omitempty"`
	Title  string `json:"title"`
	Org    string `json:"org,omitempty"`
	Crew   string `json:"crew"`
	Node   string `json:"node,omitempty"`
	Role   string `json:"role,omitempty"`
	// From is where a talk's line came from (owner, zmina, a session's name); On who a queued task waits on.
	From    string `json:"from,omitempty"`
	On      string `json:"on,omitempty"`
	Project string `json:"project,omitempty"`
	// NeedKind controls the interaction. Decide is the independent delivery priority.
	NeedKind string `json:"need_kind,omitempty"`
	NeedAt   string `json:"need_at,omitempty"`
	NeedID   string `json:"need_id,omitempty"`
	Decide   bool   `json:"decide,omitempty"`
	// ResultOf links a completion notice to the work even after it leaves Done today.
	ResultOf string `json:"result_of,omitempty"`
	// A work's card says what is happening now (Now), how many of its steps and parts are done (Done of Of), and asks
	// the owner (Asked) when it or a part of it waits on him.
	Now   string `json:"now,omitempty"`
	Done  int    `json:"done,omitempty"`
	Of    int    `json:"of,omitempty"`
	Asked string `json:"asked,omitempty"`
	// Roles are the roles at work now on the card: a task's role, or every role on a step of a work or of its parts.
	Roles []string `json:"roles,omitempty"`
	// Waits is why a queued card waits, as one word the board filters by: later (parked), owner, outside, date, work
	// (another work), pace (plan limits), role (a role or person), turn (nothing holds it; no role has taken it yet).
	Waits string `json:"waits,omitempty"`
	// Since is when the card's state began, as near as is known: the role's status for work, the last change for a
	// task, the ask's creation, the close for done.
	Since time.Time `json:"since,omitzero"`
	// Asks is a role of the card stopped at a question on its own screen (AskUserQuestion, a permission prompt): the
	// card stands at work, marked, until the question leaves the screen.
	Asks *Asking `json:"asks,omitempty"`
}

// Asking is a question on a role's screen as a card carries it: the role, where its talk is (the chat page's node and
// crew), the question and its choices as the screen shows them, and the dialog's id a choice is pressed by. Kind is the
// session's own word for what it waits on: question, permission, or empty when it does not say.
type Asking struct {
	Role     string    `json:"role"`
	Node     string    `json:"node,omitempty"`
	Crew     string    `json:"crew"`
	Kind     string    `json:"kind,omitempty"`
	Question string    `json:"question,omitempty"`
	Options  []string  `json:"options,omitempty"`
	ID       string    `json:"id,omitempty"`
	Subject  string    `json:"subject,omitempty"`
	Multi    bool      `json:"multi,omitempty"`
	Since    time.Time `json:"since,omitzero"`
}

// Board is the board's stream: the organizations in order and every card.
type Board struct {
	Version string    `json:"version"`
	Now     time.Time `json:"now"`
	Self    string    `json:"self,omitempty"`
	Orgs    []string  `json:"orgs"`
	Cards   []Card    `json:"cards"`
	// Busy is every role at work now, with what it is on and the card that holds it.
	Busy []Busy `json:"busy"`
	// Seats is every role of every crew shown, up or down, with its face: the board names its people by them.
	Seats []Seat `json:"seats"`
}

// Seat is one role of one crew, as a person: its state is work (at work now), you (its screen waits on the owner),
// idle (up, nothing to do) or off (down).
type Seat struct {
	At    string    `json:"at"`
	Org   string    `json:"org,omitempty"`
	Crew  string    `json:"crew"`
	Role  string    `json:"role"`
	State string    `json:"state"`
	Face  int       `json:"face,omitempty"`
	Since time.Time `json:"since,omitzero"`
	// Instances is how many seats the role has (itself counted); NextCopy the seat one more session of it starts, empty
	// with CanUp saying why not. A copy's own seat (dev#2) carries none of the three.
	Instances int    `json:"instances,omitempty"`
	NextCopy  string `json:"next_copy,omitempty"`
	CanUp     string `json:"can_up,omitempty"`
}

// Busy is one role at work now: on a task (ID, Title), or on a line about no task (Title alone).
type Busy struct {
	At    string    `json:"at"`
	Face  int       `json:"face,omitempty"`
	Org   string    `json:"org,omitempty"`
	Crew  string    `json:"crew"`
	Node  string    `json:"node,omitempty"`
	Role  string    `json:"role"`
	ID    string    `json:"id,omitempty"`
	Title string    `json:"title"`
	Card  string    `json:"card,omitempty"`
	Since time.Time `json:"since,omitzero"`
}

// WaitWord is the board's one word for what a queued card waits on: work.Status.WaitsOn's own words, a role's or a
// person's name as role, and nothing as turn.
func WaitWord(on string) string {
	switch on {
	case "":
		return "turn"
	case work.OnOwner, work.OnOutside, "work", "date", "later", "pace", "delivery":
		return on
	}

	return "role"
}

// Working reports a role status that is at work: busy, running a command, or saying so on its screen.
func Working(status string) bool { return status == "busy" || status == "shell" || status == "working" }

// CardTalk is the role a card's talk goes to, as the chat page names it: the node ("" for this one), the crew's key
// there and the role.
type CardTalk struct {
	Node string `json:"node"`
	Crew string `json:"crew"`
	Role string `json:"role"`
}

// parentOf is the work of the snapshot that ref names, from a work of crew key; false when none does (kept where this page
// does not read, or gone).
func parentOf(works []WorkItem, key, ref string) (WorkItem, bool) {
	r, err := work.ParseRef(ref)
	if err != nil {
		return WorkItem{}, false
	}

	for _, w := range works {
		if w.ID != r.ID {
			continue
		}

		switch {
		case r.Crew == "" && w.Crew == key,
			r.Node != "" && (w.Crew == r.Node+"/"+r.Crew || w.Crew == r.Crew),
			r.Node == "" && r.Crew != "" && (w.Crew == r.Crew || strings.HasSuffix(w.Crew, "/"+r.Crew)):
			return w, true
		}
	}

	return WorkItem{}, false
}

// TopWork reports whether no work of the snapshot holds w as a part.
func TopWork(works []WorkItem, w WorkItem) bool {
	for _, ref := range w.Parents {
		if _, ok := parentOf(works, w.Crew, ref); ok {
			return false
		}
	}

	return true
}

// PartsOf are the works of the snapshot that name w as their parent.
func PartsOf(works []WorkItem, w WorkItem) []WorkItem {
	var out []WorkItem

	for _, o := range works {
		for _, ref := range o.Parents {
			if p, ok := parentOf(works, o.Crew, ref); ok && p.Crew == w.Crew && p.ID == w.ID {
				out = append(out, o)

				break
			}
		}
	}

	return out
}

// TreeAsked is what w or an open part of it asks the owner, "" when nothing of it waits on him.
func TreeAsked(works []WorkItem, w WorkItem, seen map[string]bool) string {
	if seen[w.Crew+"/"+w.ID] || !w.Status.State.Open() {
		return ""
	}

	seen[w.Crew+"/"+w.ID] = true

	if w.Status.WaitsOn == work.OnOwner && !w.AnsweredWait {
		if w.Status.Asked != "" {
			return w.Status.Asked
		}

		return w.Status.Now
	}

	for _, p := range PartsOf(works, w) {
		if q := TreeAsked(works, p, seen); q != "" {
			return q
		}
	}

	return ""
}

// WorkAt reports whether a role is at a step of w or of an open part of it now.
func WorkAt(works []WorkItem, w WorkItem, at map[[2]string]time.Time, seen map[string]bool) bool {
	if seen[w.Crew+"/"+w.ID] {
		return false
	}

	seen[w.Crew+"/"+w.ID] = true

	for _, id := range w.Steps {
		if _, ok := at[[2]string{w.Crew, id}]; ok {
			return true
		}
	}

	for _, p := range PartsOf(works, w) {
		if p.Status.State.Open() && WorkAt(works, p, at, seen) {
			return true
		}
	}

	return false
}

// WorkRoles are the roles at work now on a work's steps and on its open parts' steps, each once, in order met.
func WorkRoles(works []WorkItem, w WorkItem, atRole map[[2]string]string, seen map[string]bool) []string {
	var out []string

	for _, k := range WorkTasks(works, w, seen) {
		if r, ok := atRole[k]; ok && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}

	return out
}

// WorkTasks are a work's steps and its open parts' steps, each as its crew key and task id.
func WorkTasks(works []WorkItem, w WorkItem, seen map[string]bool) [][2]string {
	if seen[w.Crew+"/"+w.ID] {
		return nil
	}

	seen[w.Crew+"/"+w.ID] = true

	out := make([][2]string, 0, len(w.Steps))
	for _, id := range w.Steps {
		out = append(out, [2]string{w.Crew, id})
	}

	for _, p := range PartsOf(works, w) {
		if p.Status.State.Open() {
			out = append(out, WorkTasks(works, p, seen)...)
		}
	}

	return out
}
