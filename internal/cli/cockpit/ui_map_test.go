package cockpit

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
)

func TestMapGroupsCrewsByOrganizationAndKeepsEachNode(t *testing.T) {
	up := func(role, status string) board.Role {
		return board.Role{View: shift.View{Role: role, State: "up", Status: status}}
	}
	down := func(role string) board.Role {
		return board.Role{View: shift.View{Role: role, State: "down", Status: "idle"}}
	}

	s := board.Snapshot{Version: "v1", Now: time.Now(), Self: "lab",
		Crews: []board.CrewView{
			{Key: "office", Name: "office", Node: "lab", Roles: []board.Role{up("dispatcher", "idle"), down("analyst")}},
			{Key: "box/office", Name: "office", Node: "box", Remote: true, Waiting: 3,
				Roles: []board.Role{up("dispatcher", "waiting"), up("analyst", "busy")}},
			{Key: "solo", Name: "solo", Org: "own", Roles: []board.Role{down("dev")}},
			{Key: "gone", Name: "gone", Retired: true},
		},
		Work: []board.Work{
			{Crew: "box/office", ID: "T-2", Title: "the report", Role: "analyst", Lane: "go"},
			{Crew: "box/office", ID: "T-3", Title: "parked", Role: "dispatcher", Lane: "others"},
		},
	}
	orgs := []board.MapOrg{{Name: "acme", Home: "box", Crews: []string{"office"}}}

	m := board.MapOf(s, orgs)
	require.Len(t, m.Crews, 3, "a retired crew leaves the map")

	byKey := map[string]board.MapCrew{}
	for _, c := range m.Crews {
		byKey[c.Key] = c
	}

	assert.Equal(t, "acme", byKey["office"].Org, "the declaration names the crew")
	assert.Equal(t, "acme", byKey["box/office"].Org, "on every node it runs on")
	assert.Equal(t, "own", byKey["solo"].Org, "a crew no declaration lists keeps the organization its file names")
	assert.Equal(t, "box", byKey["box/office"].Node)
	assert.Equal(t, 3, byKey["box/office"].Waiting)

	roles := map[string]board.MapRole{}
	for _, r := range byKey["box/office"].Roles {
		roles[r.Role] = r
	}

	require.NotNil(t, roles["analyst"].Task, "a role's task in progress comes with it")
	assert.Equal(t, "T-2", roles["analyst"].Task.ID)
	assert.Nil(t, roles["dispatcher"].Task, "a task not in progress is not the role's work")
	assert.Equal(t, "waiting", roles["dispatcher"].Status)

	for _, r := range byKey["office"].Roles {
		if r.Role == "analyst" {
			assert.Empty(t, r.Status, "a role that is down says no screen status")
		}
	}

	raw, err := json.Marshal(m)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"why"`, "the map carries no task bodies")
}

func TestMapStreamIsCutFromTheSnapshot(t *testing.T) {
	snap, err := json.Marshal(board.Snapshot{Version: "v2", Crews: []board.CrewView{{Key: "a", Name: "a"}}})
	require.NoError(t, err)

	var m board.Map
	require.NoError(t, json.Unmarshal(uiMapJSON(snap), &m))
	assert.Equal(t, "v2", m.Version)
	require.Len(t, m.Crews, 1)
	assert.NotNil(t, m.Orgs, "organizations are a list, empty when none is held")

	require.NoError(t, json.Unmarshal(uiMapJSON([]byte("not json")), &m), "a snapshot that does not read gives an empty map")
}

func TestMapSaysWhatATurnIsAbout(t *testing.T) {
	opened := func(role string, o *registry.Opening) board.Role {
		return board.Role{View: shift.View{Role: role, State: "up", Status: "busy", Opened: o}}
	}

	s := board.Snapshot{Crews: []board.CrewView{{Key: "office", Name: "office", Roles: []board.Role{
		opened("dev", &registry.Opening{Trigger: registry.TriggerDelivery, Task: "T-5", Head: "rebase T-5 on main"}),
		opened("analyst", &registry.Opening{Trigger: registry.TriggerOwner, Head: "how is the report?"}),
		opened("writer", &registry.Opening{Trigger: registry.TriggerPeer, From: "lead", Head: "merge it"}),
		opened("lead", &registry.Opening{Trigger: registry.TriggerOwner, Head: "and this one?"}),
		opened("idle", &registry.Opening{Trigger: registry.TriggerDelivery, Task: "T-8", Head: "an old line about T-8"}),
	}}},
		Work: []board.Work{
			{Crew: "office", ID: "T-5", Title: "the rebase", Role: "dev", Lane: "others"},
			{Crew: "office", ID: "T-7", Title: "the plan", Role: "lead", Lane: "go"},
		},
	}

	roles := map[string]board.MapRole{}
	for _, r := range board.MapOf(s, nil).Crews[0].Roles {
		roles[r.Role] = r
	}

	require.NotNil(t, roles["dev"].Task, "a line about an open task makes the turn that task's")
	assert.Equal(t, "T-5", roles["dev"].Task.ID)
	assert.Nil(t, roles["dev"].On)

	require.NotNil(t, roles["analyst"].On, "a line about no task is a talk")
	assert.Equal(t, board.MapLine{From: "owner", Head: "how is the report?"}, *roles["analyst"].On)
	assert.Equal(t, "lead", roles["writer"].On.From, "a session's message names the session")

	require.NotNil(t, roles["lead"].Task, "a role that holds a task in progress talks inside it")
	assert.Equal(t, "T-7", roles["lead"].Task.ID)
	assert.Nil(t, roles["lead"].On)

	assert.Nil(t, roles["idle"].Task, "a closed task is no one's work")
	assert.Equal(t, "an old line about T-8", roles["idle"].On.Head)
}
