package decisions

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/recovery"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/word"
)

type Commitment struct {
	ID        string     `json:"id"`
	By        string     `json:"by,omitempty"`
	Task      string     `json:"task,omitempty"`
	TaskState task.State `json:"task_state,omitempty"`
	Text      string     `json:"text"`
	Source    string     `json:"source,omitempty"`
	Due       time.Time  `json:"due,omitzero"`
	Resolved  time.Time  `json:"resolved,omitzero"`
	Status    string     `json:"status"`
}

// Only explicit future statements with an absolute timestamp qualify.
// This is a review candidate, never proof that the action was missed.
var promise = regexp.MustCompile(`(?im)^[ \t]*(?:I will|we will|I['’]ll|we['’]ll|я обещаю|мы обещаем|я зроблю|ми зробимо)[ \t]+([^\r\n]{2,240}?)[ \t]+(?:by|до)[ \t]+([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:Z|[+-][0-9]{2}:[0-9]{2}))[ .!\t]*$`)

func Commitments(dir string, st recovery.State, tasks []task.Task, now time.Time) ([]Commitment, error) {
	out := []Commitment{}
	byID := map[string]task.Task{}
	tracked := map[string]bool{}
	for _, t := range tasks {
		byID[t.ID] = t
		tracked[word.Key(t.Asked)] = true
		tracked[word.Key(t.Title)] = true
	}
	for _, f := range st.Followups {
		tracked[word.Key(f.Text)] = true
		c := Commitment{ID: f.ID, By: f.By, Text: f.Text, Task: f.Task, TaskState: byID[f.Task].State, Due: f.Due, Resolved: f.Resolved, Source: f.Source}
		switch {
		case !f.Resolved.IsZero():
			if f.Due.IsZero() || !f.Resolved.After(f.Due) {
				continue
			}
			c.Status = "resolved late"
		case f.Due.IsZero():
			c.Status = "undated"
		case !now.Before(f.Due):
			c.Status = "overdue"
		default:
			c.Status = "pending"
		}
		out = append(out, c)
	}
	for _, t := range tasks {
		check := func(source, text string) {
			for _, m := range promise.FindAllStringSubmatch(text, -1) {
				if tracked[word.Key(m[0])] || tracked[word.Key(m[1])] {
					continue
				}
				due, err := time.Parse(time.RFC3339, m[2])
				if err != nil || due.After(now) {
					continue
				}
				id := hash([]string{t.ID, source, m[0]})
				out = append(out, Commitment{ID: id, By: t.Role, Task: t.ID, TaskState: t.State, Text: strings.TrimSpace(m[0]), Due: due, Source: source, Status: "untracked candidate"})
			}
		}
		check("task note", t.Note)
		// A handoff inherited from a previous task is that original
		// author's commitment and is read from the original task only.
		if t.Result != nil && (t.Result.Task == "" || t.Result.Task == t.ID) {
			d, err := record.Load(dir, "result", t.ID, t.Result.Revision)
			if err != nil {
				out = append(out, Commitment{ID: t.ID, Task: t.ID, By: t.Role, Source: "next_step " + t.Result.Revision, Status: "handoff unavailable"})
				continue
			}
			check("next_step "+t.Result.Revision, d.Values["next_step"])
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Due.IsZero() != b.Due.IsZero() {
			return !a.Due.IsZero()
		}
		if a.Due.Equal(b.Due) {
			return a.ID < b.ID
		}
		return a.Due.Before(b.Due)
	})
	return out, nil
}
