package retro

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/stretchr/testify/require"
)

func day(n int) time.Time { return time.Date(2026, 11, n, 0, 0, 0, 0, time.UTC) }
func lastWeeks(t *testing.T) Window {
	t.Helper()
	w, err := Weeks(day(16), "", 2)
	require.NoError(t, err)
	require.Equal(t, Window{day(2), day(16)}, w)
	return w
}
func observe(t *testing.T, in Input) Crew {
	t.Helper()
	return Analyze("alpha/web", "abc", lastWeeks(t), day(16), in)
}

func TestRetroBriefsCountControlAndLinkedReworkOnly(t *testing.T) {
	in := Input{
		Tasks: []task.Task{
			{ID: "T-1", Created: day(2), Asked: "TODO", Criteria: []string{"?"}},
			{ID: "T-2", Created: day(3), Asked: "?", Criteria: []string{"TBD"}},
			{ID: "T-3", Created: day(4), Asked: "private request", Works: []string{"W-1"}},
			{ID: "T-4", Created: day(4), Asked: "private request", Works: []string{"ops/W-1"}},
			{ID: "T-5", Created: day(4), Asked: "private request", Check: &donecheck.Spec{Run: "private check"}},
			{ID: "T-6", Created: day(6), Review: &task.Review{Of: "T-1", Verdict: task.VerdictReject}, Closed: &task.Closure{At: day(7)}},
			{ID: "T-7", Created: day(6), Review: &task.Review{Of: "T-2", Verdict: task.VerdictReject, Verify: &task.ReviewVerify{Outcome: task.VerifyPass}}, Closed: &task.Closure{At: day(7)}},
			{ID: "T-8", Created: day(16), Asked: "?"},
		},
		Works: []work.Work{{ID: "W-1", DoneWhen: "private condition"}, {ID: "W-2", Created: day(8)}, {ID: "W-3", Created: day(9), DoneWhen: "TBD"}},
		Events: []events.Event{
			{TS: day(1), Event: "up"},
			{TS: day(7), Event: "task-reopened", Task: "T-1", Detail: "done -> active"},
			{TS: day(8), Event: "task-reopened", Task: "T-2", Detail: "dropped -> active"},
			{TS: day(9), Event: "loop-gate", Task: "T-5"},
		},
	}
	c := observe(t, in)
	require.Len(t, c.Briefs, 4)
	for _, e := range c.Briefs {
		require.Equal(t, 2, e.Count)
		if strings.HasPrefix(e.Kind, "work ") {
			require.Equal(t, []string{"W-2", "W-3"}, e.Examples)
			continue
		}
		require.Equal(t, []string{"T-1", "T-2"}, e.Examples)
		require.Equal(t, 1, e.Reworked)
		require.Equal(t, 3, e.Other)
		require.Equal(t, 1, e.OtherReworked)
	}
	require.Empty(t, c.Problems)
	require.Equal(t, 1, c.Weeks[0].Signals["task-reopened"])
	raw, err := json.Marshal(c)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private")
}

func TestRetroPolicyObservationsAreDistinctAndRuleSpecific(t *testing.T) {
	in := Input{Events: []events.Event{
		{TS: day(3), Role: "dev", Event: "ask-over-budget", Task: "T-1", Detail: "private"},
		{TS: day(4), Role: "dev", Event: "ask-over-budget", Task: "T-1"},
		{TS: day(5), Role: "ops", Event: "ask-over-budget", Task: "T-2"},
		{TS: day(3), Role: "dev", Event: "lesson-relapse", Task: "T-1", Detail: "LS-1 again as LS-4"},
		{TS: day(4), Role: "dev", Event: "lesson-relapse", Task: "T-2", Detail: "LS-2 again as LS-5"},
		{TS: day(4), Role: "dev", Event: "lesson-reject"},
		{TS: day(4), Role: "dev", Event: "lesson-reject"},
		{TS: day(16), Role: "dev", Event: "lesson-reject"},
	}}
	require.Empty(t, observe(t, in).Policies)
	in.Events = append(in.Events,
		events.Event{TS: day(6), Role: "dev", Event: "ask-over-budget", Task: "T-2"},
		events.Event{TS: day(6), Role: "dev", Event: "lesson-relapse", Task: "T-3", Detail: "LS-1 again as LS-6"},
		events.Event{TS: day(6), Role: "dev", Event: "lesson-reject"})
	c := observe(t, in)
	require.Len(t, c.Policies, 3)
	for _, e := range c.Policies {
		require.Equal(t, "dev", e.Role)
		require.Equal(t, 2, e.Count)
		require.Equal(t, 2, e.Days)
	}
	require.Equal(t, "lesson-relapse LS-1", c.Policies[2].Kind)
	require.NotEmpty(t, c.Problems)
}

func TestRetroProceduresNeedStablePassingEvidence(t *testing.T) {
	makeInput := func() Input {
		in := Input{Events: []events.Event{{TS: day(1)}}}
		for i := 1; i <= 3; i++ {
			in.Tasks = append(in.Tasks, task.Task{ID: fmt.Sprintf("T-%d", i), Role: "dev", Repo: "private/project", Created: day(2), Asked: "private text",
				State: task.Done, Closed: &task.Closure{At: day(i + 3), Check: &donecheck.Result{Run: "private command"}}})
		}
		return in
	}
	c := observe(t, makeInput())
	require.Len(t, c.Procedures, 1)
	require.Equal(t, 3, c.Procedures[0].Days)
	raw, err := json.Marshal(c)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private")
	for name, change := range map[string]func(*Input){
		"one day": func(in *Input) {
			for _, t := range in.Tasks {
				t.Closed.At = day(4)
			}
		},
		"role":           func(in *Input) { in.Tasks[0].Role = "ops" },
		"criteria":       func(in *Input) { in.Tasks[0].Criteria = []string{"extra"} },
		"command":        func(in *Input) { in.Tasks[0].Closed.Check.Run += " --other" },
		"nothing":        func(in *Input) { in.Tasks[0].Closed.Check.Kind = donecheck.KindNothing },
		"bypassed":       func(in *Input) { in.Tasks[0].Closed.Unchecked = &task.Unchecked{} },
		"truncated log":  func(in *Input) { in.Events = nil },
		"fourth missing": func(in *Input) { x := in.Tasks[0]; x.ID = "T-4"; x.Closed = nil; in.Tasks = append(in.Tasks, x) },
		"fourth failed": func(in *Input) {
			x := in.Tasks[0]
			x.ID = "T-4"
			x.Closed = &task.Closure{At: day(6), Check: &donecheck.Result{Run: "private command", Exit: 1}}
			in.Tasks = append(in.Tasks, x)
		},
		"wrong head": func(in *Input) {
			in.Tasks[0].Closed.Review = &task.ReviewDue{Task: "T-4", Round: 1, Head: "new"}
			in.Tasks = append(in.Tasks, task.Task{ID: "T-4", State: task.Done,
				Closed: &task.Closure{At: day(7), State: task.Done},
				Review: &task.Review{Of: "T-1", Round: 1, Head: "old", Verdict: task.VerdictAccept}})
		},
		"unknown review": func(in *Input) { in.Tasks[0].Closed.Review = &task.ReviewDue{Task: "T-9"} },
		"open review":    func(in *Input) { in.Tasks = append(in.Tasks, task.Task{ID: "T-8", Review: &task.Review{Of: "T-1"}}) },
		"rework": func(in *Input) {
			in.Events = append(in.Events, events.Event{TS: day(8), Event: "loop-gate", Task: "T-1"})
		},
	} {
		t.Run(name, func(t *testing.T) { in := makeInput(); change(&in); require.Empty(t, observe(t, in).Procedures) })
	}
}

func TestRetroAgingBacklogAndActivityRemainSeparate(t *testing.T) {
	in := Input{
		Asks: []asks.Ask{
			{ID: "A-1", Task: "T-1", Created: day(2), Kind: asks.Decision},
			{ID: "A-2", Created: day(2), Kind: asks.Decision, State: asks.Done, Updated: day(9)},
			{ID: "A-3", Created: day(2), Kind: asks.Decision, Class: asks.Look},
			{ID: "A-4", Created: day(2), Kind: asks.Decision, To: "dev"},
			{ID: "A-5", Created: day(14), Kind: asks.Decision, Until: day(15)},
			{ID: "A-6", Created: day(15), Kind: asks.Decision},
		},
		Later: []later.Item{
			{ID: "L-1", Key: "review-minors:private", Text: "private\n- T-1 other\n- T-1 another\n- T-2 here", Created: day(3)},
			{ID: "L-2", Key: "review-minors:other", Created: day(9), State: later.Done, Updated: day(12)},
			{ID: "L-3", Key: "personal", Created: day(4)},
			{ID: "L-4", Key: "review-minors:new", Created: day(12)},
		},
		Works: []work.Work{{ID: "W-1"}, {ID: "W-2", State: work.Done, Closed: &work.Closure{At: day(10)}}},
		Events: []events.Event{{TS: day(1)}, {TS: day(4), Event: "loop-gate", Task: "T-1"},
			{TS: day(4), Event: "review-minors", Task: "T-10", Detail: "2 minor findings of T-1 parked in L-1 (repo)"},
			{TS: day(4), Event: "review-minors", Task: "T-10", Detail: "2 minor findings of T-1 parked in L-1 (repo)"},
			{TS: day(5), Event: "review-minors", Task: "T-6", Detail: "2 minor findings not parked"},
			{TS: day(9), Event: "review-minors", Task: "T-12", Detail: "1 minor finding of T-2 parked in L-4 (repo)"}},
		Entries: []coord.Entry{{Action: "accept", At: day(10)}, {Action: "sign", At: day(8)}},
	}
	c := observe(t, in)
	require.Equal(t, []string{"W-1"}, c.Commitments)
	require.Equal(t, []string{"A-1", "A-5", "A-6"}, c.OpenDecisions)
	require.Len(t, c.Debt, 4)
	require.Equal(t, Debt{ID: "L-1", Kind: "deferred findings", Since: day(3), Count: 3, Rework: []string{"T-1"}, Decisions: []string{"A-1"}}, c.Debt[0])
	require.Equal(t, 2, c.Weeks[0].Findings)
	require.Equal(t, 1, c.Weeks[1].Findings)
	require.Equal(t, []string{"W-2"}, c.Finished)
	require.Equal(t, 2, c.Weeks[0].Decisions)
	require.Equal(t, 0, c.Weeks[0].Overdue)
	require.Equal(t, 3, c.Weeks[1].Decisions)
	require.Equal(t, 2, c.Weeks[1].Overdue)
	require.Equal(t, 1, c.Weeks[0].Technical)
	require.Equal(t, 2, c.Weeks[1].Technical)
	require.Equal(t, 1, c.Weeks[1].Accepted)
	require.Equal(t, 1, c.Weeks[1].Delivered)
}

func TestRetroWindowsPeerValidationAndArchive(t *testing.T) {
	for _, last := range []string{"2026-11-16", "2026-11-03", "bad"} {
		_, err := Weeks(day(16), last, 2)
		require.Error(t, err)
	}
	_, err := Weeks(day(16), "", 17)
	require.Error(t, err)
	w := lastWeeks(t)
	c := observe(t, Input{})
	require.NoError(t, c.Validate(c.Place, c.Probe, w, day(16)))
	require.Error(t, c.Validate(c.Place, "stale", w, day(16)))
	require.Error(t, c.Validate("alpha/other", c.Probe, w, day(16)))
	require.Error(t, c.Validate(c.Place, c.Probe, w, day(16).Add(3*time.Minute)))
	r := Collect("acme", w, day(16), []Crew{c}, nil)
	dir := t.TempDir()
	require.NoError(t, Archive(dir, r))
	ok, err := Existing(dir, "acme", w)
	require.NoError(t, err)
	require.True(t, ok)
	require.Error(t, Archive(dir, r))
	path, err := ArchivePath(dir, "acme", w)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte("{"), 0o600))
	_, err = Existing(dir, "acme", w)
	require.Error(t, err)
	_, err = ArchivePath(dir, "../escape", w)
	require.Error(t, err)
	link := filepath.Join(dir, "retro", "other")
	require.NoError(t, os.Symlink(t.TempDir(), link))
	_, err = ArchivePath(dir, "other", w)
	require.Error(t, err)
}

func TestRetroAgesExplicitDecisionsAndSecurityChecks(t *testing.T) {
	c := observe(t, Input{Asks: []asks.Ask{
		{ID: "A-1", Created: day(2), Kind: asks.Check, Class: asks.Decide},
		{ID: "A-2", Created: day(2), Kind: asks.Check, Class: asks.Look, Security: true},
		{ID: "A-3", Created: day(2), Kind: asks.Decided, Class: asks.Decide},
		{ID: "A-4", Created: day(2), Kind: asks.Check, Class: asks.Decide, To: "writer"},
		{ID: "A-5", Created: day(2), Kind: asks.Check, Class: asks.Look, Quiet: true},
	}})
	require.Equal(t, []string{"A-1", "A-2"}, c.OpenDecisions)
	require.Equal(t, 2, c.Weeks[1].Decisions)
	require.Equal(t, 2, c.Weeks[1].Overdue)
	require.Len(t, c.Debt, 2)
}
