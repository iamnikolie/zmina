package crewing

import (
	"io"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
)

// A seat edit keeps the file it replaced and logs which role and key changed, by which command; the single .bak is gone.
func TestSeatEditGoesThroughTheHistory(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n")

	out, _, err := zm(t, crewFile, "seat", "set", "dev", "model=sonnet", "about=code")
	require.NoError(t, err)
	assert.Contains(t, out, "zmina crew history")
	assert.NoFileExists(t, crewFile+".bak")

	evs := crewChanged(t, crewFile)
	require.Len(t, evs, 1, "the first look at the file is a start, not a change")
	assert.Equal(t, "dev", evs[0].Role)
	assert.Equal(t, "hand", evs[0].By)
	assert.Equal(t, "dev: about, model (zmina seat set)", evs[0].Detail)

	out, _, err = zm(t, crewFile, "crew", "history")
	require.NoError(t, err)
	assert.Contains(t, out, "WHAT CHANGED")
	assert.Contains(t, out, "dev: about, model · zmina seat set  (the file now)")
	assert.Contains(t, out, "first seen")

	_, _, err = zm(t, crewFile, "seat", "add", "scribe", "--about", "notes")
	require.NoError(t, err)
	_, _, err = zm(t, crewFile, "seat", "rm", "scribe")
	require.NoError(t, err)

	evs = crewChanged(t, crewFile)
	require.Len(t, evs, 3)
	assert.Equal(t, "added scribe (zmina seat add)", evs[1].Detail)
	assert.Equal(t, "removed scribe (zmina seat rm)", evs[2].Detail)
}

// --restore puts a version over the file it read and over no other: an edit, a push or a hand edit that landed between its read and its
// write is refused, as a seat edit is, and the newer file stays as it is, with no version or event of the refused restore. The same restore
// run again, on the file as it is now, goes through.
func TestCrewHistoryRestoreRefusesAFileThatChangedMeanwhile(t *testing.T) {
	crewFile := testCrew(t, "  dev: {}\n")
	before, err := os.ReadFile(crewFile)
	require.NoError(t, err)

	_, _, err = zm(t, crewFile, "seat", "set", "dev", "model=sonnet")
	require.NoError(t, err)

	read, err := os.ReadFile(crewFile) // the file as the restore read it
	require.NoError(t, err)

	// Another change lands before it writes.
	newer := string(read) + "# sent meanwhile\n"
	require.NoError(t, os.WriteFile(crewFile, []byte(newer), 0o600))

	h := crew.HistoryOf(crewFile)
	vs, err := h.List()
	require.NoError(t, err)
	require.Len(t, vs, 2, "the file now, and the file as first seen")

	changes := len(crewChanged(t, crewFile))

	a := &area{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: crewFile}}
	err = a.restoreCrewVersion(crewFile, read, h, func(n int) (crew.Version, error) { return vs[n], nil }, 1)
	require.ErrorIs(t, err, crew.ErrChangedMeanwhile)

	got, err := os.ReadFile(crewFile)
	require.NoError(t, err)
	assert.Equal(t, newer, string(got), "the newer file keeps its content")
	assert.Len(t, crewChanged(t, crewFile), changes, "nothing of the refused restore is logged")

	// Run again, it reads the file as it is now: the newest version, then the seat edit, then the file as first seen.
	out, _, err := zm(t, crewFile, "crew", "history", "--restore", "2")
	require.NoError(t, err)
	assert.Contains(t, out, "restored version 2")

	got, err = os.ReadFile(crewFile)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(got))
}
