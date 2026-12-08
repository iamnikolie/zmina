package handoff

import (
	"encoding/json"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestPacketPreservesMultilineAndLatestNote(t *testing.T) {
	dir := t.TempDir()
	p := Packet{Version: 1, Role: "designer", Task: task.Task{ID: "T-1", Asked: "First line\nSecond line", Note: "Current decision\nOpen question"}}
	path, err := Write(dir, p)
	require.NoError(t, err)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var got Packet
	require.NoError(t, json.Unmarshal(raw, &got))
	assert.Equal(t, p, got)
	same, err := Write(dir, p)
	require.NoError(t, err)
	assert.Equal(t, path, same)
	p.Task.Note = "New decision"
	next, err := Write(dir, p)
	require.NoError(t, err)
	assert.NotEqual(t, path, next)
	old, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, raw, old)
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
	for _, id := range []string{"../escape", "../ESCAPE", "T-1/../T-2", "..", ".", "", "t-1", "T-1/x", "T-1\x00"} {
		p.Task.ID = id
		_, err = Write(dir, p)
		require.Error(t, err, "%q is no task id", id)
	}

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "nothing written beside handoffs/")
	assert.Equal(t, "handoffs", entries[0].Name())

	inside, err := os.ReadDir(filepath.Join(dir, "handoffs"))
	require.NoError(t, err)
	require.Len(t, inside, 1, "only T-1's directory")
	assert.Equal(t, "T-1", inside[0].Name())
}
