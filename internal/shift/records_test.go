package shift

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/iamnikolie/zmina/internal/record"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestResultNotificationReconcilesAfterLostState(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	r, _ := f.s.Role("designer")
	shape := f.s.Crew.HandoffFor(r)
	values := map[string]string{}
	for _, s := range shape.Sections {
		values[s.Name] = "Recorded"
	}
	_, err := record.Save(f.s.Crew.StateDir(), record.Document{Version: 1, Kind: "result", Task: "T-1", Role: "designer", At: *f.now, Shape: shape, Values: values})
	require.NoError(t, err)
	f.s.NotifyRecords()
	require.Len(t, f.s.State.Signals, 1)
	f.s.State.Signals = nil
	f.s.NotifyRecords()
	assert.Empty(t, f.s.State.Signals)
	f.s.State = NewState()
	f.s.NotifyRecords()
	assert.Len(t, f.s.State.Signals, 1, "recover even if task closed and event log rotated")
}

// A result already told is not opened again: the beat reads only the names of what it told before. Its file spoiled after
// the line went is not seen, while a new result whose file does not hold up is warned of by its task.
func TestToldResultIsNotReadAgain(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	r, _ := f.s.Role("designer")
	shape := f.s.Crew.HandoffFor(r)
	values := map[string]string{}
	for _, s := range shape.Sections {
		values[s.Name] = "Recorded"
	}
	dir := f.s.Crew.StateDir()
	told, err := record.Save(dir, record.Document{Version: 1, Kind: "result", Task: "T-1", Role: "designer", At: *f.now, Shape: shape, Values: values})
	require.NoError(t, err)

	var warned []error
	f.s.Warn = func(err error) { warned = append(warned, err) }
	f.s.NotifyRecords()
	require.Len(t, f.s.State.Signals, 1)

	p := filepath.Join(dir, "results", "T-1", told.Revision+".json")
	require.NoError(t, os.WriteFile(p, []byte(`{"spoiled":true}`), 0o600))
	f.s.NotifyRecords()
	assert.Empty(t, warned, "a told result's file is not opened again")
	assert.Len(t, f.s.State.Signals, 1)

	fresh := strings.Repeat("a", 64)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "results", "T-2"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "results", "T-2", fresh+".json"), []byte(`{"spoiled":true}`), 0o600))
	f.s.NotifyRecords()
	require.Len(t, warned, 1)
	assert.Contains(t, warned[0].Error(), "of T-2")
	assert.Len(t, f.s.State.Signals, 1)
}
