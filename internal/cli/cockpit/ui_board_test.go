package cockpit

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/work"
)

func TestBoardPutsEveryPieceOfWorkInItsColumn(t *testing.T) {
	now := time.Now()
	role := func(name, status string, o *registry.Opening) board.Role {
		return board.Role{View: shift.View{Role: name, State: "up", Status: status, Since: now.Add(-time.Minute), Opened: o}}
	}

	s := board.Snapshot{Now: now, Crews: []board.CrewView{
		{Key: "office", Name: "office", Roles: []board.Role{
			role("dev", "busy", nil),
			role("analyst", "idle", nil),
			role("writer", "busy", &registry.Opening{Trigger: registry.TriggerOwner, Head: "how is the report?"}),
		}, Done: []board.Done{{ID: "T-1", Title: "the old one", Role: "dev", At: now.Add(-time.Hour)}}},
		{Key: "gone", Name: "gone", Retired: true},
	},
		Work: []board.Work{
			{Crew: "office", ID: "T-2", Title: "the build", Role: "dev", Lane: "go", Updated: now},
			{Crew: "office", ID: "T-3", Title: "the report", Role: "analyst", Lane: "go", Updated: now},
			{Crew: "office", ID: "T-4", Title: "the sign-off", Role: "analyst", Lane: "you", Updated: now},
			{Crew: "office", ID: "T-6", Title: "the vendor", Role: "analyst", Lane: "others", On: "alex", Updated: now},
			{Crew: "gone", ID: "T-8", Title: "retired", Role: "dev", Lane: "go"},
		},
		Todo: []todolist.Item{
			{Crew: "office", ID: "A-1", Kind: "check", Title: "a look", Created: now.Add(-time.Hour)},
			{Crew: "office", ID: "A-2", Kind: "decision", Title: "a decision", Decide: true, Created: now.Add(-2 * time.Hour)},
			{Crew: "office", ID: "A-3", Kind: "decision", Title: "about a task", Task: "T-4"},
			{Crew: "office", ID: "A-4", Kind: "decided", Title: "done by the role"},
		},
	}

	b := board.BoardOf(s, []board.MapOrg{{Name: "acme", Crews: []string{"office"}}})
	assert.Equal(t, []string{"acme"}, b.Orgs)

	col := map[string]board.Card{}
	var you []string

	for _, c := range b.Cards {
		col[c.Key] = c
		if c.Column == board.BoardYou {
			you = append(you, c.Key)
		}
	}

	assert.Equal(t, board.BoardWork, col["office/T-2"].Column, "a role at work on its task")
	assert.Equal(t, board.BoardQueue, col["office/T-3"].Column, "its role is idle: the task waits")
	assert.Equal(t, board.BoardQueue, col["office/T-6"].Column)
	assert.Equal(t, "alex", col["office/T-6"].On, "a queued task says who it waits on")
	assert.Equal(t, board.BoardDone, col["office/T-1"].Column)
	assert.Equal(t, "acme", col["office/T-2"].Org)

	talk := col["office/@writer"]
	assert.Equal(t, "talk", talk.Kind, "a role at work on no task is a talk")
	assert.Equal(t, board.BoardWork, talk.Column)
	assert.Equal(t, "owner", talk.From)

	assert.Equal(t, []string{"office/T-4", "office/A-2", "office/A-1"}, you,
		"what holds a role first, then the decisions, then the looks; an ask about a task is that task's card")

	_, retired := col["gone/T-8"]
	assert.False(t, retired, "a retired crew's work is not on the board")
	require.Len(t, b.Cards, 8)

	assert.Equal(t, []string{"dev"}, col["office/T-2"].Roles, "a task at work says its role")
	assert.Equal(t, "turn", col["office/T-3"].Waits, "nothing holds it: it waits its turn")
	assert.Equal(t, "role", col["office/T-6"].Waits, "a person's name is a role or person")

	busy := map[string]board.Busy{}
	for _, r := range b.Busy {
		busy[r.Role] = r
	}

	require.Len(t, b.Busy, 2, "the idle analyst is not busy")

	state := map[string]string{}
	for _, st := range b.Seats {
		state[st.Role] = st.State
	}

	assert.Equal(t, map[string]string{"dev": "work", "analyst": "idle", "writer": "work"}, state)
	assert.Equal(t, "T-2", busy["dev"].ID)
	assert.Equal(t, "office/T-2", busy["dev"].Card)
	assert.Equal(t, "how is the report?", busy["writer"].Title)
	assert.Equal(t, "office/@writer", busy["writer"].Card)
}

// A work's card names the roles at work on its steps and its parts' steps, and a busy role opens that card; a queued
// work says why it waits in one word.
func TestBoardSaysWhoIsAtAWork(t *testing.T) {
	now := time.Now()
	s := board.Snapshot{Now: now, Crews: []board.CrewView{{Key: "office", Name: "office", Roles: []board.Role{
		{View: shift.View{Role: "dev", State: "up", Status: "busy", Since: now}},
		{View: shift.View{Role: "dev#2", State: "up", Status: "shell", Since: now}},
	}}},
		Works: []board.WorkItem{
			{Crew: "office", Work: work.Work{ID: "W-1", Title: "A release"}, Status: work.Status{State: work.Going}, Steps: []string{"T-1"}},
			{Crew: "office", Work: work.Work{ID: "W-2", Title: "A part", Parents: []string{"W-1"}}, Status: work.Status{State: work.Going},
				Steps: []string{"T-2"}},
			{Crew: "office", Work: work.Work{ID: "W-3", Title: "Parked"}, Status: work.Status{State: work.Waiting, WaitsOn: "later",
				WaitsWhat: "L-1"}},
			{Crew: "office", Work: work.Work{ID: "W-4", Title: "Waits on a role"}, Status: work.Status{State: work.Waiting,
				WaitsOn: "alex"}},
		},
		Work: []board.Work{
			{Crew: "office", ID: "T-1", Title: "build", Role: "dev", Lane: "go", Updated: now},
			{Crew: "office", ID: "T-2", Title: "docs", Role: "dev#2", Lane: "go", Updated: now},
		},
	}

	b := board.BoardOf(s, nil)

	col := map[string]board.Card{}
	for _, c := range b.Cards {
		col[c.Key] = c
	}

	assert.Equal(t, board.BoardWork, col["office/W-1"].Column)
	assert.Equal(t, []string{"dev", "dev#2"}, col["office/W-1"].Roles, "its own step's role and its part's")
	assert.Equal(t, "later", col["office/W-3"].Waits)
	assert.Equal(t, "role", col["office/W-4"].Waits)
	assert.Empty(t, col["office/W-1"].Waits, "a card at work does not wait")

	require.Len(t, b.Busy, 2)

	for _, r := range b.Busy {
		assert.Equal(t, "office/W-1", r.Card, "%s is on a step of W-1: the work's card opens", r.Role)
	}
}

// A work is one card with its steps and parts folded in it; a part of another work is not on the board, and what a part
// asks the owner puts its top work in his column.
func TestBoardShowsTopWorks(t *testing.T) {
	now := time.Now()
	st := func(state work.State, nowLine string) work.Status {
		return work.Status{State: state, Now: nowLine, Steps: 2, StepsDone: 1}
	}

	s := board.Snapshot{Now: now, Crews: []board.CrewView{
		{Key: "office", Name: "office", Roles: []board.Role{{View: shift.View{Role: "dev", State: "up", Status: "idle"}}},
			Done: []board.Done{{ID: "T-5", Title: "a step done", Role: "dev", At: now}}},
		{Key: "box/lab", Name: "lab", Node: "box", Remote: true},
	},
		Works: []board.WorkItem{
			{Crew: "office", Work: work.Work{ID: "W-1", Title: "A new release is out", Updated: now}, Status: st(work.Going, "dev: build"), Steps: []string{"T-2", "T-5"}},
			{Crew: "office", Work: work.Work{ID: "W-2", Title: "The fix is in", Parents: []string{"W-1"}}, Status: work.Status{State: work.Waiting,
				WaitsOn: work.OnOwner, Asked: "Ship it today?"}, Steps: []string{"T-3"}},
			{Crew: "box/lab", Work: work.Work{ID: "W-1", Title: "The docs say it", Parents: []string{"office/W-1"}}, Status: st(work.Going, "x")},
			{Crew: "office", Work: work.Work{ID: "W-3", Title: "The letter is sent", Updated: now}, Status: work.Status{State: work.Waiting,
				WaitsOn: work.OnOutside, WaitsWhat: "the client's reply"}},
		},
		Work: []board.Work{
			{Crew: "office", ID: "T-2", Title: "build", Role: "dev", Lane: "go", Updated: now},
			{Crew: "office", ID: "T-3", Title: "fix", Role: "dev", Lane: "go", Updated: now},
			{Crew: "office", ID: "T-4", Title: "no work", Role: "dev", Lane: "go", Updated: now},
		},
		Todo: []todolist.Item{{Crew: "office", ID: "A-1", Kind: "decision", Title: "Ship it today?", Work: "W-2", Decide: true}},
	}

	b := board.BoardOf(s, nil)

	col := map[string]board.Card{}
	for _, c := range b.Cards {
		col[c.Key] = c
	}

	assert.Equal(t, "work", col["office/W-1"].Kind)
	assert.Equal(t, board.BoardYou, col["office/W-1"].Column, "a part waits on the owner")
	assert.Equal(t, "Ship it today?", col["office/W-1"].Asked)
	assert.Equal(t, board.BoardQueue, col["office/W-3"].Column)
	assert.Equal(t, "outside the client's reply", col["office/W-3"].On)

	for _, gone := range []string{"office/W-2", "box/lab/W-1", "office/T-2", "office/T-3", "office/T-5", "office/A-1"} {
		_, ok := col[gone]
		assert.False(t, ok, "%s is folded into its work", gone)
	}

	assert.Equal(t, board.BoardQueue, col["office/T-4"].Column, "a task of no work is its own card")
	require.Len(t, b.Cards, 3)

	d, ok := board.CardDetailOf(s, "office", "W-1")
	require.True(t, ok)
	assert.Equal(t, "work", d.Kind)
	assert.Contains(t, d.Asked, "Parts done: 0 of 0")
	assert.Contains(t, d.Asked, "Part: The fix is in (waiting")
	assert.Equal(t, "dev", d.Talk.Role)
}

// A work's card and an ask's card say them in the owner's plain text once it is made, and in the roles' words until then.
func TestBoardSaysWorksInTheOwnersPlainText(t *testing.T) {
	now := time.Now()
	s := board.Snapshot{Now: now, Crews: []board.CrewView{{Key: "office", Name: "office"}},
		Works: []board.WorkItem{
			{Crew: "office", Work: work.Work{ID: "W-1", Title: "Old branches go away", State: work.Waiting, Updated: now},
				Status: work.Status{State: work.Waiting, WaitsOn: work.OnOwner, Now: "waiting on you: merge T-9?", Asked: "merge T-9?"},
				Steps:  []string{"T-9"}, Plain: &plain.Entry{Gets: "Старые ветки убираются сами"}, PlainNow: "Пишет уборку"},
			{Crew: "office", Work: work.Work{ID: "W-2", Title: "A report", State: work.Going, Updated: now},
				Status: work.Status{State: work.Going, Now: "dev: T-10"}, Steps: []string{"T-10"}},
		},
		Todo: []todolist.Item{
			{Crew: "office", ID: "A-1", Kind: "decision", Title: "merge T-9?", Task: "T-9", Plain: &plain.Entry{Question: "Сливать уборку веток?"}},
			{Crew: "office", ID: "A-2", Kind: "check", Title: "look at A-2", Plain: &plain.Entry{Question: "Посмотри отчёт"}},
		},
	}

	col := map[string]board.Card{}
	for _, c := range board.BoardOf(s, nil).Cards {
		col[c.Key] = c
	}

	w := col["office/W-1"]
	assert.Equal(t, "Старые ветки убираются сами", w.Title)
	assert.Equal(t, "Пишет уборку", w.Now)
	assert.Equal(t, "Сливать уборку веток?", w.Asked, "the owner's column says the ask plainly")
	assert.Equal(t, "A report", col["office/W-2"].Title, "no plain text yet: the roles' words")
	assert.Equal(t, "dev: T-10", col["office/W-2"].Now)
	assert.Equal(t, "Посмотри отчёт", col["office/A-2"].Title)
}

// A role whose turn began with a task's handoff line is taking that task up: the board says the task, not the line.
func TestBoardReadsAHandoffLineAsItsTask(t *testing.T) {
	now := time.Now()
	s := board.Snapshot{Now: now, Crews: []board.CrewView{{Key: "office", Name: "office", Roles: []board.Role{
		{View: shift.View{Role: "dev", State: "up", Status: "busy", Since: now,
			Opened: &registry.Opening{Trigger: registry.TriggerHandoff, Head: `Read handoff packet "/home/alex/.zmina/handoffs/T-7/ab12.md"`}}},
	}}},
		Work: []board.Work{{Crew: "office", ID: "T-7", Title: "the fix", Role: "dev2", Lane: "go", Updated: now}},
	}

	b := board.BoardOf(s, nil)
	require.Len(t, b.Busy, 1)
	assert.Equal(t, "T-7", b.Busy[0].ID)
	assert.Equal(t, "the fix", b.Busy[0].Title)

	for _, c := range b.Cards {
		assert.NotEqual(t, "talk", c.Kind, "no talk card for a handoff line")
		if c.ID == "T-7" {
			assert.Equal(t, board.BoardWork, c.Column)
		}
	}
}
