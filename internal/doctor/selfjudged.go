package doctor

import (
	"fmt"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/task"
)

// SelfJudgedPlace is one place where a role still judges, authorizes or measures its own work, as zmina doctor names it: what the
// crew allows there, and what stands in it now.
type SelfJudgedPlace struct {
	What string
	// Tasks are the open tasks it applies to now (for a check after merge, the tasks whose check is still to run); Items the asks or
	// lessons that stand in it, when the place is one of those.
	Tasks, Items []string
	// Unit names what Tasks counts: "open tasks", or "tasks whose check waits to run".
	Unit string
	// Guarded says what keeps it from judging alone today (the owner's merge of a lesson): the line is ok, whatever stands in it.
	Guarded string
}

// Detail is the place in one line: `criteria the task's own role wrote: 2 open tasks (T-4, T-9)`, `…: 3 on 2 open tasks (A-5 on
// T-4, …)`, `…: none now`.
func (p SelfJudgedPlace) Detail() string {
	unit := p.Unit
	if unit == "" {
		unit = "open tasks"
	}

	if len(p.Tasks) == 1 {
		unit = strings.Replace(unit, "tasks", "task", 1)
	}

	switch {
	case len(p.Items) > 0 && len(p.Tasks) > 0:
		return fmt.Sprintf("%s: %d on %d %s (%s)", p.What, len(p.Items), len(p.Tasks), unit, ClipList(p.Items))
	case len(p.Items) > 0:
		return fmt.Sprintf("%s: %d (%s)", p.What, len(p.Items), ClipList(p.Items))
	case len(p.Tasks) > 0:
		return fmt.Sprintf("%s: %d %s (%s)", p.What, len(p.Tasks), unit, ClipList(p.Tasks))
	default:
		return p.What + ": none now"
	}
}

// SelfJudged is every place a role judges its own case in a crew with c's file, tasks, asks and lessons. A role is its own judge
// when it, or another copy of its seat (ledger.SelfSet), sets what its work is measured by or records the word on it.
func SelfJudged(c *crew.Crew, tasks []task.Task, items []asks.Ask, lessons []lesson.Lesson) []SelfJudgedPlace {
	self := func(by, role string) bool { return ledger.SelfSet(by, role, c.Dispatcher) }

	var (
		afterMerge, criteria, unkept, handed, word, own SelfJudgedPlace
		decided, answered, reach                        SelfJudgedPlace
	)

	active := map[string]task.Task{}

	for _, t := range tasks {
		if am := t.AfterMerge; am.Pending() && t.State != task.Dropped && self(am.By, t.Role) {
			afterMerge.Tasks = append(afterMerge.Tasks, t.ID)
		}

		if !t.State.Active() {
			continue
		}

		active[t.ID] = t

		switch {
		case len(t.Criteria) == 0:
		case t.CriteriaBy == "":
			unkept.Tasks = append(unkept.Tasks, t.ID)
		case self(t.CriteriaBy, t.Role):
			criteria.Tasks = append(criteria.Tasks, t.ID)
		}

		if self(t.By, t.Role) {
			handed.Tasks = append(handed.Tasks, t.ID)
		}

		if c.Dispatcher != "" && t.Role == c.Dispatcher {
			own.Tasks = append(own.Tasks, t.ID)
		} else if onWord(c, t) {
			word.Tasks = append(word.Tasks, t.ID)
		}
	}

	for _, a := range items {
		t, ok := active[task.Normalize(a.Task)]
		if a.Task == "" || !ok {
			continue
		}

		if a.Kind == asks.Decided && a.Open() && self(a.Role, t.Role) {
			decided.Items = append(decided.Items, a.ID+" on "+t.ID)
			decided.Tasks = appendNew(decided.Tasks, t.ID)
		}

		// ClosedBy is `role dev`, or `role dev, entered by …`: the asker recorded the answer to its own ask.
		if by, ok := strings.CutPrefix(a.ClosedBy, "role "); ok && !a.Open() && a.Role != "" {
			if name, _, _ := strings.Cut(by, ","); self(name, a.Role) {
				answered.Items = append(answered.Items, a.ID+" on "+t.ID)
				answered.Tasks = appendNew(answered.Tasks, t.ID)
			}
		}
	}

	for _, l := range lessons {
		if (l.State == lesson.New || l.State == lesson.InMR) && (l.Applies == lesson.Role || l.Applies == lesson.Every) && l.Role != "" {
			reach.Items = append(reach.Items, l.ID+" by "+l.Role)
		}
	}

	afterMerge.What, afterMerge.Unit = "check after merge the task's own role set (still runs; a pass shows self-set)",
		"tasks whose check waits to run"
	criteria.What = "criteria the task's own role wrote"
	handed.What = "tasks a role handed itself"
	word.What = "tasks done on the worker's word (no check, no review)"
	decided.What = "decided items a role recorded on its own task"
	answered.What = "asks a role answered or closed on its own"

	places := []SelfJudgedPlace{afterMerge, criteria, handed, word, decided, answered}

	if c.Dispatcher != "" {
		own.What = "the dispatcher's own tasks (it sets their check; its close is not reviewed)"
		places = append(places, own)
	}

	if len(unkept.Tasks) > 0 {
		unkept.What = "criteria set before zmina kept who set them"
		places = append(places, unkept)
	}

	reach.What, reach.Guarded = "lessons that reach their filer's own seat", "the owner's merge of the lessons draft applies each"

	return append(places, reach)
}

// appendNew adds id to ids unless it is there.
func appendNew(ids []string, id string) []string {
	if slices.Contains(ids, id) {
		return ids
	}

	return append(ids, id)
}

// onWord says whether closing t as done rests on its worker's word alone: no check runs on the close (none of its own, and the
// crew's done_check does not reach a task with no worktree) and no review follows (auto_review is off or names no reviewer, or the
// task has no worktree). A review task closes on a verdict and a sweep on zmina later swept: neither is its worker's word on its
// own work.
func onWord(c *crew.Crew, t task.Task) bool {
	if t.Review != nil || len(t.Sweep) > 0 || t.Check != nil {
		return false
	}

	if t.Worktree == "" {
		return true
	}

	crewCheck := c.DoneCheck != nil && !c.DoneCheck.Off()
	_, reviewer := c.ReviewRule()

	return !crewCheck && (c.AutoReview.Rounds == 0 || !reviewer)
}
