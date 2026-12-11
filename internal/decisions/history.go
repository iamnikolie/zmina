package decisions

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/work"
)

type Intervention struct {
	Work      string    `json:"work"`
	Delivered time.Time `json:"delivered"`
	Count     int       `json:"interventions"`
	Answers   []string  `json:"answered_asks"`
	Direct    int       `json:"direct_task_answers"`
	Shared    int       `json:"shared_task_answers"`
}

// Interventions counts recorded owner actions during each delivered work.
// A task shared between works contributes to each, and is flagged. An ask's
// derived task marker is never a second answer. Group submissions count once.
func Interventions(b *work.Book, all []asks.Ask, log []events.Event) []Intervention {
	type index struct {
		at      int
		created time.Time
		groups  map[string]bool
	}
	out := []Intervention{}
	target := map[string]index{}
	linked := map[string][]string{}
	taskWorks := map[string][]string{}
	for _, w := range b.Works {
		if w.State != work.Done || w.Closed == nil {
			continue
		}
		target[w.ID] = index{at: len(out), created: w.Created, groups: map[string]bool{}}
		out = append(out, Intervention{Work: w.ID, Delivered: w.Closed.At, Answers: []string{}})
	}
	for _, t := range b.Tasks {
		for _, ref := range t.Works {
			r, err := work.ParseRef(ref)
			if err != nil || !r.Local(b.Node, b.Crew) || slices.Contains(taskWorks[t.ID], r.ID) {
				continue
			}
			taskWorks[t.ID] = append(taskWorks[t.ID], r.ID)
		}
	}
	lineage := map[string]string{}
	count := func(id string, at time.Time, ask string, shared bool) {
		row, ok := target[id]
		if !ok || at.Before(row.created) || at.After(out[row.at].Delivered) {
			return
		}
		v := &out[row.at]
		if ask != "" {
			v.Answers = append(v.Answers, ask)
			if token := lineage[ask]; token != "" {
				if row.groups[token] {
					return
				}
				row.groups[token] = true
			}
		} else {
			v.Direct++
		}
		if shared {
			v.Shared++
		}
		v.Count++
	}
	for _, e := range log {
		if e.Event == "decision-group" && e.Role == "hand" {
			members := strings.Fields(e.Detail)
			if len(members) > 2 {
				for _, id := range members[1:] {
					lineage[id] = members[0]
				}
			}
		}
		if e.Event != "answered" || (e.Role != "hand" && e.Role != "ui") || e.Task == "" || !strings.HasPrefix(e.Detail, e.Task+" · ") {
			continue
		}
		for _, id := range taskWorks[e.Task] {
			count(id, e.TS, "", len(taskWorks[e.Task]) > 1)
		}
	}
	for _, q := range all {
		if !q.ForOwner() || q.Open() || q.CompletionNotice() || q.LapsedUnanswered() || q.Kind == asks.Decided && q.State != asks.Answered {
			continue
		}
		if q.ClosedBy != "owner" && !strings.HasPrefix(q.ClosedBy, "owner, ") && !strings.HasPrefix(q.ClosedBy, "plugin ") {
			continue
		}
		if q.Work != "" {
			if r, err := work.ParseRef(q.Work); err == nil && r.Local(b.Node, b.Crew) {
				linked[q.ID] = []string{r.ID}
			}
		} else if len(q.Stuck) > 0 {
			linked[q.ID] = q.Stuck
		} else if q.Task != "" {
			linked[q.ID] = taskWorks[q.Task]
		}
		for _, id := range linked[q.ID] {
			count(id, q.Updated, q.ID, len(linked[q.ID]) > 1)
		}
	}
	return out
}

type Cursor struct {
	Version int               `json:"version"`
	At      time.Time         `json:"at"`
	Prints  map[string]string `json:"prints"`
}
type Change struct {
	ID     string `json:"id"`
	Change string `json:"change"`
	State  string `json:"state,omitempty"`
	Title  string `json:"title,omitempty"`
}
type Delta struct {
	Since   time.Time `json:"since,omitzero"`
	AsOf    time.Time `json:"as_of"`
	Changes []Change  `json:"changes"`
}

// Changes compares content per record rather than a fleet clock. A late
// event or an edit at the same timestamp therefore remains visible.
func Changes(dir string, b *work.Book, visible []Explanation, now time.Time, mark bool) (Delta, error) {
	path := filepath.Join(dir, "owner-visit.json")
	old := Cursor{}
	if raw, err := os.ReadFile(path); err == nil {
		if err = json.Unmarshal(raw, &old); err != nil {
			return Delta{}, err
		}
		if old.Version != 1 || old.Prints == nil {
			return Delta{}, errors.New("invalid or newer owner visit cursor")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Delta{}, err
	}
	cur := Cursor{Version: 1, At: now, Prints: map[string]string{}}
	d := Delta{Since: old.At, AsOf: now, Changes: []Change{}}
	add := func(id, title, state string, v any) {
		p := hash(v)
		cur.Prints[id] = p
		if old.Prints[id] == p {
			return
		}
		kind := "added"
		if old.Prints[id] != "" {
			kind = "changed"
		}
		d.Changes = append(d.Changes, Change{ID: id, Title: title, State: state, Change: kind})
	}
	for _, w := range b.Works {
		add(w.ID, w.Title, string(w.State), []any{w.Title, w.DoneWhen, w.Why, w.Now, w.State, w.Wait, w.Closed, w.Acceptance})
	}
	for _, t := range b.Tasks {
		add(t.ID, t.Headline(), string(t.State), []any{t.Title, t.Asked, t.State, t.Role, t.Note, t.Result, t.Answered, t.Closed})
	}
	for _, q := range visible {
		add(q.ID, q.Question, string(q.State), q)
	}
	for id := range old.Prints {
		if _, ok := cur.Prints[id]; !ok {
			d.Changes = append(d.Changes, Change{ID: id, Change: "left view"})
		}
	}
	sort.Slice(d.Changes, func(i, j int) bool { return d.Changes[i].ID < d.Changes[j].ID })
	if mark {
		data, err := json.Marshal(cur)
		if err != nil {
			return Delta{}, err
		}
		if err = fsx.WriteFile(path, data, 0o600); err != nil {
			return Delta{}, err
		}
	}
	return d, nil
}
