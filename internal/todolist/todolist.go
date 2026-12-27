package todolist

import (
	"cmp"
	"slices"
	"sort"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todoflow"
)

// OverdueAfter is how old a todo item gets before it is shown as overdue.
const OverdueAfter = 24 * time.Hour

// Item is one thing waiting on the owner: an ask (decision or check) or a task in state waiting; or, last, a
// decided item, which waits on nobody and is there for him to read.
type Item struct {
	Impact *Impact `json:"impact,omitempty"`
	// Crew is the crew's key on the ui page, which shows every crew's todo as one list.
	Crew string `json:"crew,omitempty"`
	ID   string `json:"id"`
	Kind string `json:"kind"` // decision | check | decided | waiting | later
	Text string `json:"text"`
	// Title is the item in a few words: the ask's title, the waiting task's headline.
	Title string `json:"title,omitempty"`
	// Project and URL are the task's, when the item is about one.
	Project string `json:"project,omitempty"`
	URL     string `json:"url,omitempty"`
	// Rec and Reason are a decision's recommendation; Note is a waiting task's note. A decided item has its Reason and
	// what the role did not do (Instead).
	Rec     string `json:"rec,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Instead string `json:"instead,omitempty"`
	// Options are the answers the asker offered (an ask's --option).
	Options []string `json:"options,omitempty"`
	Note    string   `json:"note,omitempty"`
	Role    string   `json:"role,omitempty"`
	Task    string   `json:"task,omitempty"`
	Blocks  string   `json:"blocks,omitempty"`
	// Work is the work (W-<n>) an ask is about; Works the stuck works a question lists (asks.Ask.Stuck).
	Work  string   `json:"work,omitempty"`
	Works []string `json:"works,omitempty"`
	// Entered: an ask added from a session of another crew (asks.Ask.Entered).
	Entered string `json:"entered,omitempty"`
	// Security: an ask about security (todo add --security).
	Security bool `json:"security,omitempty"`
	// Decide: an ask of the class decide (todo add --decide, or about security), which goes to the owner at once and
	// never lapses; every other ask is a look, for his digest. Lapses is when a look lapses unanswered (crew ask_shelf).
	Decide bool      `json:"decide,omitempty"`
	Lapses time.Time `json:"lapses,omitzero"`
	// Until is when the asker wants it answered by (todo add --until); zero when it gave no time.
	Until time.Time `json:"until,omitzero"`
	// Checked is what a role that did not ask found when it compared the ask with its source (todo checked).
	Checked *asks.Checked `json:"checked,omitempty"`
	// Holds is set on the ui page: something stands until the owner answers (a waiting task, a blocking ask).
	Holds   bool      `json:"holds,omitempty"`
	Created time.Time `json:"created"`
	Overdue bool      `json:"overdue,omitempty"`
	// Plain is an ask said for the owner (zmina plain), set on the ui page.
	Plain *plain.Entry `json:"plain,omitempty"`
	// Pushed is when it last went through the notify command (see pushTick).
	Pushed time.Time `json:"pushed,omitzero"`
	// ByAlarm: an ask a reminder made when it rang (its push went with the reminder).
	ByAlarm bool `json:"-"`
	// Class is the ask's class as plugins are told it (classOf): decide, look, or none.
	Class string `json:"-"`
	// Named is the title someone gave it (an ask's --title, a task's title), never one made from its text: the only
	// words of it a push sends.
	Named string `json:"-"`
	// Action is an ask's crew push (todo add --action): a plugin allowed it is told its diff and the sum of its yes.
	Action *asks.Action `json:"-"`
	// Quiet: a notice no plugin is told of (asks.Ask.Quiet).
	Quiet bool `json:"quiet,omitempty"`
}

// Decided reports whether the item is a decided one: a role took the decision itself, and nothing waits on the owner.
func (it Item) Decided() bool { return it.Kind == string(asks.Decided) }

// Result identifies a work receipt kept on the list for reading. A decision or
// blocker always takes precedence, including on snapshots from older peers.
func (it Item) Result() bool {
	return it.Quiet && it.Kind == string(asks.Check) && !it.Decide && !it.Security && it.Blocks == "" && it.Action == nil
}

// Waits reports whether a person has anything to answer or do.
func (it Item) Waits() bool { return !it.Decided() && !it.Result() }

// AboutWork reports whether the item is about work id: the one it names, or one of the stuck works it lists.
func (it Item) AboutWork(id string) bool { return it.Work == id || slices.Contains(it.Works, id) }

// Todo is what waits on the owner, in the order it is shown: blocking first, then overdue, then the rest, oldest
// first inside each group. Receipts and previous decisions follow, newest first. A waiting task
// blocks only while its role is up and idle (held up by it, not busy elsewhere or down); an ask blocks when it says
// so. A decided item older than todoflow.DecidedKeep is left out. Files that do not read, and a store that does not, are returned
// as problems: the list is then not all there is. An ask addressed to a role (a worker's question to its lead) is not on it.
func Todo(c *crew.Crew, now time.Time, views []shift.View) ([]Item, []string) {
	return TodoFor(c, now, views, "", false)
}

// TodoFor is Todo for whom the asks are addressed to: "" is the owner (Todo), a role is that role's list, which holds only the
// asks addressed to it (no waiting task, no parked item: those are the owner's). withHidden: the decided items a shadow rule keeps off
// the list too (rulework.ShadowHidden), and those the crew's checker found to hold (todoflow.CheckedOff).
func TodoFor(c *crew.Crew, now time.Time, views []shift.View, to string, withHidden bool) ([]Item, []string) {
	idle := map[string]bool{}
	for _, v := range views {
		idle[v.Role] = v.State == shift.PresenceUp && v.Status == "idle"
	}

	var (
		items    []Item
		problems []string
	)

	all, p, err := (&asks.Store{Dir: c.Layout().Asks(), Rename: c.Canonical}).Scan()
	problems = append(problems, p...)

	if err != nil {
		problems = append(problems, err.Error())
	}

	// An ask about a task is that task's question: the task's waiting item folds into it, never shows twice.
	asked := map[string]int{}
	// A decided item about a task is no question: it only takes the task's project and link.
	decidedAbout := map[string][]int{}

	for _, a := range all {
		if a.Addressee() != to {
			continue
		}

		if a.Kind == asks.Decided {
			hidden := rulework.ShadowHidden(c, a, now) || todoflow.CheckedOff(c, a)
			if a.Open() && now.Sub(a.Created) <= todoflow.DecidedKeep && (withHidden || !hidden) {
				if a.Task != "" {
					decidedAbout[a.Task] = append(decidedAbout[a.Task], len(items))
				}

				items = append(items, Item{ID: a.ID, Kind: string(a.Kind), Text: a.Text, Title: a.Title, Reason: a.Reason,
					Instead: a.Instead, Role: a.Role, Task: a.Task, Project: a.Project, Created: a.Created, Entered: a.Entered, Named: a.Title,
					Checked: a.Checked})
			}

			continue
		}

		if a.Open() {
			it := Item{ID: a.ID, Kind: string(a.Kind), Text: a.Text, Title: a.Title, Rec: a.Rec,
				Reason: a.Reason, Options: a.Options, Role: a.Role, Task: a.Task, Blocks: a.Blocks, Work: a.Work, Works: a.Stuck, Project: a.Project, Created: a.Created,
				Security: a.Security, Decide: a.Decides(), ByAlarm: a.By == "alarm", Named: a.Title, Class: classOf(a), Action: a.Action,
				Entered: a.Entered, Until: a.Until, Checked: a.Checked, Quiet: a.CompletionNotice()}
			if a.Task != "" && it.Waits() {
				asked[a.Task] = len(items)
			}
			if todoflow.Lapses(a, c) {
				it.Lapses = a.ShelfStart().Add(c.AskShelfD())
			}

			items = append(items, it)
		}
	}

	if to != "" {
		return overdueSorted(items, now), problems
	}

	tasks, p, err := (&task.Store{Dir: c.Layout().Tasks(), Rename: c.Canonical}).Scan()
	problems = append(problems, p...)

	if err != nil {
		problems = append(problems, err.Error())
	}

	for _, t := range tasks {
		if i, ok := asked[t.ID]; ok {
			items[i].Project, items[i].URL = cmp.Or(items[i].Project, t.Where()), t.URL
		}

		for _, i := range decidedAbout[t.ID] {
			items[i].Project, items[i].URL = cmp.Or(items[i].Project, t.Where()), t.URL
		}

		// A task that waits on someone else is not the owner's to answer; one that names the owner is.
		if t.State != task.Waiting || c.OnOthers(t.On) || t.Answered.After(t.Updated) || t.Ignored.After(t.Updated) {
			continue
		}

		if i, ok := asked[t.ID]; ok {
			// The ask carries the question; the task adds its note and holds its role up the same way.
			if items[i].Note == "" {
				items[i].Note = t.Note
			}

			if items[i].Blocks == "" && idle[t.Role] {
				items[i].Blocks = t.Role
			}

			continue
		}

		it := Item{ID: t.ID, Kind: "waiting", Text: t.Asked, Title: t.Headline(), Note: t.Note, Role: t.Role,
			Task: t.ID, Project: t.Where(), URL: t.URL, Created: t.Updated, Named: t.Title}
		if idle[t.Role] {
			it.Blocks = t.Role
		}

		items = append(items, it)
	}

	// A parked item its alarm brought back (later add --until) is the owner's again until it is dealt with.
	parked, p, err := (&later.Store{Dir: c.Layout().Later()}).Scan()
	problems = append(problems, p...)

	if err != nil {
		problems = append(problems, err.Error())
	}

	for _, it := range parked {
		if it.Open() && !it.Back.IsZero() {
			items = append(items, Item{ID: it.ID, Kind: "later", Text: it.Text, Title: it.Text, Note: it.Note,
				Created: it.Back})
		}
	}

	return overdueSorted(items, now), problems
}

// overdueSorted marks what is overdue and puts the items in the todo's order.
func overdueSorted(items []Item, now time.Time) []Item {
	for i := range items {
		items[i].Overdue = items[i].Waits() && now.Sub(items[i].Created) >= OverdueAfter
	}

	SortTodo(items)

	return items
}

// classOf is an ask's class as the plugins are told it: decide, look, or none for an unclassed ask (from an older
// zmina, or made by zmina itself), which goes to them as every item went before the classes.
func classOf(a asks.Ask) string {
	switch {
	case a.Decides():
		return string(asks.Decide)
	case a.Looks():
		return string(asks.Look)
	}

	return ""
}

// SortTodo puts blocking items first, then the decides (security first among them), then overdue ones, then the rest;
// inside each group by kind (a decision, a task that waits on the owner, a check, a parked item back), then oldest first. The decided
// items come after the results, each group newest first.
func SortTodo(items []Item) {
	group := func(it Item) int {
		switch {
		case it.Decided():
			return 5
		case it.Result():
			return 4
		case it.Blocks != "":
			return 0
		case it.Security || it.Decide:
			return 1
		case it.Overdue:
			return 2
		}

		return 3
	}

	rank := map[string]int{string(asks.Decision): 0, "waiting": 1, string(asks.Check): 2, "later": 3}

	sort.SliceStable(items, func(i, j int) bool {
		gi, gj := group(items[i]), group(items[j])
		if gi != gj {
			return gi < gj
		}

		if gi >= 4 {
			return items[i].Created.After(items[j].Created)
		}

		if si, sj := items[i].Security, items[j].Security; si != sj {
			return si
		}

		if ki, kj := rank[items[i].Kind], rank[items[j].Kind]; ki != kj {
			return ki < kj
		}

		return items[i].Created.Before(items[j].Created)
	})
}
