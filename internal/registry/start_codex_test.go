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

// rollout writes a Codex rollout's head under home/sessions/2026/11/02 and returns its path.
func rollout(t *testing.T, home, thread string, lines ...map[string]any) string {
	t.Helper()

	dir := filepath.Join(home, "sessions", "2026", "11", "02")
	require.NoError(t, os.MkdirAll(dir, 0o700))

	var b strings.Builder

	for _, l := range lines {
		raw, err := json.Marshal(l)
		require.NoError(t, err)
		b.Write(raw)
		b.WriteByte('\n')
	}

	path := filepath.Join(dir, "rollout-2026-11-02T10-00-00-"+thread+".jsonl")
	require.NoError(t, os.WriteFile(path, []byte(b.String()), 0o600))

	return path
}

func message(role, text string) map[string]any {
	return map[string]any{"type": "response_item", "timestamp": "2026-11-02T10:00:01Z", "payload": map[string]any{
		"type": "message", "role": role, "content": []map[string]any{{"type": "input_text", "text": text}}}}
}

func TestCodexStartInSizesTheThreadsFirstRequest(t *testing.T) {
	home := t.TempDir()
	path := rollout(t, home, "thread-1",
		map[string]any{"type": "session_meta", "payload": map[string]any{"id": "thread-1"}},
		map[string]any{"type": "response_item", "payload": map[string]any{"type": "additional_tools",
			"tools": []map[string]any{{"name": "exec", "description": strings.Repeat("t", 9000)}}}},
		message("developer", "You are Codex. "+strings.Repeat("b", 4500)),
		message("developer", "<skills_instructions>"+strings.Repeat("s", 18000)),
		message("developer", "<multi_agent_mode>"+strings.Repeat("m", 450)),
		message("user", "# AGENTS.md instructions\n"+strings.Repeat("a", 2700)),
		map[string]any{"type": "turn_context", "payload": map[string]any{"model": "gpt-test"}},
		message("user", "You are the reviewer seat. "+strings.Repeat("p", 900)),
		map[string]any{"type": "event_msg", "timestamp": "2026-11-02T10:00:05Z", "payload": map[string]any{
			"type": "token_count", "info": map[string]any{"last_token_usage": map[string]any{"input_tokens": 8000}}}},
		message("user", "a later turn, not the start"),
	)

	assert.Equal(t, path, CodexRollout(home, "thread-1"))
	assert.Empty(t, CodexRollout(home, "thread-2"))
	assert.Empty(t, CodexRollout(home, "*"), "a thread id is never a pattern")

	st, err := CodexStartIn(path)
	require.NoError(t, err)
	assert.True(t, st.Codex)
	assert.Equal(t, 8000, st.Context)
	assert.Equal(t, "gpt-test", st.Model)

	byLabel := map[string]StartPart{}
	sum := 0

	for _, p := range st.Parts {
		byLabel[p.Label] = p
		sum += p.Tokens
	}

	assert.Equal(t, StartSkills, byLabel["the skill list"].Kind)
	assert.Equal(t, StartTools, byLabel["the tool definitions"].Kind)
	assert.Equal(t, StartInstructions, byLabel["AGENTS.md"].Kind)
	assert.Equal(t, StartInstructions, byLabel["Codex's base instructions"].Kind)
	assert.Equal(t, StartPrompt, byLabel["the first message (the role's boot)"].Kind)
	assert.Equal(t, "the skill list", st.Parts[0].Label, "largest first")
	assert.LessOrEqual(t, sum, st.Context, "a denser tokenizer scales the parts down to what the request held")
	assert.Greater(t, sum, st.Context*9/10)

	none := rollout(t, home, "thread-3", message("developer", "You are Codex."))
	st, err = CodexStartIn(none)
	require.NoError(t, err)
	assert.Zero(t, st.Context, "no token count yet, no start")
}
