package shifting

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/shift"
)

func rotationCrew(t *testing.T) string {
	t.Helper()

	file := testCrew(t, "  dev: {}\n  lead: {}\n")
	rotationRecord(t, file, "dev", rotRebuilt, rotLost)
	rotationRecord(t, file, "lead", rotOpen)

	return file
}

// ls is the newest first, across the crew or for one role, with where each stands and what confirmed it or why not.
func TestRotationLsListsTheNewestFirst(t *testing.T) {
	file := rotationCrew(t)

	out, _, err := zm(t, file, "rotation", "ls")
	require.NoError(t, err)

	lead, lost, rebuilt := strings.Index(out, "cccc3333"), strings.Index(out, "bbbb2222"), strings.Index(out, "aaaa1111")
	require.True(t, lead >= 0 && lost >= 0 && rebuilt >= 0, out)
	assert.Less(t, lead, lost, "newest first: %s", out)
	assert.Less(t, lost, rebuilt, out)

	assert.Contains(t, out, "restart_done")
	assert.Contains(t, out, "restart_idle")
	assert.Contains(t, out, "rebuilt")
	assert.Contains(t, out, "lost → rebuilt (late)", "the lost one whose conversation then accepted its task")
	assert.Regexp(t, `started \(open \d+[mhd]\)`, out, "an open one says how long")
	assert.Contains(t, out, "context 262k over restart_at 250k; boot, T-1 packet accepted")
	assert.Contains(t, out, "it did not accept T-2 within 10m0s idle after its context was shown")
	assert.Contains(t, out, "so far: boot", "an open one says what it has")

	out, _, err = zm(t, file, "rotation", "ls", "dev")
	require.NoError(t, err)
	assert.NotContains(t, out, "cccc3333")
	assert.Contains(t, out, "aaaa1111")

	out, _, err = zm(t, file, "rotation", "ls", "-n", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "cccc3333")
	assert.NotContains(t, out, "bbbb2222")

	out, _, err = zm(t, file, "rotation", "ls", "nobody")
	require.NoError(t, err)
	assert.Equal(t, "no rotations\n", out)
}

func TestRotationLsJSON(t *testing.T) {
	file := rotationCrew(t)

	out, _, err := zm(t, file, "rotation", "ls", "--json")
	require.NoError(t, err)

	var rots []shift.Rotation
	require.NoError(t, json.Unmarshal([]byte(out), &rots))
	require.Len(t, rots, 3)
	assert.Equal(t, "cccc3333", rots[0].ID)
	assert.Equal(t, "open", map[bool]string{true: "open", false: "closed"}[rots[0].Open()])
	assert.Equal(t, shift.OutcomeLost, rots[1].Closed.Outcome)
	assert.True(t, rots[1].LateRebuilt())
	assert.Equal(t, "sid-new", rots[2].To.Session)

	out, _, err = zm(t, file, "rotation", "ls", "nobody", "--json")
	require.NoError(t, err)
	assert.Equal(t, "[]", strings.TrimSpace(out), "none is an empty list, not null")
}

// show prints one whole: a role's newest, or the one with the id.
func TestRotationShow(t *testing.T) {
	file := rotationCrew(t)

	out, _, err := zm(t, file, "rotation", "show", "aaaa1111")
	require.NoError(t, err)

	for _, want := range []string{"aaaa1111 · dev · restart_at · rebuilt", "why: context 262k over restart_at 250k",
		"from: claude conversation sid-old, 262k in it, in /work/example", "to: sid-new", "handed: T-1, note 7b2b6944f4c7",
		"asked      ", "prepared   ", "switching  ", "started    ", "line: [zmina] restarted fresh: context 262k",
		"evidence   ", "boot", "T-1 accepted", "closed     ", "confirmed: boot, T-1 packet accepted",
		"back to its old conversation: zmina --crew 'x' down 'dev' --clear && zmina --crew 'x' up 'dev' --resume='sid-old'"} {
		assert.Contains(t, out, want)
	}

	out, _, err = zm(t, file, "rotation", "show", "dev")
	require.NoError(t, err)
	assert.Contains(t, out, "bbbb2222 · dev · restart_idle · lost → rebuilt (late)", "the role's newest")
	assert.Contains(t, out, "back to its old conversation: zmina --crew 'x' down 'dev' --clear")
	assert.Contains(t, out, "late       ", "its late accept")
	assert.Contains(t, out, "detail: it did not accept T-2")

	out, _, err = zm(t, file, "rotation", "show", "lead")
	require.NoError(t, err)
	assert.Contains(t, out, "cccc3333 · lead · restart_done · started (open ")
	assert.Contains(t, out, "followed: T-3")

	out, _, err = zm(t, file, "rotation", "show", "bbbb2222", "--json")
	require.NoError(t, err)

	var r shift.Rotation
	require.NoError(t, json.Unmarshal([]byte(out), &r))
	assert.Equal(t, "bbbb2222", r.ID)

	_, _, err = zm(t, file, "rotation", "show", "nobody")
	require.ErrorContains(t, err, `no role "nobody" in the crew and no rotation with that id`)

	// A role of the crew that was never rotated has none: said so, and no error.
	out, _, err = zm(t, file, "rotation", "show", "dispatcher")
	require.NoError(t, err)
	assert.Equal(t, "no rotations for dispatcher\n", out)

	out, _, err = zm(t, file, "rotation", "show", "dispatcher", "--json")
	require.NoError(t, err)
	assert.Equal(t, "null", strings.TrimSpace(out))
}

// A crew with no record says so, and a record that does not read is no failure of a look.
func TestRotationLsWithNoRecordOrABrokenOne(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	out, _, err := zm(t, file, "rotation", "ls")
	require.NoError(t, err)
	assert.Equal(t, "no rotations\n", out)

	rotationRecord(t, file, "dev", "not json", `{"id":"x","at":"nonsense"}`, rotRebuilt)

	out, _, err = zm(t, file, "rotation", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "aaaa1111")
}
