package cmd

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/shift"
)

func TestMapGroupsCrewsByOrganizationAndKeepsEachNode(t *testing.T) {
	up := func(role, status string) uiRole {
		return uiRole{View: shift.View{Role: role, State: "up", Status: status}}
	}
	down := func(role string) uiRole { return uiRole{View: shift.View{Role: role, State: "down", Status: "idle"}} }

	s := uiSnapshot{Version: "v1", Now: time.Now(), Self: "lab",
		Crews: []uiCrewView{
			{Key: "office", Name: "office", Node: "lab", Roles: []uiRole{up("dispatcher", "idle"), down("analyst")}},
			{Key: "box/office", Name: "office", Node: "box", Remote: true, Waiting: 3,
				Roles: []uiRole{up("dispatcher", "waiting"), up("analyst", "busy")}},
			{Key: "solo", Name: "solo", Org: "own", Roles: []uiRole{down("dev")}},
			{Key: "gone", Name: "gone", Retired: true},
		},
		Work: []uiWork{
			{Crew: "box/office", ID: "T-2", Title: "the report", Role: "analyst", Lane: "go"},
			{Crew: "box/office", ID: "T-3", Title: "parked", Role: "dispatcher", Lane: "others"},
		},
	}
	orgs := []uiMapOrg{{Name: "acme", Home: "box", Crews: []string{"office"}}}

	m := mapOf(s, orgs)
	require.Len(t, m.Crews, 3, "a retired crew leaves the map")

	byKey := map[string]uiMapCrew{}
	for _, c := range m.Crews {
		byKey[c.Key] = c
	}

	assert.Equal(t, "acme", byKey["office"].Org, "the declaration names the crew")
	assert.Equal(t, "acme", byKey["box/office"].Org, "on every node it runs on")
	assert.Equal(t, "own", byKey["solo"].Org, "a crew no declaration lists keeps the organization its file names")
	assert.Equal(t, "box", byKey["box/office"].Node)
	assert.Equal(t, 3, byKey["box/office"].Waiting)

	roles := map[string]uiMapRole{}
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
	snap, err := json.Marshal(uiSnapshot{Version: "v2", Crews: []uiCrewView{{Key: "a", Name: "a"}}})
	require.NoError(t, err)

	var m uiMap
	require.NoError(t, json.Unmarshal(uiMapJSON(snap), &m))
	assert.Equal(t, "v2", m.Version)
	require.Len(t, m.Crews, 1)
	assert.NotNil(t, m.Orgs, "organizations are a list, empty when none is held")

	require.NoError(t, json.Unmarshal(uiMapJSON([]byte("not json")), &m), "a snapshot that does not read gives an empty map")
}
