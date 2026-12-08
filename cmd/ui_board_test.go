package cmd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
)

func TestBoardPutsEveryPieceOfWorkInItsColumn(t *testing.T) {
	now := time.Now()
	role := func(name, status string, o *registry.Opening) uiRole {
		return uiRole{View: shift.View{Role: name, State: "up", Status: status, Since: now.Add(-time.Minute), Opened: o}}
	}

	s := uiSnapshot{Now: now, Crews: []uiCrewView{
		{Key: "office", Name: "office", Roles: []uiRole{
			role("dev", "busy", nil),
			role("analyst", "idle", nil),
			role("writer", "busy", &registry.Opening{Trigger: registry.TriggerOwner, Head: "how is the report?"}),
		}, Done: []uiDone{{ID: "T-1", Title: "the old one", Role: "dev", At: now.Add(-time.Hour)}}},
		{Key: "gone", Name: "gone", Retired: true},
	},
		Work: []uiWork{
			{Crew: "office", ID: "T-2", Title: "the build", Role: "dev", Lane: "go", Updated: now},
			{Crew: "office", ID: "T-3", Title: "the report", Role: "analyst", Lane: "go", Updated: now},
			{Crew: "office", ID: "T-4", Title: "the sign-off", Role: "analyst", Lane: "you", Updated: now},
			{Crew: "office", ID: "T-6", Title: "the vendor", Role: "analyst", Lane: "others", On: "alex", Updated: now},
			{Crew: "gone", ID: "T-8", Title: "retired", Role: "dev", Lane: "go"},
		},
		Todo: []todoItem{
			{Crew: "office", ID: "A-1", Kind: "check", Title: "a look", Created: now.Add(-time.Hour)},
			{Crew: "office", ID: "A-2", Kind: "decision", Title: "a decision", Decide: true, Created: now.Add(-2 * time.Hour)},
			{Crew: "office", ID: "A-3", Kind: "decision", Title: "about a task", Task: "T-4"},
			{Crew: "office", ID: "A-4", Kind: "decided", Title: "done by the role"},
		},
	}

	b := boardOf(s, []uiMapOrg{{Name: "acme", Crews: []string{"office"}}})
	assert.Equal(t, []string{"acme"}, b.Orgs)

	col := map[string]uiCard{}
	var you []string

	for _, c := range b.Cards {
		col[c.Key] = c
		if c.Column == boardYou {
			you = append(you, c.Key)
		}
	}

	assert.Equal(t, boardWork, col["office/T-2"].Column, "a role at work on its task")
	assert.Equal(t, boardQueue, col["office/T-3"].Column, "its role is idle: the task waits")
	assert.Equal(t, boardQueue, col["office/T-6"].Column)
	assert.Equal(t, "alex", col["office/T-6"].On, "a queued task says who it waits on")
	assert.Equal(t, boardDone, col["office/T-1"].Column)
	assert.Equal(t, "acme", col["office/T-2"].Org)

	talk := col["office/@writer"]
	assert.Equal(t, "talk", talk.Kind, "a role at work on no task is a talk")
	assert.Equal(t, boardWork, talk.Column)
	assert.Equal(t, "owner", talk.From)

	assert.Equal(t, []string{"office/T-4", "office/A-2", "office/A-1"}, you,
		"what holds a role first, then the decisions, then the looks; an ask about a task is that task's card")

	_, retired := col["gone/T-8"]
	assert.False(t, retired, "a retired crew's work is not on the board")
	require.Len(t, b.Cards, 8)
}
