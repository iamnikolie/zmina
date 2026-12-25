package board

import (
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todolist"
)

// An id in a message is a task (T-n), a parked item (L-n) or an ask (A-n) of the crew the conversation is with, or
// one of the plain families zmina show reads: a line (S-n), a reminder (R-n), a lesson (LS-n). Chat asks for every id
// its messages name at once, and opens one as a card (design D-15).

// chainMax bounds a chain's walk: a task parked and taken again is one piece of work, T → L → T → …
const chainMax = 40

// ItemCard is one id resolved.
type ItemCard struct {
	ID    string `json:"id"`
	Found bool   `json:"found"`
	Kind  string `json:"kind,omitempty"` // task | later | ask | line | alarm | lesson
	// Chain is the piece of work, its root (the owner's ask) first and its head (the newest item) last; At is the
	// id's place in it. An ask has none.
	Chain []ItemStep `json:"chain,omitempty"`
	At    int        `json:"at"`
	Ask   *ItemAsk   `json:"ask,omitempty"`
	// Plain is a line's, reminder's or lesson's card, as zmina show says it: the head, the details, the command.
	Plain *TextCard `json:"plain,omitempty"`
	// State is the head's in a word the page puts in plain words: need (waiting on the owner), busy (its role works on
	// it), with (taken, its role not working now), queued (handed, not taken yet), on (waiting on Who), parked, done,
	// dropped.
	State string `json:"state,omitempty"`
	// Who is whom it is with: the role in work, the one it waits on, the role it was parked from, an ask's kind.
	Who   string    `json:"who,omitempty"`
	Since time.Time `json:"since,omitzero"`
	// Idle is set with "with" while its role is up and idle (since Since).
	Idle bool `json:"idle,omitempty"`
	// Overdue is an item waiting on the owner for over 24 h.
	Overdue  bool          `json:"overdue,omitempty"`
	Decision *ItemDecision `json:"decision,omitempty"`
	// Talk is the role a conversation about it goes to; Back the parked head «Bring back» names.
	Talk string `json:"talk,omitempty"`
	Back string `json:"back,omitempty"`
}

// ItemIndex is a crew's ledger read once for many ids.
type ItemIndex struct {
	tasks    map[string]task.Task
	later    map[string]later.Item
	Asks     map[string]asks.Ask
	from     map[string]string // a task taken from a parked item → that item
	todo     map[string]todolist.Item
	roles    map[string]shift.View
	dispatch string
	stateDir string
	Now      time.Time
}

// ReadItemIndex reads the ledger of the crew s once, for many ids.
func ReadItemIndex(s *shift.Shift) *ItemIndex {
	x := &ItemIndex{tasks: map[string]task.Task{}, later: map[string]later.Item{}, Asks: map[string]asks.Ask{},
		from: map[string]string{}, todo: map[string]todolist.Item{}, roles: map[string]shift.View{},
		dispatch: s.Crew.Dispatcher, stateDir: s.Crew.StateDir(), Now: s.Now()}

	tasks, _, _ := (&task.Store{Dir: s.Crew.Layout().Tasks(), Rename: s.Crew.Canonical}).Scan()
	for _, t := range tasks {
		x.tasks[t.ID] = t
	}

	items, _, _ := (&later.Store{Dir: s.Crew.Layout().Later()}).Scan()
	for _, it := range items {
		x.later[it.ID] = it
		if it.Task != "" {
			x.from[it.Task] = it.ID
		}
	}

	all, _, _ := (&asks.Store{Dir: s.Crew.Layout().Asks(), Rename: s.Crew.Canonical}).Scan()
	for _, a := range all {
		x.Asks[a.ID] = a
	}

	views := s.Views()
	for _, v := range views {
		x.roles[v.Role] = v
	}

	todos, _ := todolist.Todo(s.Crew, x.Now, views)
	for _, it := range todos {
		// An ask about a task is that task's question; a task waiting on the owner is its own item. A decided item
		// is no question of the task's.
		if it.Task != "" && it.Waits() {
			if _, ok := x.todo[it.Task]; !ok || it.Kind != "waiting" {
				x.todo[it.Task] = it
			}
		}
	}

	return x
}

// prev and next are the chain's links: a task taken from a parked item and the item a task was parked as; a parked
// item's task it came from and the one it became.
func (x *ItemIndex) prev(id string) string {
	if strings.HasPrefix(id, "T-") {
		return x.from[id]
	}

	return x.later[id].From
}

func (x *ItemIndex) next(id string) string {
	if strings.HasPrefix(id, "T-") {
		return x.tasks[id].Later
	}

	return x.later[id].Task
}

func (x *ItemIndex) known(id string) bool {
	if strings.HasPrefix(id, "T-") {
		_, ok := x.tasks[id]
		return ok
	}

	_, ok := x.later[id]

	return ok
}

// chain walks from id back to its root and on to its head; a link to an item that does not read ends the walk.
func (x *ItemIndex) chain(id string) (ids []string, at int) {
	seen := map[string]bool{id: true}

	var back []string
	for p := x.prev(id); p != "" && x.known(p) && !seen[p] && len(back) < chainMax; p = x.prev(p) {
		seen[p] = true
		back = append(back, p)
	}

	for i := len(back) - 1; i >= 0; i-- {
		ids = append(ids, back[i])
	}

	at = len(ids)
	ids = append(ids, id)

	for n := x.next(id); n != "" && x.known(n) && !seen[n] && len(ids) < 2*chainMax; n = x.next(n) {
		seen[n] = true
		ids = append(ids, n)
	}

	return ids, at
}

func (x *ItemIndex) step(id string) ItemStep {
	if t, ok := x.tasks[id]; ok {
		st := ItemStep{ID: id, Kind: "task", Title: t.Headline(), State: string(t.State), Role: t.Role, On: t.On,
			Project: t.Where(), Note: t.Note, Created: t.Created, Updated: t.Updated}
		if t.Result != nil {
			if d, err := record.Load(x.stateDir, "result", t.ID, t.Result.Revision); err == nil {
				st.Result = d.Values["summary"]
			}
		}

		return st
	}

	it := x.later[id]

	return ItemStep{ID: id, Kind: "later", Title: it.Text, State: string(it.State), Role: it.Role, Note: it.Note,
		Created: it.Created, Updated: it.Created}
}

// Card resolves one id.
func (x *ItemIndex) Card(id string) ItemCard {
	id = strings.ToUpper(id)
	c := ItemCard{ID: id}

	if strings.HasPrefix(id, "A-") {
		a, ok := x.Asks[id]
		if !ok {
			return c
		}

		c.Found, c.Kind, c.Talk, c.Since = true, "ask", a.Role, a.Created
		c.Ask = &ItemAsk{ID: a.ID, Kind: string(a.Kind), Title: a.Title, Text: a.Text, Rec: a.Rec, Reason: a.Reason,
			Instead: a.Instead, Checked: a.Checked, Role: a.Role, Task: a.Task, Project: a.Project, Open: a.Open(), Created: a.Created,
			State: string(a.State), ClosedBy: a.ClosedBy, Entered: a.Entered,
			To: a.Addressee(), Rule: rulework.RuleWords(a)}
		if c.Ask.Project == "" && a.Task != "" {
			c.Ask.Project = x.tasks[a.Task].Where()
		}

		c.Who = "a " + string(a.Kind)
		if a.Kind == asks.Decided {
			c.Who = "a decision taken"
		}

		switch {
		case a.Open():
			c.State, c.Decision = "need", AskDecision(a)
			// A decided item waits on nobody, so it is never late.
			c.Overdue = a.Kind != asks.Decided && !a.CompletionNotice() && x.Now.Sub(a.Created) > todolist.OverdueAfter
		case a.State == asks.Parked:
			c.State, c.Since = "parked", a.Updated
		default:
			c.State, c.Since = "done", a.Updated
		}

		return c
	}

	if !x.known(id) {
		return c
	}

	ids, at := x.chain(id)
	c.Found, c.At = true, at
	c.Kind = map[bool]string{true: "task", false: "later"}[strings.HasPrefix(id, "T-")]

	for _, s := range ids {
		c.Chain = append(c.Chain, x.step(s))
	}

	x.headState(&c)

	return c
}

// headState says where the chain's head stands and what the owner can do about it.
func (x *ItemIndex) headState(c *ItemCard) {
	head := c.Chain[len(c.Chain)-1]
	c.Talk, c.Since = head.Role, head.Updated

	if head.Kind == "later" {
		it := x.later[head.ID]
		c.Who = it.Role

		switch it.State {
		case later.Done:
			c.State = "done"
		case later.Dropped:
			c.State = "dropped"
		default:
			c.State, c.Back = "parked", head.ID
		}

		// Parked from no task: it was the dispatcher's to keep.
		if c.Talk == "" {
			c.Talk = x.dispatch
		}

		return
	}

	t := x.tasks[head.ID]
	c.Who = t.Role

	switch t.State {
	case task.Done:
		c.State = "done"
	case task.Dropped:
		c.State = "dropped"
	case task.Parked:
		// Its parked item does not read (else it would be the head).
		c.State = "parked"
	case task.Waiting:
		it, mine := x.todo[t.ID]

		switch {
		case mine:
			c.State, c.Who, c.Decision = "need", "", x.todoDecision(it)
			c.Overdue = x.Now.Sub(it.Created) > todolist.OverdueAfter
		case t.On != "":
			c.State, c.Who = "on", t.On
		default:
			// Answered: the turn is the dispatcher's.
			c.State, c.Who = "on", x.dispatch
		}
	default:
		if it, ok := x.todo[t.ID]; ok {
			// An open task with an ask about it waits on the owner all the same.
			c.State, c.Who, c.Decision = "need", "", x.todoDecision(it)
			c.Overdue = x.Now.Sub(it.Created) > todolist.OverdueAfter

			return
		}

		v := x.roles[t.Role]

		switch {
		case t.Delivery != nil && t.Delivery.AcceptedAt.IsZero():
			c.State = "queued"
		case v.State == shift.PresenceUp && v.Status == "busy":
			c.State = "busy"
		default:
			// Taken, and its role is not working on anything now: idle (since when it went idle) or down.
			c.State = "with"
			if v.State == shift.PresenceUp && v.Status == "idle" {
				c.Idle = true
				if !v.Since.IsZero() {
					c.Since = v.Since
				}
			}
		}
	}
}

func (x *ItemIndex) todoDecision(it todolist.Item) *ItemDecision {
	if a, ok := x.Asks[it.ID]; ok {
		return AskDecision(a)
	}

	return &ItemDecision{ID: it.ID, Action: "answer", Text: "Yes", Word: "Yes"}
}
