package board

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/work"
)

func TestDiagnoseCurrentScope(t *testing.T) {
	s := Snapshot{
		Now: time.Unix(100000, 0),
		Crews: []CrewView{
			{Key: "alpha", Name: "alpha", Org: "old", OwnerLang: "en"},
			{Key: "east/alpha", Name: "alpha", Remote: true, Stale: true},
			{Key: "beta", Name: "beta", Org: "other"},
			{Key: "gamma", Name: "gamma", Org: "acme", Error: "private failure"},
			{Key: "delta", Name: "delta", Org: "acme", Retired: true},
		},
		Work: []Work{
			{Crew: "alpha", ID: "T-1", Title: "Check release", Why: "private why", Note: "private note"},
			{Crew: "east/alpha", ID: "T-1", Title: "private stale", Lane: "you"},
			{Crew: "beta", ID: "T-1", Title: "private other", Lane: "you"},
			{Crew: "gamma", ID: "T-1", Title: "private unreadable"},
			{Crew: "delta", ID: "T-1", Title: "private retired"},
		},
	}
	orgs := []MapOrg{{Name: "acme", Crews: []string{"alpha"}}}
	d := Diagnose(s, orgs, "acme", "", "")
	require.Len(t, d.Facts, 3)
	assert.Equal(t, "en", d.OwnerLang)
	assert.True(t, d.Partial)
	assert.Contains(t, d.Summary, "0 requests")
	assert.Contains(t, d.Summary, "1 queued")
	p := d.Prompt(AskIn{}, "en")
	assert.Contains(t, p, "Check release")
	assert.NotContains(t, p, "private")
	for _, key := range []string{"east/alpha/T-1", "beta/T-1", "missing"} {
		bad := Diagnose(s, orgs, "acme", key, "why")
		assert.Empty(t, bad.Facts)
		assert.True(t, bad.Partial)
		assert.NotContains(t, bad.Summary, "Check release")
	}
	assert.Empty(t, Diagnose(s, orgs, "absent", "", "").Facts)
}

func TestDiagnoseFoldedWaitDoesNotCrossScope(t *testing.T) {
	s := Snapshot{
		Crews: []CrewView{{Key: "alpha", Name: "alpha", Org: "acme"}, {Key: "east/beta", Name: "beta", Org: "other"}},
		Works: []WorkItem{
			{Crew: "alpha", Work: work.Work{ID: "W-1", Title: "Release"}, Status: work.Status{State: work.Going}},
			{Crew: "east/beta", Work: work.Work{ID: "W-2", Title: "Prepare", Parents: []string{"alpha/W-1"}},
				Status: work.Status{State: work.Waiting, WaitsOn: work.OnOwner, Asked: "private question"}},
		},
		Todo: []todolist.Item{{Crew: "east/beta", ID: "A-1", Work: "W-2", Kind: "decision", Holds: true}},
	}
	for _, org := range []string{"acme", ""} {
		s.Crews[1].Stale = org == ""
		d := Diagnose(s, nil, org, "alpha/W-1", "")
		require.NotEmpty(t, d.Facts)
		assert.Equal(t, BoardQueue, d.Facts[0].Kind)
		assert.Contains(t, d.Summary, "0 requests")
	}
	s.Crews[1].Stale = false
	d := Diagnose(s, nil, "", "", "")
	require.Len(t, d.Facts, 1)
	assert.Equal(t, "alpha/W-1", d.Facts[0].Card)
	assert.Contains(t, d.Facts[0].Detail, "waiting for your answer")
	assert.NotContains(t, d.Prompt(AskIn{}, "en"), "private")
	assert.Empty(t, Diagnose(s, nil, "other", "east/beta/W-2", "").Facts)
}

func TestDiagnoseSignals(t *testing.T) {
	now := time.Unix(100000, 0)
	s := Snapshot{
		Now: now,
		Crews: []CrewView{
			{Key: "alpha", Name: "alpha", Silent: true, Roles: []Role{
				{View: shift.View{Role: "dev", State: shift.PresenceUp, Status: "busy", Since: now.Add(-3 * time.Hour), Failed: 3, Attention: 2, TurnError: "private turn", Now: "private screen"}, Stuck: true},
				{View: shift.View{Role: "writer", State: shift.PresenceUp, TurnErrorKind: "account", Problem: "private problem"}},
				{View: shift.View{Role: "reader", State: shift.PresenceUp, TurnErrorKind: "limit", TurnErrorHeldUntil: now.Add(time.Hour)}},
				{View: shift.View{Role: "parked", PlanHeld: "private plan", PlanHeldUntil: now.Add(time.Hour), Inbox: 1}},
				{View: shift.View{Role: "hidden", Away: true, Broken: true}},
				{View: shift.View{Role: "review", State: shift.PresenceUp, Status: "waiting", Dialog: &shift.Dialog{Question: "private dialog"}}},
			}},
			{Key: "reserve", Name: "reserve", Spare: true, Silent: true},
			{Key: "stop", Name: "stop", Stopped: now, Roles: []Role{{View: shift.View{Role: "ops", Failed: 1, Broken: true}}}},
		},
		Nodes:  []Node{{Name: "east", State: "offline", Error: "private connection"}},
		Alarms: []Alarm{{Crew: "alpha", Undelivered: "private message"}},
	}
	d := Diagnose(s, nil, "", "", "")
	require.NotEmpty(t, d.Facts)
	assert.Equal(t, "uncertain", d.Facts[0].Kind)
	kinds := map[string]int{}
	for _, f := range d.Facts {
		kinds[f.Kind]++
	}
	assert.Equal(t, map[string]int{"uncertain": 1, "failed": 2, "silent": 1, "peer": 1, "limit": 1, "account": 1,
		"role": 1, "long": 1, "pace": 1, "inbox": 1, "reminder": 1, "screen": 1}, kinds)
	p := d.Prompt(AskIn{}, "en")
	assert.NotContains(t, p, "private")
	assert.Contains(t, p, "Busy for 3h")
	assert.Contains(t, p, "1 failed message.")
	assert.Contains(t, p, now.Add(time.Hour).Format(time.RFC3339))
	assert.Contains(t, p, "east")
}

func TestDiagnoseWaitReasons(t *testing.T) {
	for _, test := range []struct {
		st       work.Status
		answered bool
		want     string
	}{
		{work.Status{State: work.Waiting, WaitsOn: "delivery"}, false, "evidence is missing"},
		{work.Status{State: work.Waiting, WaitsOn: "ledger"}, false, "Incomplete records"},
		{work.Status{State: work.Waiting, WaitsOn: work.OnOwner, Asked: "private"}, true, "Already answered"},
		{work.Status{Ready: true}, false, "Ready to close"},
		{work.Status{Idle: true}, false, "No active step"},
		{work.Status{State: work.Dropped}, false, "Closed today"},
	} {
		s := Snapshot{Crews: []CrewView{{Key: "alpha"}}, Works: []WorkItem{{Crew: "alpha", Work: work.Work{ID: "W-1"}, Status: test.st, AnsweredWait: test.answered}}}
		d := Diagnose(s, nil, "", "", "")
		require.Len(t, d.Facts, 1)
		assert.Contains(t, d.Facts[0].Detail, test.want)
		assert.NotContains(t, d.Facts[0].Detail, "private")
	}
}

func TestDiagnoseCountsRankAndCitations(t *testing.T) {
	s := Snapshot{Crews: []CrewView{{Key: "alpha", Name: "alpha"}}, Todo: []todolist.Item{
		{Crew: "alpha", ID: "A-1", Kind: "check", Quiet: true, Text: "private receipt"},
		{Crew: "alpha", ID: "A-2", Kind: "check", Text: "private check"},
		{Crew: "alpha", ID: "A-3", Kind: "decision", Impact: &todolist.Impact{Score: 10}},
		{Crew: "alpha", ID: "A-4", Kind: "decision", Impact: &todolist.Impact{Score: 50, Affected: []string{"W-1"}}},
	}}
	d := Diagnose(s, nil, "", "", "")
	require.Len(t, d.Facts, 4)
	assert.Contains(t, d.Summary, "2 requests for you · 1 check")
	assert.Equal(t, "alpha/A-4", d.Facts[0].Card)
	assert.Contains(t, d.Facts[0].Detail, "1 linked item")
	assert.NotContains(t, d.Prompt(AskIn{}, "en"), "private")
	for n := 60; n >= 1; n-- {
		s.Work = append(s.Work, Work{Crew: "alpha", ID: fmt.Sprintf("T-%d", n), Title: strings.Repeat("x", 1000)})
	}
	d = Diagnose(s, nil, "", "alpha/T-2", "T-1?")
	require.Len(t, d.Facts, maxFacts)
	assert.True(t, d.Truncated)
	assert.Equal(t, "alpha/T-2", d.Facts[0].Card)
	assert.Equal(t, "alpha/T-1", d.Facts[1].Card)
	assert.Contains(t, d.Summary, "60 queued")
	assert.Len(t, d.Answer(nil).Facts, 4)
	out := d.Answer(&AskAnswer{Reply: "Details", Evidence: []int{-1, 1000, 2, 2, 1}})
	assert.Equal(t, "model", out.Source)
	assert.True(t, out.Partial)
	assert.Equal(t, []Fact{d.Facts[1], d.Facts[0]}, out.Facts)
	assert.Equal(t, "fallback", d.Answer(&AskAnswer{Reply: "Bad", Evidence: []int{0}}).Source)
}

func TestDiagnoseBlockingCheckAndNamedRole(t *testing.T) {
	s := Snapshot{Crews: []CrewView{{Key: "alpha", Name: "alpha", Roles: []Role{
		{View: shift.View{Role: "dev", State: shift.PresenceUp, Status: "idle"}},
		{View: shift.View{Role: "review", State: shift.PresenceDown}},
	}}}, Todo: []todolist.Item{{Crew: "alpha", ID: "A-1", Kind: "check", Blocks: "dev", Holds: true}}}
	d := Diagnose(s, nil, "", "", "")
	require.Len(t, d.Facts, 3)
	assert.Equal(t, "check", d.Facts[0].Kind)
	assert.Contains(t, d.Facts[0].Detail, "holds up dev")
	assert.Contains(t, d.Facts[0].Detail, "waiting for your review")
	assert.Equal(t, "idle", Diagnose(s, nil, "", "", "Is dev working?").Facts[0].Kind)
	assert.Equal(t, "off", Diagnose(s, nil, "", "", "Is review running?").Facts[0].Kind)
}

func TestDiagnoseNightCoverage(t *testing.T) {
	s := Snapshot{Crews: []CrewView{{Key: "alpha", Org: "acme"}, {Key: "beta", Org: "other", Stale: true}}}
	read := func(org string) Readiness { return Diagnose(s, nil, org, "", "").Answer(nil).Night }
	assert.Equal(t, Readiness{Crews: 1}, read("acme"))
	assert.True(t, read("").Incomplete)
	assert.True(t, read("missing").Incomplete)
	s.Work = []Work{{Crew: "alpha", ID: "T-1", Title: "Waiting"}}
	assert.Zero(t, Diagnose(s, nil, "acme", "alpha/T-1", "T-1").Night.Signals)
	for i := range maxFacts + 4 {
		s.Todo = append(s.Todo, todolist.Item{Crew: "alpha", ID: fmt.Sprintf("A-%d", i+1), Kind: "check"})
	}
	d := Diagnose(s, nil, "acme", "", "")
	assert.True(t, d.Truncated)
	assert.Equal(t, Readiness{Crews: 1, Signals: maxFacts + 4}, d.Answer(nil).Night)
	for _, f := range d.Answer(nil).Facts {
		assert.True(t, f.Review)
	}
}
