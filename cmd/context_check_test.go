package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/task"
)

// midTurn writes a transcript whose turn is still going: the last reply called a tool at a size, its result came back.
func midTurn(t *testing.T, path string, context int) {
	t.Helper()

	body := fmt.Sprintf(`{"type":"user","message":{"role":"user","content":"go"},"timestamp":"2026-11-27T10:00:00Z"}
{"type":"assistant","message":{"role":"assistant","stop_reason":"tool_use","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}}],"usage":{"input_tokens":10,"cache_creation_input_tokens":0,"cache_read_input_tokens":%d,"output_tokens":90}},"timestamp":"2026-11-27T10:01:00Z"}
{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]},"timestamp":"2026-11-27T10:01:05Z"}
`, context-100)
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}

func contextHook(session, transcript string) string {
	raw, _ := json.Marshal(map[string]string{"session_id": session, "transcript_path": transcript,
		"hook_event_name": "PostToolUse", "tool_name": "Bash"})

	return string(raw)
}

// Inside a turn past its context_max, a role is told once to end the turn; again only once it has grown a quarter of the
// limit since, or in another conversation. Under it, or from a subagent's call, nothing.
func TestContextCheckTellsALongTurnToEnd(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n    boot: hi\n    context_max: 200k\n")
	transcript := filepath.Join(t.TempDir(), "s-1.jsonl")

	midTurn(t, transcript, 150_000)
	out, errOut := runHook(t, crewFile, contextHook("s-1", transcript), "_context-check", "--role", "dev")
	assert.Empty(t, out, "under the limit")
	assert.Empty(t, errOut)

	midTurn(t, transcript, 230_000)
	out, _ = runHook(t, crewFile, contextHook("s-1", transcript), "_context-check", "--role", "dev")
	var said struct {
		Spec struct {
			Event   string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	require.NoError(t, json.Unmarshal([]byte(out), &said), out)
	assert.Equal(t, "PostToolUse", said.Spec.Event)
	assert.Contains(t, said.Spec.Context, "[zmina] context: your conversation holds 230k, over its context_max 200k")
	assert.Contains(t, said.Spec.Context, "end the turn")

	out, _ = runHook(t, crewFile, contextHook("s-1", transcript), "_context-check", "--role", "dev")
	assert.Empty(t, out, "said once")

	midTurn(t, transcript, 260_000)
	out, _ = runHook(t, crewFile, contextHook("s-1", transcript), "_context-check", "--role", "dev")
	assert.Empty(t, out, "under 230k + 50k")

	midTurn(t, transcript, 290_000)
	out, _ = runHook(t, crewFile, contextHook("s-1", transcript), "_context-check", "--role", "dev")
	assert.Contains(t, out, "holds 290k", "grown a quarter of the limit: said again")

	out, _ = runHook(t, crewFile, contextHook("s-2", transcript), "_context-check", "--role", "dev#2")
	assert.Contains(t, out, "holds 290k", "a copy, its own conversation")

	sub := `{"session_id":"s-3","transcript_path":"` + transcript + `","agent_id":"a1"}`
	out, _ = runHook(t, crewFile, sub, "_context-check", "--role", "dev")
	assert.Empty(t, out, "a subagent's call")

	out, _ = runHook(t, crewFile, "not json", "_context-check", "--role", "dev")
	assert.Empty(t, out)
}

// A restart_at that comes before context_max is the bound of a role holding a task: the ticker restarts it there, between
// turns, and a long turn would carry it on to context_max. A role holding none is told at context_max only.
func TestContextCheckTellsATaskHolderAtRestartAt(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n    boot: hi\n    context_max: 250k\n    restart_at: 180k\n")
	transcript := filepath.Join(t.TempDir(), "s-1.jsonl")

	midTurn(t, transcript, 190_000)
	out, _ := runHook(t, crewFile, contextHook("s-1", transcript), "_context-check", "--role", "dev")
	assert.Empty(t, out, "no task: context_max is its bound")

	_, _, err := zm(t, crewFile, "task", "new", "dev", "Draw the logo")
	require.NoError(t, err)

	midTurn(t, transcript, 170_000)
	out, _ = runHook(t, crewFile, contextHook("s-1", transcript), "_context-check", "--role", "dev")
	assert.Empty(t, out, "under restart_at")

	midTurn(t, transcript, 190_000)
	out, _ = runHook(t, crewFile, contextHook("s-1", transcript), "_context-check", "--role", "dev")
	assert.Contains(t, out, "[zmina] context: your conversation holds 190k, over its restart_at 180k")

	out, _ = runHook(t, crewFile, contextHook("s-1", transcript), "_context-check", "--role", "dev")
	assert.Empty(t, out, "said once")

	midTurn(t, transcript, 260_000)
	out, _ = runHook(t, crewFile, contextHook("s-1", transcript), "_context-check", "--role", "dev")
	assert.Contains(t, out, "holds 260k, over its context_max 250k", "grown past context_max: said again")
}

// A task kept under the role's old name (was:) is the role's: a role past its restart_at holding only that is told as one
// holding a task.
func TestContextCheckReadsATaskOfAnOldNameAsTheRoles(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n    boot: hi\n    context_max: 250k\n    restart_at: 180k\n    was: [dev-old]\n")
	transcript := filepath.Join(t.TempDir(), "s-1.jsonl")

	plain := &task.Store{Dir: filepath.Join(filepath.Dir(crewFile), "tasks")}
	_, err := plain.Add(task.Task{Role: "dev-old", Asked: "Draw the logo", State: task.Open}, time.Now())
	require.NoError(t, err)

	midTurn(t, transcript, 190_000)
	out, _ := runHook(t, crewFile, contextHook("s-1", transcript), "_context-check", "--role", "dev")
	assert.Contains(t, out, "[zmina] context: your conversation holds 190k, over its restart_at 180k")
}
