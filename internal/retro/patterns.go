package retro

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

type sample struct {
	Evidence
	days map[string]bool
	seen map[string]bool
}

type groups map[string]*sample

func (g groups) add(key, kind, role, id, action string, when time.Time, red bool) {
	s := g[key]
	if s == nil {
		s = &sample{Evidence: Evidence{Kind: kind, Role: role, Suggestion: action}, days: map[string]bool{}, seen: map[string]bool{}}
		g[key] = s
	}
	day := when.UTC().Format(time.DateOnly)
	identity := id
	if identity == "" {
		identity = day
	}
	if s.seen[identity] {
		return
	}
	s.seen[identity] = true
	s.days[day] = true
	if id != "" && len(s.Examples) < 5 {
		s.Examples = append(s.Examples, id)
	}
	s.Count++
	if red {
		s.Reworked++
	}
	s.Days = len(s.days)
}

func (g groups) rows(minimum int) []Evidence {
	var out []Evidence
	for _, s := range g {
		if s.Count >= minimum {
			slices.Sort(s.Examples)
			out = append(out, s.Evidence)
		}
	}
	slices.SortFunc(out, func(a, b Evidence) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Role, b.Role), slices.Compare(a.Examples, b.Examples))
	})
	return out
}

func placeholder(text string) bool {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "", "todo", "tbd", "?", "...", "…", "fixme", "n/a":
		return true
	}
	return false
}

func missingCriteria(t task.Task, in Input) bool {
	if t.Check != nil && !t.Check.Off() || t.Closed != nil && t.Closed.Check != nil || t.Check == nil && in.DefaultCheck && t.Worktree != "" {
		return false
	}
	for _, line := range t.Criteria {
		if !placeholder(line) {
			return false
		}
	}
	// The named work may supply the criterion. A remote or missing work is
	// insufficient evidence of an omission, so do not mark it as a defect.
	for _, name := range t.Works {
		r, err := work.ParseRef(name)
		if err != nil || r.Crew != "" {
			return false
		}
		i := slices.IndexFunc(in.Works, func(w work.Work) bool { return w.ID == r.ID })
		if i < 0 || !placeholder(in.Works[i].DoneWhen) {
			return false
		}
	}
	return true
}

func procedureKey(t task.Task) string {
	// This local grouping key is never printed. Preserve case, numbers, arguments
	// and command options. A procedure has to repeat with the same contract.
	raw, _ := json.Marshal([]any{t.Role, t.Repo, t.Project, strings.TrimSpace(t.Asked), t.Criteria})
	sum := sha256.Sum256(raw)
	return string(sum[:])
}

func (c *Crew) patterns(in Input, first time.Time) map[string]bool {
	briefs, policies, procedures := groups{}, groups{}, groups{}
	rework := map[string]bool{}
	for _, event := range in.Events {
		if !c.Window.includes(event.TS) {
			continue
		}
		id := event.Task
		if !task.ValidID(id) {
			id = ""
		}
		signal, _ := learn.Classify(event)
		if id != "" && (signal == "task-reopened" || signal == "after-merge-failed" || signal == "loop-gate") {
			rework[id] = true
		}
		if event.Role == "" {
			continue
		}
		var action string
		name := event.Event
		switch name {
		case "ask-over-budget":
			action = "Review the question limit and combine repeated requests"
		case "lesson-reject":
			action = "Review lesson redaction before filing"
		case "lesson-relapse":
			lesson, _, ok := strings.Cut(event.Detail, " ")
			if !ok || !strings.HasPrefix(lesson, "LS-") || !task.ValidID("T-"+strings.TrimPrefix(lesson, "LS-")) {
				continue
			}
			name += " " + lesson
			action = "Inspect the repeated rule with lesson show"
		default:
			continue
		}
		policies.add(event.Role+"\x00"+name, name, event.Role, id, action, event.TS, false)
	}
	reviews := coord.ReviewsOf(in.Tasks)
	accepted := map[string]string{}
	pending := map[string]bool{}
	for _, t := range in.Tasks {
		if t.Review != nil {
			if t.State == task.Done && t.Review.Passes() && t.Closed != nil && t.Closed.At.Before(c.Window.End) {
				accepted[t.ID] = t.Review.Of
			} else if t.State.Active() || t.Review.Verify != nil && t.Review.Verify.Outcome == "" {
				pending[t.Review.Of] = true
			}
		}
		if t.Review != nil && t.Review.Verdict == task.VerdictReject && (t.Review.Verify == nil || t.Review.Verify.Outcome != "") && !t.Review.Passes() && t.Closed != nil && c.Window.includes(t.Closed.At) {
			rework[t.Review.Of] = true
		}
	}
	failed := map[string]bool{}
	checks := map[string]string{}
	var total, red int
	for _, t := range in.Tasks {
		if t.Review != nil || t.Verify != nil || t.Scout != nil || len(t.Sweep) > 0 || t.AfterMergeOf != "" {
			continue
		}
		if c.Window.includes(t.Created) {
			total++
			if rework[t.ID] {
				red++
			}
			if placeholder(t.Asked) {
				briefs.add("request", "empty or placeholder request", "", t.ID, "Write the requested change explicitly", t.Created, rework[t.ID])
			}
			if missingCriteria(t, in) {
				briefs.add("criteria", "no recorded acceptance criterion or check", "", t.ID, "Record the observable acceptance criterion", t.Created, rework[t.ID])
			}
			if len(t.Criteria) > 0 && slices.ContainsFunc(t.Criteria, placeholder) {
				briefs.add("placeholder", "placeholder criterion", "", t.ID, "Replace the placeholder with a concrete check", t.Created, rework[t.ID])
			}
		}
		if placeholder(t.Asked) {
			continue
		}
		key := procedureKey(t)
		if rework[t.ID] || t.Closed == nil && c.Window.includes(t.Created) {
			failed[key] = true
		}
		if t.Closed == nil || !c.Window.includes(t.Closed.At) {
			continue
		}
		check := t.Closed.Check
		conclusive := check != nil && check.Kind == "" && check.Passed() && strings.TrimSpace(check.Run) != ""
		reviewed := reviews.Cleared(t) && !pending[t.ID] && (t.Closed.Review == nil || accepted[t.Closed.Review.Task] == t.ID)
		if t.Created.Before(first) || t.Closed.At.Before(first) || t.Closed.Unchecked != nil || !conclusive || !reviewed || rework[t.ID] {
			failed[key] = true
			continue
		}
		if old, ok := checks[key]; ok && old != check.Run {
			failed[key] = true
			continue
		}
		checks[key] = check.Run
		procedures.add(key, "same request and passing check", t.Role, t.ID, "Compare inputs and side effects before proposing a script", t.Closed.At, false)
	}
	for _, s := range briefs {
		s.Other = total - s.Count
		s.OtherReworked = red - s.Reworked
	}
	for _, w := range in.Works {
		if !c.Window.includes(w.Created) {
			continue
		}
		if placeholder(w.DoneWhen) {
			briefs.add("work", "work has no concrete done condition", "", w.ID, "Name a check for the outcome", w.Created, false)
		}
	}
	for key, s := range procedures {
		if failed[key] || s.Days < 2 {
			delete(procedures, key)
		}
	}
	c.Briefs = briefs.rows(2)
	c.Policies = policies.rows(2)
	c.Procedures = procedures.rows(3)
	return rework
}
