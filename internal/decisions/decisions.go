// Package decisions projects owner requests, answers and explicit commitments
// from a crew's existing records. No recommendation is an approval.
package decisions

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/word"
	"github.com/iamnikolie/zmina/internal/work"
)

func hash(v any) string {
	raw, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func Queue(items []todolist.Item, five bool) []todolist.Item {
	out := []todolist.Item{}
	for _, it := range items {
		if it.Waits() && it.Impact != nil && (!five || it.Kind == "decision" || it.Kind == "waiting") {
			out = append(out, it)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Impact.Score != b.Impact.Score {
			return a.Impact.Score > b.Impact.Score
		}
		if !a.Created.Equal(b.Created) {
			return a.Created.Before(b.Created)
		}
		return a.ID < b.ID
	})
	if five && len(out) > 5 {
		return out[:5]
	}
	return out
}

type Explanation struct {
	Title          string      `json:"title,omitempty"`
	Topics         string      `json:"topic,omitempty"`
	Options        []string    `json:"options,omitempty"`
	Until          time.Time   `json:"until,omitzero"`
	Security       bool        `json:"security,omitempty"`
	Decide         bool        `json:"decide,omitempty"`
	ID             string      `json:"id"`
	Question       string      `json:"question"`
	Work           string      `json:"work,omitempty"`
	Task           string      `json:"task,omitempty"`
	Recommendation string      `json:"recommendation,omitempty"`
	Reason         string      `json:"reason,omitempty"`
	Instead        string      `json:"instead,omitempty"`
	Rule           string      `json:"rule,omitempty"`
	Facts          []asks.Fact `json:"facts,omitempty"`
	State          asks.State  `json:"state"`
	By             string      `json:"closed_by,omitempty"`
	Answer         string      `json:"answer,omitempty"`
	At             time.Time   `json:"at"`
}

func Explain(c *crew.Crew, a asks.Ask, now time.Time) (Explanation, error) {
	if !a.ForOwner() || rulework.ShadowHidden(c, a, now) || todoflow.CheckedOff(c, a) {
		return Explanation{}, errors.New("no visible owner decision")
	}
	out := Explanation{ID: a.ID, Question: a.Text, Work: a.Work, Task: a.Task, Recommendation: a.Rec, Reason: a.Reason,
		Title: a.Title, Topics: a.About, Options: a.Options, Until: a.Until, Security: a.Security, Decide: a.Decides(),
		Instead: a.Instead, State: a.State, By: a.ClosedBy, Answer: a.Answer, At: a.Updated, Rule: rulework.RuleWords(a)}
	if out.Rule != "" {
		out.Facts = a.Rule.Facts
	}
	return out, nil
}

// Group requires an exact owner-facing question, context and option set.
// Only standalone, low-stakes choices can share an explicit answer.
type Group struct {
	Askers   []string `json:"askers"`
	Token    string   `json:"token"`
	IDs      []string `json:"ids"`
	Work     string   `json:"work"`
	Project  string   `json:"project,omitempty"`
	Title    string   `json:"title,omitempty"`
	Question string   `json:"question"`
	Options  []string `json:"options"`
	Rec      string   `json:"recommendation,omitempty"`
	Reason   string   `json:"reason,omitempty"`
	About    string   `json:"topic"`
}

func Groups(c *crew.Crew, all []asks.Ask, works []work.Work, now time.Time) []Group {
	open := map[string]work.Work{}
	for _, w := range works {
		if (w.State == work.Going || w.State == work.Waiting) && w.Closed == nil {
			open[w.ID] = w
		}
	}
	sets := map[string][]asks.Ask{}
	for _, a := range all {
		if a.State != asks.Open || a.Kind != asks.Decision || !a.ForOwner() || !a.Looks() || a.Quiet ||
			a.Action != nil || a.Rule != nil || a.Blocks != "" || a.Task != "" || a.Entered != "" ||
			a.Cond != "" || a.Instead != "" || !a.Passed.IsZero() || len(a.Stuck) != 0 || a.Lapse != nil || !a.Until.IsZero() || a.Receipt != "" ||
			strings.TrimSpace(a.About) == "" || open[a.Work].ID == "" || len(a.Options) < 2 || strings.TrimSpace(a.Text) == "" {
			continue
		}
		if todoflow.Lapses(a, c) && !now.Before(a.ShelfStart().Add(c.AskShelfD())) {
			continue
		}
		key := hash([]any{a.Work, a.Project, a.Title, a.About, a.Text, a.Rec, a.Reason, a.Options})
		sets[key] = append(sets[key], a)
	}
	out := []Group{}
	for _, group := range sets {
		if len(group) < 2 {
			continue
		}
		sort.Slice(group, func(i, j int) bool { return group[i].ID < group[j].ID })
		a := group[0]
		w := open[a.Work]
		// Open work can be reopened or have its delivery constraints
		// replaced without changing its title or acceptance turn.
		g := Group{Token: hash([]any{c.Path, group, w}), Work: a.Work, Project: a.Project, Title: a.Title, Question: a.Text, Options: a.Options, Rec: a.Rec, Reason: a.Reason, About: a.About}
		for _, q := range group {
			g.IDs = append(g.IDs, q.ID)
			g.Askers = append(g.Askers, q.Role)
		}
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IDs[0] < out[j].IDs[0] })
	return out
}

func Select(groups []Group, token, option string) (Group, error) {
	for _, g := range groups {
		if token == g.Token {
			if strings.TrimSpace(option) == "" || !slices.Contains(g.Options, option) {
				return Group{}, errors.New("use an exact offered option")
			}
			return g, nil
		}
	}
	return Group{}, errors.New("group is stale or no longer equivalent, inspect decisions groups")
}

type Conflict struct {
	Topic    string    `json:"topic"`
	Previous word.Said `json:"previous"`
	Next     word.Said `json:"next"`
	Reason   string    `json:"reason"`
}

// Conflicts proposes pairs to inspect. A changed answer can be intentional.
// Match only an explicit topic and either opposite polarities or different
// answers to the same question. A quote alone never cancels an action.
func Conflicts(all []word.Said) []Conflict {
	all = slices.Clone(all)
	sort.SliceStable(all, func(i, j int) bool { return all[i].At.Before(all[j].At) })
	last := map[string]word.Said{}
	out := []Conflict{}
	for _, s := range all {
		topic := word.Key(s.About)
		if topic == "" || strings.TrimSpace(s.Words) == "" {
			continue
		}
		key := s.Crew + "\x00" + topic
		prev, ok := last[key]
		last[key] = s
		if !ok || answerKey(prev.Words) == answerKey(s.Words) {
			continue
		}
		why := ""
		switch {
		case polarity(prev.Words)*polarity(s.Words) < 0:
			why = "opposite answers on a recorded topic"
		case prev.Question != "" && word.Key(prev.Question) == word.Key(s.Question):
			why = "different answers to the same question"
		}
		if why != "" {
			out = append(out, Conflict{Topic: s.About, Previous: prev, Next: s, Reason: why})
		}
	}
	return out
}

func answerKey(s string) string { return word.Key(strings.TrimPrefix(strings.TrimSpace(s), "yes: ")) }
func polarity(s string) int {
	first, _, _ := strings.Cut(answerKey(s), " ")
	switch first {
	case "yes", "allow", "approve", "да", "разрешить", "так":
		return 1
	case "no", "deny", "reject", "нет", "запретить", "ні":
		return -1
	}
	return 0
}
