package registry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// turnFixture is a conversation of two turns: an old one, then one that asks for a report, writes it, edits a file, closes a task
// with a shell command, and ends on words. A subagent wrote a file too, and the tool results carry words no record may hold.
func turnFixture(t *testing.T) string {
	t.Helper()

	type m = map[string]any

	use := func(name string, in m) m { return m{"type": "tool_use", "id": "tu-" + name, "name": name, "input": in} }
	result := func(text string) []m { return []m{{"type": "tool_result", "tool_use_id": "x", "content": text}} }

	lines := []m{
		{"type": "user", "uuid": "u1", "timestamp": "2026-12-01T10:00:00Z", "message": m{"role": "user", "content": "old question"}},
		{"type": "assistant", "uuid": "a1", "timestamp": "2026-12-01T10:00:05Z", "message": m{"id": "msg-1", "stop_reason": "end_turn",
			"content": []m{{"type": "text", "text": "old answer"}}}},
		{"type": "system", "subtype": "turn_duration", "uuid": "s1", "timestamp": "2026-12-01T10:00:06Z"},
		{"type": "user", "uuid": "u2", "timestamp": "2026-12-01T11:00:00Z", "message": m{"role": "user",
			"content": "[zmina:abcdefghijkm] please write the weekly report"}},
		{"type": "assistant", "uuid": "a2", "timestamp": "2026-12-01T11:00:01Z", "message": m{"id": "msg-2", "stop_reason": "tool_use",
			"content": []m{use("Write", m{"file_path": "/w/office/x.md", "content": "DRAFT BODY"})}}},
		{"type": "user", "uuid": "r2", "timestamp": "2026-12-01T11:00:02Z", "message": m{"role": "user", "content": result("TOOL OUTPUT ONE")}},
		{"type": "assistant", "uuid": "sub", "isSidechain": true, "timestamp": "2026-12-01T11:00:02Z", "message": m{"id": "msg-s",
			"content": []m{use("Write", m{"file_path": "/w/sub.md", "content": "x"})}}},
		{"type": "assistant", "uuid": "a3", "timestamp": "2026-12-01T11:00:03Z", "message": m{"id": "msg-3", "stop_reason": "tool_use",
			"content": []m{use("Bash", m{"command": "zmina task done T-7 --note 'sent'"})}}},
		{"type": "user", "uuid": "r3", "timestamp": "2026-12-01T11:00:04Z", "message": m{"role": "user", "content": result("TOOL OUTPUT TWO")}},
		{"type": "user", "uuid": "q1", "timestamp": "2026-12-01T11:00:04Z", "origin": m{"kind": "peer", "name": "dev"},
			"message": m{"role": "user", "content": "<cross-session-message from=\"dev\">also add the totals</cross-session-message>"}},
		{"type": "assistant", "uuid": "a4", "timestamp": "2026-12-01T11:00:05Z", "message": m{"id": "msg-4", "stop_reason": "tool_use",
			"content": []m{use("Edit", m{"file_path": "/w/a.go"}), use("Write", m{"file_path": "/w/office/x.md"})}}},
		{"type": "user", "uuid": "r4", "timestamp": "2026-12-01T11:00:06Z", "message": m{"role": "user", "content": result("TOOL OUTPUT THREE")}},
		{"type": "assistant", "uuid": "a5", "timestamp": "2026-12-01T11:00:07Z", "message": m{"id": "msg-5",
			"content": []m{{"type": "text", "text": "The report is in office/x.md,"}}}},
		{"type": "assistant", "uuid": "a6", "timestamp": "2026-12-01T11:00:08Z", "message": m{"id": "msg-5", "stop_reason": "end_turn",
			"content": []m{{"type": "text", "text": "with the totals, and T-7 is closed."}}}},
		{"type": "system", "subtype": "stop_hook_summary", "uuid": "s2", "timestamp": "2026-12-01T11:00:09Z"},
	}

	var b strings.Builder

	for _, l := range lines {
		raw, err := json.Marshal(l)
		require.NoError(t, err)
		b.Write(raw)
		b.WriteByte('\n')
	}

	path := filepath.Join(t.TempDir(), "s.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(b.String()), 0o600))

	return path
}

// The record of the last turn is the line that started it, its last reply, the files it wrote and the tasks it closed: no tool
// result, nothing of a subagent, nothing of the turn before, never zmina's channel tag.
func TestLastTurnRecordReadsWhatTheTurnDidAndNoToolOutput(t *testing.T) {
	rec, err := LastTurnRecord(turnFixture(t))
	require.NoError(t, err)

	assert.Equal(t, "a6", rec.ID, "the reply's line, not the closing line written after the Stop hook")
	assert.Equal(t, "please write the weekly report", rec.Asked)
	assert.Equal(t, 1, rec.More, "the peer's line that came during the turn")
	assert.Equal(t, "The report is in office/x.md,\n\nwith the totals, and T-7 is closed.", rec.Answered)
	assert.Equal(t, []string{"/w/office/x.md", "/w/a.go"}, rec.Wrote)
	assert.Equal(t, []string{"T-7"}, rec.Tasks)
	assert.False(t, rec.Cut)
	assert.Equal(t, "2026-12-01T11:00:00Z", rec.Started.UTC().Format("2006-01-02T15:04:05Z"))

	all, err := json.Marshal(rec)
	require.NoError(t, err)
	assert.NotContains(t, string(all), "TOOL OUTPUT")
	assert.NotContains(t, string(all), "DRAFT BODY")
	assert.NotContains(t, string(all), "old")
	assert.NotContains(t, string(all), "sub.md")
	assert.NotContains(t, string(all), "abcdefghijkm")
}

// A turn whose start is not in the part read says so, and still has its reply.
func TestLastTurnRecordWithoutItsStart(t *testing.T) {
	var l line
	require.NoError(t, json.Unmarshal([]byte(`{"type":"assistant","uuid":"a","message":{"stop_reason":"end_turn",`+
		`"content":[{"type":"text","text":"done"}]}}`), &l))

	rec := turnRecord([]line{l})
	assert.True(t, rec.Cut)
	assert.Empty(t, rec.Asked)
	assert.Equal(t, "done", rec.Answered)

	assert.Equal(t, TurnRecord{}, turnRecord(nil))
}
