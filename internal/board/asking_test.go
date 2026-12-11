package board_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/work"
)

// asked is a role stopped at an AskUserQuestion on its screen.
func asked(role string, since time.Time, o *registry.Opening) board.Role {
	return board.Role{View: shift.View{Role: role, State: shift.PresenceUp, Status: "waiting", WaitingFor: shift.WaitQuestion, Since: since,
		Prompt: true, Opened: o, Dialog: &shift.Dialog{Question: "Confirm the brief?", ID: "d1", Asked: true,
			Options: []shift.DialogOption{{N: 1, Label: "Yes (Recommended)"}, {N: 2, Label: "No"}}}}}
}

func cards(b board.Board) map[string]board.Card {
	out := map[string]board.Card{}
	for _, c := range b.Cards {
		out[c.Key] = c
	}

	return out
}

// A role stopped at a question on its screen holds its task at work, marked with the question, never queued; on a peer
// the question names the peer's node and the crew's own key there, as the chat page takes them.
func TestBoardMarksATaskWhoseRoleAsksOnItsScreen(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name, key, node, crew string
		remote                bool
	}{
		{"here", "office", "", "office", false},
		{"on a peer", "beta/office", "beta", "office", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := board.Snapshot{Now: now, Crews: []board.CrewView{{Key: tc.key, Name: "office", Node: tc.node, Remote: tc.remote, Roles: []board.Role{
				asked("lead", now.Add(-3*time.Minute), &registry.Opening{Task: "T-2", Head: "plan the research"}),
				{View: shift.View{Role: "dev", State: shift.PresenceUp, Status: "waiting", Since: now}},
			}}},
				Work: []board.Work{
					{Crew: tc.key, ID: "T-2", Title: "the research", Role: "lead", Lane: "go", Updated: now.Add(-time.Hour)},
					{Crew: tc.key, ID: "T-3", Title: "the fix", Role: "dev", Lane: "go", Updated: now},
				},
			}

			col := cards(board.BoardOf(s, nil))
			c := col[tc.key+"/T-2"]
			assert.Equal(t, board.BoardWork, c.Column, "its role stands at a question: not queued")
			assert.Empty(t, c.Waits)
			assert.Empty(t, c.On)
			require.NotNil(t, c.Asks)
			assert.Equal(t, board.Asking{Role: "lead", Node: tc.node, Crew: tc.crew, Kind: shift.WaitQuestion, Question: "Confirm the brief?",
				Options: []string{"Yes (Recommended)", "No"}, ID: "d1", Since: now.Add(-3 * time.Minute)}, *c.Asks)
			assert.Equal(t, now.Add(-3*time.Minute), c.Since, "at the question since its role stopped there")

			assert.Nil(t, col[tc.key+"/T-3"].Asks, "a waiting role with nothing on its screen asks nothing")
			assert.Equal(t, board.BoardQueue, col[tc.key+"/T-3"].Column)
		})
	}
}

// The question of a step's role marks the work's card, which stands at work; a task on the owner's list stays in his
// column, marked; a role at a question on no task is a talk card of its own, marked.
func TestBoardMarksWorksTalksAndOwnersTasksAtAQuestion(t *testing.T) {
	now := time.Now()
	s := board.Snapshot{Now: now, Crews: []board.CrewView{{Key: "office", Name: "office", Roles: []board.Role{
		asked("dev", now, nil),
		asked("analyst", now, &registry.Opening{Task: "T-4", Head: "sign it off"}),
		asked("writer", now, &registry.Opening{Trigger: registry.TriggerOwner, Head: "how is the report?"}),
	}}},
		Works: []board.WorkItem{{Crew: "office", Work: work.Work{ID: "W-1", Title: "A release"}, Status: work.Status{State: work.Going},
			Steps: []string{"T-1"}}},
		Work: []board.Work{
			{Crew: "office", ID: "T-1", Title: "build", Role: "dev", Lane: "go", Updated: now},
			{Crew: "office", ID: "T-4", Title: "the sign-off", Role: "analyst", Lane: "you", Updated: now},
		},
	}

	b := board.BoardOf(s, nil)
	col := cards(b)

	require.NotNil(t, col["office/W-1"].Asks)
	assert.Equal(t, "dev", col["office/W-1"].Asks.Role)
	assert.Equal(t, board.BoardWork, col["office/W-1"].Column)
	assert.Equal(t, []string{"dev"}, col["office/W-1"].Roles)

	require.NotNil(t, col["office/T-4"].Asks)
	assert.Equal(t, board.BoardYou, col["office/T-4"].Column, "on the owner's list it stays in his column")

	talk := col["office/@writer"]
	require.NotNil(t, talk.Asks)
	assert.Equal(t, "talk", talk.Kind)
	assert.Equal(t, board.BoardWork, talk.Column)
	assert.Equal(t, "how is the report?", talk.Title)

	assert.Empty(t, b.Busy, "a role at a question is not at work")

	for _, st := range b.Seats {
		assert.Equal(t, "you", st.State, st.Role)
	}
}
