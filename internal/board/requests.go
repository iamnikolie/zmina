package board

import (
	"regexp"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/work"
)

// A manual owner wait can name an ask at the start of its reference. Never
// extract an action target from a translated title or a passing mention.
var waitRef = regexp.MustCompile("^([Aa]-[0-9]+)(?:$|[[:space:]:])")

func waitID(w work.Work) string {
	if w.Wait != nil && w.Wait.On == work.OnOwner {
		if m := waitRef.FindStringSubmatch(strings.TrimSpace(w.Wait.What)); m != nil {
			return strings.ToUpper(m[1])
		}
	}
	return ""
}

// Only positive evidence can move a wait out of the owner's inbox. An old
// peer, missing file or failed read leaves the owner in control.
func answeredWait(w work.Work, steps []task.Task, store *asks.Store) bool {
	if w.Wait != nil {
		id := waitID(w)
		if id == "" {
			return false
		}
		a, err := store.Get(id)
		return err == nil && a.ID == id && a.Answered() && (a.State == asks.Yes || a.State == asks.Answered || a.State == asks.Done) && !a.Updated.Before(w.Wait.Since)
	}
	answered := false
	for _, t := range steps {
		if t.State == task.Waiting && t.On == "" {
			if !t.Answered.After(t.Updated) {
				return false
			}
			answered = true
		}
	}
	return answered
}

// The work card represents the first open question, even for a part on a
// different crew. Its action must go to the crew that owns that question.
func treeNeed(s Snapshot, w WorkItem, seen map[string]bool) *todolist.Item {
	key := w.Crew + "/" + w.ID
	if seen[key] || !w.Status.State.Open() {
		return nil
	}
	seen[key] = true
	ref := waitID(w.Work)
	for i := range s.Todo {
		t := &s.Todo[i]
		if t.Crew == w.Crew && t.Waits() && (t.AboutWork(w.ID) || t.Task != "" && slices.Contains(w.Steps, t.Task) || ref != "" && t.ID == ref) {
			return t
		}
	}
	for _, part := range PartsOf(s.Works, w) {
		if t := treeNeed(s, part, seen); t != nil {
			return t
		}
	}
	return nil
}

func (c *Card) setNeed(t *todolist.Item) {
	if t == nil || !t.Waits() {
		return
	}
	c.NeedID, c.NeedAt, c.NeedKind = t.ID, t.Crew, t.Kind
	if t.Plain != nil && t.Plain.Question != "" {
		c.Asked = t.Plain.Question
	}
}
