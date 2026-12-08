package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// startHead is the head of a fresh session's transcript: its instructions, skill list, hooks, lists and first message,
// then the first reply; a subagent's reply before it is not the session's.
func startHead() string {
	memory := strings.Repeat("m", 2600)
	rules := strings.Repeat("r", 520)
	skills := strings.Repeat("s", 1300)

	return strings.Join([]string{
		`{"type":"attachment","attachment":{"type":"hook_success","hookName":"SessionStart:startup","content":"",` +
			`"stdout":"{\"hookSpecificOutput\":{\"additionalContext\":\"` + strings.Repeat("h", 260) + `\"}}",` +
			`"command":"run-hook.cmd session-start"}}`,
		`{"type":"attachment","attachment":{"type":"hook_success","hookName":"SessionStart:startup",` +
			`"content":"[zmina] lines","stdout":"[zmina] lines","command":"zmina pending --brief"}}`,
		`{"type":"attachment","attachment":{"type":"hook_additional_context","content":["counted with its hook"]}}`,
		`{"type":"user","message":{"role":"user","content":"wait for a task"}}`,
		`{"type":"attachment","attachment":{"type":"deferred_tools_delta","addedLines":["ToolA","ToolB"]}}`,
		`{"type":"attachment","attachment":{"type":"mcp_instructions_delta","addedBlocks":["## server"]}}`,
		`{"type":"attachment","attachment":{"type":"skill_listing","content":"` + skills + `"}}`,
		`{"type":"attachment","attachment":{"type":"instructions","files":[` +
			`{"path":"/home/alex/.claude/CLAUDE.md","type":"User","content":"` + rules + `"},` +
			`{"path":"/home/alex/.claude/projects/p/memory/MEMORY.md","type":"AutoMem","content":"` + memory + `"}]}}`,
		`{"type":"assistant","isSidechain":true,"message":{"model":"m","usage":{"input_tokens":5}}}`,
		`{"type":"assistant","timestamp":"2026-11-01T10:00:00Z","message":{"model":"claude-x",` +
			`"usage":{"input_tokens":10,"cache_creation_input_tokens":4990,"cache_read_input_tokens":0}}}`,
		`{"type":"assistant","message":{"model":"claude-x","usage":{"input_tokens":9000}}}`,
	}, "\n") + "\n"
}

func TestStartInSizesTheFreshStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(startHead()), 0o600))

	st, err := StartIn(path)
	require.NoError(t, err)
	assert.Equal(t, 5000, st.Context, "the first reply of the main conversation")
	assert.Equal(t, "claude-x", st.Model)
	assert.Equal(t, "2026-11-01T10:00:00Z", st.At.UTC().Format("2006-01-02T15:04:05Z"))

	got := map[string]StartPart{}
	for _, p := range st.Parts {
		got[p.Label] = p
	}

	assert.Equal(t, StartPart{Kind: StartMemory, Label: "/home/alex/.claude/projects/p/memory/MEMORY.md", Chars: 2600,
		Tokens: 1000}, got["/home/alex/.claude/projects/p/memory/MEMORY.md"])
	assert.Equal(t, 200, got["/home/alex/.claude/CLAUDE.md"].Tokens)
	assert.Equal(t, StartInstructions, got["/home/alex/.claude/CLAUDE.md"].Kind)
	assert.Equal(t, 500, got["the skill list"].Tokens)
	assert.Equal(t, 100, got["hook run-hook.cmd session-start"].Tokens, "the hook's additionalContext")
	assert.Equal(t, 13, got["hook zmina pending --brief"].Chars, "a hook's plain output")
	assert.Equal(t, 15, got["the first message (the role's boot)"].Chars)
	assert.Equal(t, 6+6+10, got["the tool, agent and MCP lists"].Chars, "three attachments, one part")
	assert.Len(t, st.Parts, 7, "the additional context is counted once, with its hook")
	assert.Equal(t, StartMemory, st.Parts[0].Kind, "largest first")

	sum := 0
	for _, p := range st.Parts {
		sum += p.Tokens
	}

	assert.Equal(t, 5000-sum, st.Rest)
}

func TestStartInWithoutAReply(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	require.NoError(t, os.WriteFile(path, []byte(strings.SplitAfter(startHead(), "\n")[3]), 0o600))

	st, err := StartIn(path)
	require.NoError(t, err)
	assert.Zero(t, st.Context)
	assert.Empty(t, st.Parts)

	st, err = (&Registry{Namespace: t.TempDir()}).Start("no-such-session")
	require.NoError(t, err)
	assert.Zero(t, st.Context)
}
