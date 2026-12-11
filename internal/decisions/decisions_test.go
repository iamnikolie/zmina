package decisions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/recovery"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/word"
	"github.com/iamnikolie/zmina/internal/work"
)

func TestDecisionImpactAndFocus(t *testing.T) {
	now := time.Now()
	works := []work.Work{
		{ID: "W-1", State: work.Going, Parents: []string{"W-2", "far/office/W-4"}},
		{ID: "W-2", State: work.Waiting, Parents: []string{"W-1"}},
		{ID: "W-3", State: work.Waiting, Wait: &work.Wait{On: work.OnWork, What: "W-1"}},
		{ID: "W-4", State: work.Going},
		{ID: "W-5", State: work.Done},
	}
	all := []todolist.Item{
		{ID: "A-1", Kind: "decision", Task: "T-1", Blocks: "dev"},
		{ID: "A-2", Kind: "decision", Until: now.Add(-time.Hour)},
		{ID: "A-3", Kind: "decision", Security: true},
		{ID: "A-4", Kind: "decision", Overdue: true},
		{ID: "A-5", Kind: "check", Quiet: true},
		{ID: "A-6", Kind: "decided"},
		{ID: "A-7", Kind: "check", Blocks: "dev"},
		{ID: "A-8", Kind: "decision", Decide: true},
		{ID: "A-9", Kind: "decision"},
	}
	todolist.Rank(all, works, []task.Task{{ID: "T-1", Works: []string{"W-1", "W-5"}}}, "here", "office", now)
	require.Equal(t, []string{"W-1", "W-2", "W-3"}, all[0].Impact.Affected)
	require.Nil(t, all[4].Impact)
	require.Len(t, Queue(all, false), 7)
	short := Queue(all, true)
	require.Len(t, short, 5)
	require.Equal(t, "A-3", short[0].ID)
	require.Equal(t, "A-2", short[1].ID)
	require.Equal(t, "A-1", short[2].ID)
	require.Contains(t, short[2].Impact.Reasons, "blocks dev")
	require.Equal(t, "A-4", short[4].ID)
}

func TestDecisionGroupRejectsDifferentMeaningOrSensitiveActions(t *testing.T) {
	now := time.Now()
	a := asks.Ask{ID: "A-1", State: asks.Open, Kind: asks.Decision, Text: "Pick a month", Work: "W-1", About: "calendar", Class: asks.Look, Options: []string{"April", "May"}, Created: now}
	b := a
	b.ID = "A-2"
	c := &crew.Crew{}
	works := []work.Work{{ID: "W-1", State: work.Going}}
	groups := func(b asks.Ask) []Group { return Groups(c, []asks.Ask{a, b}, works, now) }
	g := groups(b)
	require.Len(t, g, 1)
	_, err := Select(g, g[0].Token, "June")
	require.Error(t, err)
	for _, mutate := range []func(*asks.Ask){
		func(q *asks.Ask) { q.Security = true }, func(q *asks.Ask) { q.Class = asks.Decide }, func(q *asks.Ask) { q.Rule = &asks.Rule{} },
		func(q *asks.Ask) { q.Action = &asks.Action{} }, func(q *asks.Ask) { q.To = "dev" }, func(q *asks.Ask) { q.Blocks = "dev" },
		func(q *asks.Ask) { q.Options = []string{"May", "April"} }, func(q *asks.Ask) { q.Work = "W-2" }, func(q *asks.Ask) { q.Text += " for another person" },
		func(q *asks.Ask) { q.Reason = "Different intent" }, func(q *asks.Ask) { q.Task = "T-1" }, func(q *asks.Ask) { q.Until = now },
		func(q *asks.Ask) { q.Cond = "condition" }, func(q *asks.Ask) { q.Stuck = []string{"W-1"} }, func(q *asks.Ask) { q.State = asks.Yes },
		func(q *asks.Ask) { q.State = "newer-state" }, func(q *asks.Ask) { q.Passed = now }, func(q *asks.Ask) { q.Instead = "do not publish" },
	} {
		q := b
		mutate(&q)
		require.Empty(t, groups(q))
	}
	b.Updated = now.Add(time.Hour)
	_, err = Select(groups(b), g[0].Token, "April")
	require.Error(t, err)
	for _, mutate := range []func(*work.Work){
		func(w *work.Work) { w.Delivery = work.Artifact },
		func(w *work.Work) { w.Acceptance = "new plan" },
		func(w *work.Work) { w.Wait = &work.Wait{On: work.OnOwner} },
		func(w *work.Work) { w.Reopen(now.Add(time.Hour)) },
	} {
		before := works[0]
		token := groups(b)[0].Token
		mutate(&works[0])
		_, err := Select(groups(b), token, "April")
		require.Error(t, err)
		works[0] = before
	}
	works[0].State = "newer-state"
	require.Empty(t, groups(b))
	works[0].State = work.Dropped
	require.Empty(t, groups(b))
}

func TestDecisionVisitDoesNotLoseLateOrRemovedRecords(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	b := &work.Book{Works: []work.Work{{ID: "W-1", Title: "sensitive brief", State: work.Going}}}
	first, err := Changes(dir, b, nil, now, true)
	require.NoError(t, err)
	require.Len(t, first.Changes, 1)
	raw, err := os.ReadFile(filepath.Join(dir, "owner-visit.json"))
	require.NoError(t, err)
	require.NotContains(t, string(raw), "sensitive")
	b.Works[0].Title = "edited"
	b.Tasks = []task.Task{{ID: "T-1", Created: now.Add(-time.Hour)}}
	next, err := Changes(dir, b, nil, now, false)
	require.NoError(t, err)
	require.Len(t, next.Changes, 2)
	require.Equal(t, "added", next.Changes[0].Change)
	require.Equal(t, "changed", next.Changes[1].Change)
	b.Works = nil
	next, err = Changes(dir, b, nil, now, true)
	require.NoError(t, err)
	require.Equal(t, "left view", next.Changes[1].Change)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "owner-visit.json"), []byte(`{"version":99}`), 0o600))
	_, err = Changes(dir, b, nil, now, true)
	require.Error(t, err)
}

func TestDecisionShadowAndChangedWord(t *testing.T) {
	now := time.Now()
	q := asks.Ask{ID: "A-1", Kind: asks.Decision, Text: "Approve?", Rule: &asks.Rule{Mode: asks.RuleShadow, Kind: "approve", Version: 1, Answer: "yes", Facts: []asks.Fact{{Name: "build", Held: true}}}}
	e, err := Explain(&crew.Crew{}, q, now)
	require.NoError(t, err)
	require.Empty(t, e.Rule)
	require.Empty(t, e.Facts)
	q.State = asks.Answered
	e, err = Explain(&crew.Crew{}, q, now)
	require.NoError(t, err)
	require.Contains(t, e.Rule, "approve v1")
	require.Len(t, e.Facts, 1)
	prev := word.Said{About: "release", Words: "yes: April", Question: "When?"}
	latest := word.Said{About: "release", Words: "May", Question: "When?", At: now}
	require.Len(t, Conflicts([]word.Said{latest, prev}), 1)
	latest.Words = "April"
	require.Empty(t, Conflicts([]word.Said{prev, latest}))
	latest.About = "other"
	latest.Words = "no"
	require.Empty(t, Conflicts([]word.Said{prev, latest}))
}

func TestDecisionInterventionsRetainSharedLinksAndRejectUnknownAnswers(t *testing.T) {
	now := time.Now()
	b := &work.Book{Tasks: []task.Task{{ID: "T-1", Works: []string{"W-1", "W-2"}}}}
	for _, id := range []string{"W-1", "W-2"} {
		b.Works = append(b.Works, work.Work{ID: id, State: work.Done, Created: now.Add(-time.Hour), Closed: &work.Closure{At: now}})
	}
	all := []asks.Ask{
		{ID: "A-1", Work: "W-1", ClosedBy: "owner", State: asks.Yes, Updated: now},
		{ID: "A-2", Work: "W-1", ClosedBy: "owner", State: asks.Yes, Updated: now},
		{ID: "A-3", Task: "T-1", ClosedBy: "plugin mobile", State: asks.Answered, Updated: now},
		{ID: "A-4", Work: "W-2", ClosedBy: "role dev", State: asks.Yes, Updated: now},
		{ID: "A-5", Work: "W-2", Kind: asks.Check, Quiet: true, State: asks.Done, ClosedBy: "owner", Updated: now},
		{ID: "A-6", Work: "W-2", State: asks.Yes, ClosedBy: "owner", Updated: now.Add(time.Hour)},
	}
	log := []events.Event{
		{Event: "decision-group", Role: "hand", Detail: "abc A-1 A-2"},
		{Event: "answered", Role: "ui", Task: "T-1", Detail: "T-1 · proceed", TS: now},
		{Event: "answered", Role: "ui", Task: "T-1", Detail: "A-3 · proceed", TS: now},
		{Event: "answered", Role: "dev", Task: "T-1", Detail: "T-1 · proceed", TS: now},
	}
	got := Interventions(b, all, log)
	require.Equal(t, 3, got[0].Count)
	require.Equal(t, 2, got[1].Count)
	require.Equal(t, 2, got[1].Shared)
	require.Equal(t, 1, got[1].Direct)
}

func TestDecisionCommitmentCandidates(t *testing.T) {
	now := time.Now()
	past := now.Add(-time.Hour)
	st := recovery.State{Followups: map[string]recovery.Followup{
		"F-1": {ID: "F-1", Due: past, Text: "publish notes"},
		"F-2": {ID: "F-2", Due: past, Resolved: now},
		"F-3": {ID: "F-3", Due: now.Add(time.Hour), Resolved: now},
	}}
	ts := past.UTC().Format(time.RFC3339)
	tasks := []task.Task{{ID: "T-1", Role: "dev", Note: strings.Join([]string{
		"I will publish notes by " + ts, "I will send a draft by " + ts, "I will schedule a demo by " + ts, "I might decide by " + ts,
	}, "\n")}, {ID: "T-2", Asked: "schedule a demo"}}
	rows, err := Commitments(t.TempDir(), st, tasks, now)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	status := map[string]bool{}
	for _, r := range rows {
		status[r.Status] = true
		if r.Status == "untracked candidate" {
			require.Contains(t, r.Text, "send a draft")
		}
	}
	require.True(t, status["overdue"] && status["resolved late"] && status["untracked candidate"])
}
