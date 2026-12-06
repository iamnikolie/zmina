package cmd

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

// selfJudgedPlace is one place where a role still judges, authorizes or measures its own work, as zmina doctor names it: what the
// crew allows there, and what stands in it now.
type selfJudgedPlace struct {
	what string
	// tasks are the open tasks it applies to now (for a check after merge, the tasks whose check is still to run); items the asks or
	// lessons that stand in it, when the place is one of those.
	tasks, items []string
	// unit names what tasks counts: "open tasks", or "tasks whose check waits to run".
	unit string
	// guarded says what keeps it from judging alone today (the owner's merge of a lesson): the line is ok, whatever stands in it.
	guarded string
}

// detail is the place in one line: `criteria the task's own role wrote: 2 open tasks (T-4, T-9)`, `…: 3 on 2 open tasks (A-5 on
// T-4, …)`, `…: none now`.
func (p selfJudgedPlace) detail() string {
	unit := p.unit
	if unit == "" {
		unit = "open tasks"
	}

	if len(p.tasks) == 1 {
		unit = strings.Replace(unit, "tasks", "task", 1)
	}

	switch {
	case len(p.items) > 0 && len(p.tasks) > 0:
		return fmt.Sprintf("%s: %d on %d %s (%s)", p.what, len(p.items), len(p.tasks), unit, clipList(p.items))
	case len(p.items) > 0:
		return fmt.Sprintf("%s: %d (%s)", p.what, len(p.items), clipList(p.items))
	case len(p.tasks) > 0:
		return fmt.Sprintf("%s: %d %s (%s)", p.what, len(p.tasks), unit, clipList(p.tasks))
	default:
		return p.what + ": none now"
	}
}

// checkSelfJudged is zmina doctor's self-judged section: each place this crew's file and ledger let a role judge its own case, with
// the count of open tasks it applies to. It shows and refuses nothing: a place something stands in is a warning, never a failure.
func checkSelfJudged(c *crew.Crew, add func(name, level, format string, args ...any)) {
	tasks, badTasks, err := taskStore(c).ScanFiles()
	if err != nil {
		return
	}

	// Who set what on a task written before zmina kept it is read from the log.
	withSetByFromLog(c, tasks)

	items, badAsks, _ := askStore(c).Scan()

	// The counts below leave out what did not read: said, so that none of them reads as the whole.
	if unread := unreadableLedger(badTasks, badAsks); len(unread) > 0 {
		files := "files"
		if len(unread) == 1 {
			files = "file"
		}

		add("self-judged", "warn", "counts partial: %d %s did not read (%s)", len(unread), files, clipList(unread))
	}
	lessons, _ := lessonStore(c).All()

	for _, p := range selfJudged(c, tasks, items, lessons) {
		level, detail := "ok", p.detail()

		switch {
		case p.guarded != "":
			detail += " · " + p.guarded
		case len(p.tasks) > 0 || len(p.items) > 0:
			level = "warn"
		}

		add("self-judged", level, "%s", detail)
	}
}

// selfJudged is every place a role judges its own case in a crew with c's file, tasks, asks and lessons. A role is its own judge
// when it, or another copy of its seat (ledger.SelfSet), sets what its work is measured by or records the word on it.
func selfJudged(c *crew.Crew, tasks []task.Task, items []asks.Ask, lessons []lesson.Lesson) []selfJudgedPlace {
	self := func(by, role string) bool { return ledger.SelfSet(by, role, c.Dispatcher) }

	var (
		afterMerge, criteria, unkept, handed, word, own selfJudgedPlace
		decided, answered, reach                        selfJudgedPlace
	)

	active := map[string]task.Task{}

	for _, t := range tasks {
		if am := t.AfterMerge; am.Pending() && t.State != task.Dropped && self(am.By, t.Role) {
			afterMerge.tasks = append(afterMerge.tasks, t.ID)
		}

		if !t.State.Active() {
			continue
		}

		active[t.ID] = t

		switch {
		case len(t.Criteria) == 0:
		case t.CriteriaBy == "":
			unkept.tasks = append(unkept.tasks, t.ID)
		case self(t.CriteriaBy, t.Role):
			criteria.tasks = append(criteria.tasks, t.ID)
		}

		if self(t.By, t.Role) {
			handed.tasks = append(handed.tasks, t.ID)
		}

		if c.Dispatcher != "" && t.Role == c.Dispatcher {
			own.tasks = append(own.tasks, t.ID)
		} else if onWord(c, t) {
			word.tasks = append(word.tasks, t.ID)
		}
	}

	for _, a := range items {
		t, ok := active[task.Normalize(a.Task)]
		if a.Task == "" || !ok {
			continue
		}

		if a.Kind == asks.Decided && a.Open() && self(a.Role, t.Role) {
			decided.items = append(decided.items, a.ID+" on "+t.ID)
			decided.tasks = appendNew(decided.tasks, t.ID)
		}

		// ClosedBy is `role dev`, or `role dev, entered by …`: the asker recorded the answer to its own ask.
		if by, ok := strings.CutPrefix(a.ClosedBy, "role "); ok && !a.Open() && a.Role != "" {
			if name, _, _ := strings.Cut(by, ","); self(name, a.Role) {
				answered.items = append(answered.items, a.ID+" on "+t.ID)
				answered.tasks = appendNew(answered.tasks, t.ID)
			}
		}
	}

	for _, l := range lessons {
		if (l.State == lesson.New || l.State == lesson.InMR) && (l.Applies == lesson.Role || l.Applies == lesson.Every) && l.Role != "" {
			reach.items = append(reach.items, l.ID+" by "+l.Role)
		}
	}

	afterMerge.what, afterMerge.unit = "check after merge the task's own role set (still runs; a pass shows self-set)",
		"tasks whose check waits to run"
	criteria.what = "criteria the task's own role wrote"
	handed.what = "tasks a role handed itself"
	word.what = "tasks done on the worker's word (no check, no review)"
	decided.what = "decided items a role recorded on its own task"
	answered.what = "asks a role answered or closed on its own"

	places := []selfJudgedPlace{afterMerge, criteria, handed, word, decided, answered}

	if c.Dispatcher != "" {
		own.what = "the dispatcher's own tasks (it sets their check; its close is not reviewed)"
		places = append(places, own)
	}

	if len(unkept.tasks) > 0 {
		unkept.what = "criteria set before zmina kept who set them"
		places = append(places, unkept)
	}

	reach.what, reach.guarded = "lessons that reach their filer's own seat", "the owner's merge of the lessons draft applies each"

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
