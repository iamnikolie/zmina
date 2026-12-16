package cockpit

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
)

// The Dispatch view reads a crew's routes as rows of what goes where, its orders with how often each fired this week,
// its notes and limits, and today's steps with who decided each and what the model cost.
func TestTheDispatchViewReadsTheRulesAndTheDay(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	dir := t.TempDir()
	path := filepath.Join(dir, "crew.yaml")
	require.NoError(t, os.WriteFile(path, []byte(`namespace: `+filepath.Join(dir, "ns")+`
dir: `+dir+`
roles:
  dispatcher: {runtime: pass}
  dev:
  designer:
  reviewer:
routes:
  - kind: {design: designer}
  - review: {first: reviewer, again: [dev]}
  - pool: {seats: [dev], by: limits}
dispatch:
  orders:
    - id: nudge
      when: {notice: idle-holding}
      do: {tell: "go on with {task}"}
      why: owner, 1 Dec
  notes: [Work that fits no seat goes to the owner's list.]
  limits: {nudges: 3}
`), 0o600))

	c, err := crew.Load(path)
	require.NoError(t, err)

	four := 4

	now := time.Date(2026, 12, 11, 15, 0, 0, 0, c.Location())
	log := cli.EventLog(c)

	for _, e := range []events.Event{
		{TS: now.Add(-48 * time.Hour), Role: "dispatcher", Event: "pass-step", Detail: "order nudge: tell dev: go on with T-1 (order nudge)"},
		{TS: now.Add(-2 * time.Hour), Role: "dispatcher", Event: "pass-step", Detail: "order nudge: tell dev: go on with T-2 (order nudge)"},
		{TS: now.Add(-time.Hour), Role: "dispatcher", Event: "pass-cost", Detail: "$0.0200 one question for the owner"},
		{TS: now.Add(-time.Hour), Role: "dispatcher", Event: "pass-step", Detail: "model: owner A-3: Which seat for the film?"},
		{TS: now.Add(-time.Hour), Role: "designer", Event: "route", Task: "T-5", Picked: "designer", Rule: &four, RouteSaid: "designer"},
	} {
		require.NoError(t, log.Add(e))
	}

	d := dispatchOf("default", c, now)

	assert.True(t, d.Applies)
	require.Len(t, d.Routes, 4)
	for i, want := range []uiRoute{
		{Group: "by kind", What: "design work", Roles: []string{"designer"}, Today: 1},
		{Group: "review", What: "first review", Roles: []string{"reviewer"}},
		{Group: "review", What: "review again", Roles: []string{"dev"}},
		{Group: "everything else", What: "everything else", Roles: []string{"dev"}},
	} {
		got := d.Routes[i]
		assert.Equal(t, want, uiRoute{Group: got.Group, What: got.What, Roles: got.Roles, Today: got.Today})
	}
	require.Len(t, d.Orders, 1)
	assert.Equal(t, 2, d.Orders[0].Week)
	assert.Equal(t, "notice idle-holding → tell the role", d.Orders[0].Says)
	assert.Equal(t, "owner, 1 Dec", d.Orders[0].Why)
	assert.Equal(t, []string{"Work that fits no seat goes to the owner's list."}, d.Notes)
	assert.Equal(t, uiDispLimits{Nudges: 3, Owner: 4, Window: "4h"}, d.Limits)

	require.Len(t, d.Day, 3)
	assert.Equal(t, "nudge", d.Day[0].By)
	assert.Equal(t, "model", d.Day[1].By)
	assert.InDelta(t, 0.02, d.Day[1].Cost, 1e-9)
	assert.Equal(t, 1, d.ByOrder)
	assert.Equal(t, 2, d.ByModel, "a run and the step it took")
	assert.Equal(t, 1, d.Runs)
	assert.Equal(t, 1, d.AsksToday)
	assert.Equal(t, 1, d.Nudged, "the nudge two days ago is out of the window")
}
