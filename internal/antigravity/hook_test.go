package antigravity

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runHook runs command as a kit hook of event on agy's input, in a session whose cwd is a temp dir, and gives what
// the adapter wrote and the session's cwd.
func runHook(t *testing.T, event, command string, agy map[string]any) (string, string) {
	t.Helper()

	cwd := t.TempDir()
	if agy != nil {
		if _, ok := agy["cwd"]; !ok {
			agy["cwd"] = cwd
		}
	}

	in, err := json.Marshal(agy)
	require.NoError(t, err)

	var out bytes.Buffer
	require.NoError(t, RunHook(HookOptions{Event: event, Command: command, KitDir: "/kits/pat", Timeout: 5 * time.Second},
		bytes.NewReader(in), &out))

	return out.String(), cwd
}

// answer is the adapter's one JSON line; nil for none.
func answer(t *testing.T, out string) map[string]any {
	t.Helper()

	if out == "" {
		return nil
	}

	require.True(t, strings.HasSuffix(out, "\n") && strings.Count(out, "\n") == 1, "one line: %q", out)

	var v map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &v), out)

	return v
}

// The hook reads what Claude Code would give it: agy's call under Claude Code's tool name and keys, the session's ids
// and cwd, in that cwd, with CLAUDE_PROJECT_DIR and CLAUDE_PLUGIN_ROOT set. A hook that decides nothing leaves agy
// with no answer at all: agy would deny a call on {}.
func TestAPreToolUseHookReadsClaudeCodesInput(t *testing.T) {
	seen := filepath.Join(t.TempDir(), "seen")
	command := `cat > '` + seen + `.json'; printf '%s\n%s\n%s\n' "$(pwd -P)" "$CLAUDE_PROJECT_DIR" "$CLAUDE_PLUGIN_ROOT" > '` +
		seen + `.env'`

	out, cwd := runHook(t, "PreToolUse", command, map[string]any{
		"conversationId": "c-1", "transcriptPath": "/t/c-1.jsonl", "invocationNum": 0.0,
		"toolCall": map[string]any{"id": "call-1", "name": "run_command",
			"args": map[string]any{"CommandLine": "ls", "toolSummary": "list", "Cwd": "/x"}},
	})
	assert.Empty(t, out)

	raw, err := os.ReadFile(seen + ".json")
	require.NoError(t, err)

	var in map[string]any
	require.NoError(t, json.Unmarshal(raw, &in))
	assert.Equal(t, map[string]any{
		"session_id": "c-1", "transcript_path": "/t/c-1.jsonl", "cwd": cwd, "hook_event_name": "PreToolUse",
		"tool_name": "Bash", "tool_use_id": "call-1", "tool_input": map[string]any{"command": "ls", "description": "list"},
	}, in)

	env, err := os.ReadFile(seen + ".env")
	require.NoError(t, err)

	real, err := filepath.EvalSymlinks(cwd)
	require.NoError(t, err)
	assert.Equal(t, real+"\n"+cwd+"\n/kits/pat\n", string(env))
}

// A PreToolUse hook's verdict, every way Claude Code reads one, as agy's.
func TestAPreToolUseHooksVerdict(t *testing.T) {
	edit := map[string]any{"toolCall": map[string]any{"id": "e", "name": "edit_file",
		"args": map[string]any{"Path": "/w/a.go", "Target": "x", "Replacement": "y"}}}

	for name, c := range map[string]struct {
		command string
		want    map[string]any
	}{
		"exit 2":      {`echo 'no edits here' >&2; exit 2`, map[string]any{"decision": "deny", "reason": "no edits here"}},
		"exit 2 mute": {`exit 2`, map[string]any{"decision": "deny", "reason": "A PreToolUse hook blocked the call."}},
		"exit 1":      {`echo oops >&2; exit 1`, nil},
		"plain text":  {`echo fine`, nil},
		"deny": {`echo '{"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": "frozen"}}'`,
			map[string]any{"decision": "deny", "reason": "frozen"}},
		"block":    {`echo '{"decision": "block", "reason": "old style"}'`, map[string]any{"decision": "deny", "reason": "old style"}},
		"approve":  {`echo '{"decision": "approve"}'`, map[string]any{"decision": "allow"}},
		"continue": {`echo '{"continue": false, "stopReason": "halt"}'`, map[string]any{"decision": "deny", "reason": "halt"}},
		"ask":      {`echo '{"hookSpecificOutput": {"permissionDecision": "ask", "permissionDecisionReason": "sure?"}}'`, map[string]any{"decision": "ask", "reason": "sure?"}},
		"rewrite": {`echo '{"hookSpecificOutput": {"permissionDecision": "allow", "updatedInput": {"file_path": "/w/b.go", "new_string": "z"}}}'`,
			map[string]any{"decision": "allow", "overwrite": map[string]any{"Path": "/w/b.go", "Replacement": "z"}}},
		"bad rewrite": {`echo '{"hookSpecificOutput": {"permissionDecision": "allow", "updatedInput": {"replace_all": true}}}'`,
			map[string]any{"decision": "deny", "reason": "A PreToolUse hook rewrote the call in a way zmina cannot give agy: its updatedInput sets replace_all, which agy's edit_file has no argument for"}},
		"slow": {`sleep 30`, nil},
	} {
		if name == "slow" {
			var out bytes.Buffer

			in, _ := json.Marshal(edit)
			start := time.Now()
			require.NoError(t, RunHook(HookOptions{Event: "PreToolUse", Command: c.command, Timeout: 200 * time.Millisecond},
				bytes.NewReader(in), &out))
			assert.Less(t, time.Since(start), 10*time.Second, "the hook's timeout ends it")
			assert.Empty(t, out.String(), name)

			continue
		}

		out, _ := runHook(t, "PreToolUse", c.command, edit)
		assert.Equal(t, c.want, answer(t, out), name)
	}
}

// Input the adapter cannot read denies a PreToolUse call (a guard never falls open on zmina's account) and is no
// answer for any other event; the hook does not run.
func TestUnreadableInput(t *testing.T) {
	ran := filepath.Join(t.TempDir(), "ran")

	for _, event := range []string{"PreToolUse", "PostToolUse", "SessionStart", "UserPromptSubmit", "Stop"} {
		var out bytes.Buffer
		require.NoError(t, RunHook(HookOptions{Event: event, Command: "touch '" + ran + "'"}, strings.NewReader("{"), &out))

		got := answer(t, out.String())
		if event == "PreToolUse" {
			assert.Equal(t, "deny", got["decision"])
			assert.Contains(t, got["reason"], "zmina could not read agy's hook input")
		} else {
			assert.Equal(t, map[string]any{}, got, event)
		}
	}

	assert.NoFileExists(t, ran)
}

// A PostToolUse hook reads agy's result as the tool's response; what it says back is added to the result the model
// reads.
func TestAPostToolUseHookAddsToTheResult(t *testing.T) {
	seen := filepath.Join(t.TempDir(), "seen.json")
	read := map[string]any{"result": "line 1", "toolCall": map[string]any{"id": "r", "name": "read_file",
		"args": map[string]any{"Path": "/w/a.go"}}}

	out, _ := runHook(t, "PostToolUse", `cat > '`+seen+`'`, read)
	assert.Equal(t, map[string]any{}, answer(t, out))

	raw, err := os.ReadFile(seen)
	require.NoError(t, err)

	var in map[string]any
	require.NoError(t, json.Unmarshal(raw, &in))
	assert.Equal(t, "Read", in["tool_name"])
	assert.Equal(t, map[string]any{"file_path": "/w/a.go"}, in["tool_input"])
	assert.Equal(t, "line 1", in["tool_response"])

	for name, c := range map[string]struct{ command, want string }{
		"context": {`echo '{"hookSpecificOutput": {"additionalContext": "lint: ok"}}'`, "line 1\n\nlint: ok"},
		"block":   {`echo '{"decision": "block", "reason": "fix the import"}'`, "line 1\n\nfix the import"},
		"exit 2":  {`echo 'vet failed' >&2; exit 2`, "line 1\n\nvet failed"},
	} {
		out, _ := runHook(t, "PostToolUse", c.command, map[string]any{"result": "line 1",
			"toolCall": map[string]any{"name": "read_file"}})
		assert.Equal(t, map[string]any{"overwriteResult": c.want}, answer(t, out), name)
	}
}

// SessionStart and UserPromptSubmit hooks give the model context as a system message; UserPromptSubmit runs only
// before a turn's first model call, and a block ends the turn with its reason.
func TestContextHooks(t *testing.T) {
	seen := filepath.Join(t.TempDir(), "seen.json")

	out, _ := runHook(t, "SessionStart", `cat > '`+seen+`'; echo 'branch main'`, map[string]any{"modelName": "m"})
	assert.Equal(t, map[string]any{"injectSteps": []any{
		map[string]any{"systemMessage": map[string]any{"systemMessage": "branch main"}}}}, answer(t, out))

	raw, err := os.ReadFile(seen)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"source":"startup"`)

	out, _ = runHook(t, "UserPromptSubmit",
		`cat > '`+seen+`'; echo '{"hookSpecificOutput": {"additionalContext": "recalled"}}'`,
		map[string]any{"lastUserInput": "hello", "invocationNum": 0.0})
	assert.Equal(t, map[string]any{"injectSteps": []any{
		map[string]any{"systemMessage": map[string]any{"systemMessage": "recalled"}}}}, answer(t, out))

	raw, err = os.ReadFile(seen)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"prompt":"hello"`)

	require.NoError(t, os.Remove(seen))
	out, _ = runHook(t, "UserPromptSubmit", `cat > '`+seen+`'`, map[string]any{"lastUserInput": "hello", "invocationNum": 2.0})
	assert.Equal(t, map[string]any{}, answer(t, out))
	assert.NoFileExists(t, seen, "not run on a later model call of the turn")

	out, _ = runHook(t, "UserPromptSubmit", `echo 'no secrets' >&2; exit 2`, map[string]any{"invocationNum": 0.0})
	assert.Equal(t, map[string]any{"terminationBehavior": "terminate", "injectSteps": []any{
		map[string]any{"errorMessage": map[string]any{"userMessage": "no secrets"}}}}, answer(t, out))

	out, _ = runHook(t, "SessionStart", `exit 1`, map[string]any{})
	assert.Equal(t, map[string]any{}, answer(t, out))
}

// A Stop hook that blocks keeps the turn going with its reason; it reads stop_hook_active when agy runs it again.
func TestAStopHookKeepsTheTurnGoing(t *testing.T) {
	seen := filepath.Join(t.TempDir(), "seen.json")

	out, _ := runHook(t, "Stop", `cat > '`+seen+`'; echo 'tests are red' >&2; exit 2`, map[string]any{"executionNum": 1.0})
	assert.Equal(t, map[string]any{"decision": "continue", "reason": "tests are red"}, answer(t, out))

	raw, err := os.ReadFile(seen)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"stop_hook_active":true`)

	out, _ = runHook(t, "Stop", `echo '{"decision": "block", "reason": "one more"}'`, map[string]any{})
	assert.Equal(t, map[string]any{"decision": "continue", "reason": "one more"}, answer(t, out))

	out, _ = runHook(t, "Stop", `echo '{"decision": "block", "reason": "x", "continue": false}'`, map[string]any{})
	assert.Equal(t, map[string]any{}, answer(t, out), "continue false lets it stop")

	out, _ = runHook(t, "Stop", `true`, map[string]any{})
	assert.Equal(t, map[string]any{}, answer(t, out))
}
