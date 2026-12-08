package shift

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/handoff"
	"github.com/iamnikolie/zmina/internal/task"
)

// restartAsk is the one request for its note a restart wrote, as the role reads it: each task's packet.
func restartAsk(t *testing.T, f fix) []handoff.Packet {
	t.Helper()

	paths, err := filepath.Glob(filepath.Join(f.s.Crew.StateDir(), handoff.RestartsDir, "*.json"))
	require.NoError(t, err)
	require.Len(t, paths, 1)

	raw, err := os.ReadFile(paths[0])
	require.NoError(t, err)

	var request struct {
		Tasks []handoff.Packet `json:"tasks"`
	}
	require.NoError(t, json.Unmarshal(raw, &request))

	return request.Tasks
}

var packetPath = regexp.MustCompile(`Read handoff packet "([^"]+)"`)

// handedPacketOf reads the packet a line of a role's queue hands it.
func handedPacketOf(t *testing.T, line string) (handoff.Packet, string) {
	t.Helper()

	m := packetPath.FindStringSubmatch(line)
	require.NotNil(t, m, line)

	raw, err := os.ReadFile(m[1])
	require.NoError(t, err)

	var p handoff.Packet
	require.NoError(t, json.Unmarshal(raw, &p))

	return p, string(raw)
}

// A task's first restart for its context asks the role to write the task's working brief at its fixed place, before the
// checkpoint; the role writes it, the checkpoint records it, and the packet the fresh session is handed names it first and says to
// read it instead of the documents.
func TestRestartAsksForTheBriefAndThePacketNamesItFirst(t *testing.T) {
	f := restarting(t, "", 262_000, 6*time.Minute)
	path := filepath.Join(filepath.Dir(f.s.Crew.Path), "notes", "T-1", "brief.md")
	require.Equal(t, path, f.s.BriefPath("T-1"))

	f.s.Tick()
	asked := restartAsk(t, f)
	require.Len(t, asked, 1)
	assert.Contains(t, asked[0].Instructions, `Write the task's working brief to "`+path+`" (make its directory), before the checkpoint, in at most 20000 characters`)
	assert.Less(t, strings.Index(asked[0].Instructions, "working brief"), strings.Index(asked[0].Instructions, "task checkpoint T-1"),
		"the brief before the checkpoint, which stays the last write")
	assert.Empty(t, asked[0].Brief, "no brief recorded yet")

	// The role writes the brief, then its checkpoint, which records it.
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("# T-1\nrules, what is left, traps\n"), 0o600))
	*f.now = f.now.Add(time.Minute)
	f.note(t, "T-1", *f.now)
	tk, err := f.tk.Get("T-1")
	require.NoError(t, err)
	changed, warning := f.s.RecordBrief(&tk)
	assert.True(t, changed)
	assert.Empty(t, warning)
	assert.Equal(t, path, tk.Brief)
	require.NoError(t, f.tk.Put(tk))

	changed, _ = f.s.RecordBrief(&tk)
	assert.False(t, changed, "recorded once")

	*f.now = f.now.Add(restartDueSettle + time.Minute)
	f.s.Tick()
	require.Len(t, f.s.Restarts, 1)
	f.finish(t)

	inbox := f.s.State.Role("designer").Inbox
	require.Len(t, inbox, 2)
	p, raw := handedPacketOf(t, inbox[1])
	assert.Equal(t, path, p.Brief)
	assert.True(t, strings.HasPrefix(raw, "{\n  \"brief\": "), "the brief is the packet's first field: %s", raw[:40])
	assert.True(t, strings.HasPrefix(p.Instructions, `Working brief: read "`+path+`" first, with the latest note; read them instead of the design documents`),
		p.Instructions)
	assert.NotContains(t, p.Instructions, "over its cap")
}

// A brief that is there already is asked to be brought up to date; one over its cap is said to be cut, at the checkpoint and in
// every packet; a crew with task_brief: off asks for none and names none.
func TestBriefUpdateCapAndOff(t *testing.T) {
	f := restarting(t, "", 262_000, 6*time.Minute)
	path := f.s.BriefPath("T-1")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(strings.Repeat("я", BriefCap+1)), 0o600))

	f.s.Tick()
	asked := restartAsk(t, f)
	require.Len(t, asked, 1)
	assert.Contains(t, asked[0].Instructions, `Update the task's working brief at "`+path+`" to what holds now`)

	tk := task.Task{ID: "T-1", Role: "designer", Asked: "x"}
	changed, warning := f.s.RecordBrief(&tk)
	assert.True(t, changed)
	assert.Equal(t, "T-1 brief "+path+" is 20001 characters, over its cap of 20000: cut it to what a fresh session needs", warning)

	p, err := f.s.TaskPacket("designer", tk)
	require.NoError(t, err)
	assert.Contains(t, p.Instructions, "The brief is 20001 characters, over its cap of 20000: cut it when you next save a checkpoint.\n")

	// A recorded brief whose file is gone is not named.
	gone := tk
	gone.Brief = filepath.Join(t.TempDir(), "brief.md")
	p, err = f.s.TaskPacket("designer", gone)
	require.NoError(t, err)
	assert.Empty(t, p.Brief)
	assert.NotContains(t, p.Instructions, "Working brief")

	off := restarting(t, "task_brief: off\n", 262_000, 6*time.Minute)
	offPath := off.s.BriefPath("T-1")
	require.NoError(t, os.MkdirAll(filepath.Dir(offPath), 0o700))
	require.NoError(t, os.WriteFile(offPath, []byte("brief"), 0o600))
	off.s.Tick()
	asked = restartAsk(t, off)
	require.Len(t, asked, 1)
	assert.NotContains(t, asked[0].Instructions, "working brief")

	tk = task.Task{ID: "T-1", Role: "designer", Asked: "x"}
	changed, _ = off.s.RecordBrief(&tk)
	assert.False(t, changed)

	tk.Brief = offPath
	p, err = off.s.TaskPacket("designer", tk)
	require.NoError(t, err)
	assert.Empty(t, p.Brief)
	assert.NotContains(t, p.Instructions, "Working brief")
}
