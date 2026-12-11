package todolist

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

// Impact is a transparent ordering heuristic for requests. It estimates
// neither financial loss nor the time the owner needs to answer.
type Impact struct {
	Revision string    `json:"revision"`
	Score    int       `json:"score"`
	Reasons  []string  `json:"reasons"`
	Affected []string  `json:"affected,omitempty"`
	Until    time.Time `json:"until,omitzero"`
}

// Rank links explicit local dependencies only. A shared parent counts once.
// Closed works, stale references and a similarly named remote work add nothing.
func Rank(items []Item, works []work.Work, tasks []task.Task, node, crew string, now time.Time) {
	open := map[string]bool{}
	deps := map[string][]string{}
	taskWorks := map[string][]string{}
	local := func(ref string) string {
		if r, err := work.ParseRef(ref); err == nil && r.Local(node, crew) {
			return r.ID
		}
		return ""
	}
	for _, w := range works {
		if !w.State.Open() {
			continue
		}
		open[w.ID] = true
		for _, p := range w.Parents {
			deps[w.ID] = append(deps[w.ID], local(p))
		}
		if w.Wait != nil && w.Wait.On == work.OnWork {
			on := local(w.Wait.What)
			deps[on] = append(deps[on], w.ID)
		}
	}
	for _, t := range tasks {
		taskWorks[t.ID] = t.Works
	}
	for i := range items {
		it := &items[i]
		if !it.Waits() {
			continue
		}
		queue := append([]string{it.Work}, it.Works...)
		for _, ref := range taskWorks[it.Task] {
			queue = append(queue, local(ref))
		}
		seen := map[string]bool{}
		raw, _ := json.Marshal([]any{it.ID, it.Text, it.Title, it.Role, it.Rec, it.Reason, it.Options, it.Blocks, it.Work, it.Task, it.Security, it.Decide, it.Created, it.Until})
		m := &Impact{Until: it.Until, Revision: fmt.Sprintf("%x", sha256.Sum256(raw))}
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if seen[id] || !open[id] {
				continue
			}
			seen[id] = true
			m.Affected = append(m.Affected, id)
			queue = append(queue, deps[id]...)
		}
		slices.Sort(m.Affected)
		add := func(n int, why string) { m.Score += n; m.Reasons = append(m.Reasons, why) }
		if it.Security {
			add(1000, "security decision")
		}
		if it.Blocks != "" {
			add(220, "blocks "+it.Blocks)
		} else if it.Holds || it.Kind == "waiting" {
			add(150, "waiting task")
		}
		if !it.Until.IsZero() {
			switch left := it.Until.Sub(now); {
			case left <= 0:
				add(300, "answer past due")
			case left <= time.Hour:
				add(250, "due within one hour")
			case left <= 24*time.Hour:
				add(100, "due within a day")
			}
		}
		if n := len(m.Affected); n > 0 {
			why := "affects " + m.Affected[0]
			if n > 1 {
				why = fmt.Sprintf("affects %d open works", n)
			}
			add(15*min(n, 5), why)
		}
		if it.Decide && !it.Security {
			add(60, "owner decision")
		}
		if it.Overdue {
			add(40, "waiting over a day")
		}
		if len(m.Reasons) == 0 {
			add(0, "no recorded blocker")
		}
		it.Impact = m
	}
}
