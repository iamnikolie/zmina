package shifting

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A role with a rotation in flight says so where its status is, and one whose rotation ended in ls --wide and ls <role>; a role
// never rotated says nothing; --json has the field only where there is something (an older reader meets no new key).
func TestLsShowsTheRotations(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  lead: {}\n  sage: {}\n")

	_, _, err := zm(t, file, "up", "dev", "lead")
	require.NoError(t, err)
	screenHas(t, file, "dev", "claude ")
	screenHas(t, file, "lead", "claude ")

	now := time.Now()

	// The ended rotation is on the same local day as now, whatever the hour and the zone of the host: ls writes a time of day for
	// a rotation of today and a date with it for any other, and "three hours ago" is yesterday between midnight and 3 am.
	rebuilt := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	rotationRecord(t, file, "dev", rotationLinesAt("open0001", "dev", "restart_at", "context 262k over restart_at 250k", now.Add(-2*time.Minute-10*time.Second))...)
	rotationRecord(t, file, "lead", append(rotationLinesAt("done0002", "lead", "manual", "by hand (zmina restart)", rebuilt,
		`"what":"boot","by":"lead"`), fmt.Sprintf(`{"id":"done0002","at":%q,"phase":"closed","outcome":"rebuilt","confirmed":["boot"]}`,
		rebuilt.Add(time.Minute).UTC().Format(time.RFC3339Nano)))...)

	out, _, err := zm(t, file, "ls")
	require.NoError(t, err)
	assert.Regexp(t, `dev\s+up rotating open0001 \(started 2m\)`, out)
	assert.NotRegexp(t, `lead\s+up [^\n]*rotating`, out, "a rotation that ended is not in the table")
	assert.NotContains(t, out, "done0002")

	out, _, err = zm(t, file, "ls", "--wide")
	require.NoError(t, err)
	assert.Contains(t, out, "dev last rotation: rotating open0001 (started 2m) (restart_at)")
	assert.Regexp(t, `lead last rotation: rebuilt \d\d:\d\d \(manual\)`, out)
	assert.NotContains(t, out, "sage last rotation")

	out, _, err = zm(t, file, "ls", "lead")
	require.NoError(t, err)
	assert.Regexp(t, `lead last rotation: rebuilt \d\d:\d\d \(manual\)`, out)
	assert.NotContains(t, out, "dev last rotation")

	out, _, err = zm(t, file, "ls", "--json")
	require.NoError(t, err)

	var views []map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &views))

	byRole := map[string]map[string]any{}
	for _, v := range views {
		byRole[v["role"].(string)] = v
	}

	rot, ok := byRole["dev"]["rotation"].(map[string]any)
	require.True(t, ok, "%v", byRole["dev"])
	assert.Equal(t, "open0001", rot["id"])
	assert.Equal(t, true, rot["open"])
	assert.Equal(t, "started", rot["phase"])

	rot = byRole["lead"]["rotation"].(map[string]any)
	assert.Equal(t, "rebuilt", rot["outcome"])
	assert.NotContains(t, rot, "open")

	assert.NotContains(t, byRole["sage"], "rotation", "none: no key")
}

// A down role whose rotation is still open (no session was started) has it in the down line.
func TestLsShowsTheRotationOfADownRole(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	rotationRecord(t, file, "dev", rotationLinesAt("open0003", "dev", "manual", "by hand (zmina restart)", time.Now().Add(-10*time.Minute-10*time.Second))...)

	out, _, err := zm(t, file, "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "dev (rotating open0003 (started 10m))")
}
