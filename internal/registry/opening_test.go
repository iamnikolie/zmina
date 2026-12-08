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

func userLine(t *testing.T, text string, origin map[string]string) string {
	t.Helper()

	l := map[string]any{"type": "user", "timestamp": "2026-12-08T10:00:00Z",
		"message": map[string]any{"role": "user", "content": text}}
	if origin != nil {
		l["origin"] = origin
	}

	b, err := json.Marshal(l)
	require.NoError(t, err)

	return string(b)
}

func lastOpened(t *testing.T, lines ...string) *Opening {
	t.Helper()

	ns := t.TempDir()
	dir := filepath.Join(ns, "projects", "-work")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "s1.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600))

	got, err := (&Registry{Namespace: ns}).Last("s1")
	require.NoError(t, err)

	return got.Opened
}

func TestLastTurnSaysWhatOpenedIt(t *testing.T) {
	const tag = "[zmina:abcdefghijkl]"

	call := `{"type":"assistant","message":{"id":"m1","stop_reason":"tool_use","usage":{"input_tokens":5}}}`
	result := `{"type":"user","message":{"content":[{"type":"tool_result","content":"ok"}]}}`
	agent := userLine(t, "<task-notification>done</task-notification>", map[string]string{"kind": "task-notification"})

	for name, tc := range map[string]struct {
		lines []string
		want  Opening
	}{
		"the owner typed it": {[]string{userLine(t, "fix   the\nheader", nil), call, result},
			Opening{Trigger: TriggerOwner, Head: "fix the header"}},
		"a chat line": {[]string{userLine(t, "[zmina chat abc123] how is it going?", nil)},
			Opening{Trigger: TriggerOwner, Head: "how is it going?"}},
		"a task handed by zmina, tagged": {[]string{userLine(t, tag+" [zmina T-4] Read handoff packet x.json", nil)},
			Opening{Trigger: TriggerHandoff, Task: "T-4", Head: "Read handoff packet x.json"}},
		"a scheduled run": {[]string{userLine(t, "[zmina T-7, scheduled] the morning digest", nil)},
			Opening{Trigger: TriggerSchedule, Task: "T-7", Head: "the morning digest"}},
		"posted by zmina to the inbox socket": {[]string{userLine(t, peerWrapHead+tag+" [again 2] dispatcher: look at the build"+
			peerWrapTail+" — not typed by your user", map[string]string{"kind": "peer", "from": PostedBy})},
			Opening{Trigger: TriggerDelivery, Head: "dispatcher: look at the build"}},
		"a line that names a task": {[]string{userLine(t, tag+" dispatcher: rebase T-9 on main, then T-10", nil)},
			Opening{Trigger: TriggerDelivery, Task: "T-9", Head: "dispatcher: rebase T-9 on main, then T-10"}},
		"another session's message": {[]string{userLine(t, `<cross-session-message from="x" from-name="lead">merge it</cross-session-message>`,
			map[string]string{"kind": "peer", "name": "lead"})},
			Opening{Trigger: TriggerPeer, From: "lead", Head: "merge it"}},
		"a finished agent carries on the turn before it": {[]string{userLine(t, "write the map", nil), call, agent},
			Opening{Trigger: TriggerOwner, Head: "write the map"}},
		"a command at the prompt starts no work": {[]string{userLine(t, "plan the week", nil),
			userLine(t, "<command-name>/compact</command-name>", nil)},
			Opening{Trigger: TriggerOwner, Head: "plan the week"}},
	} {
		got := lastOpened(t, tc.lines...)
		require.NotNil(t, got, name)
		assert.Equal(t, tc.want.Trigger, got.Trigger, name)
		assert.Equal(t, tc.want.From, got.From, name)
		assert.Equal(t, tc.want.Task, got.Task, name)
		assert.Equal(t, tc.want.Head, got.Head, name)
		assert.NotContains(t, got.Head, "zmina:", name)
	}

	assert.Nil(t, lastOpened(t, call, result), "no opening line in the part read")
}

func TestOpeningKeepsTheStartOfALongLineAndNoTag(t *testing.T) {
	got := lastOpened(t, userLine(t, "1. [zmina T-3] "+strings.Repeat("word ", 60)+"\n2. [zmina:abcdefghijkl] secret", nil))
	require.NotNil(t, got)
	assert.Equal(t, "T-3", got.Task)
	assert.LessOrEqual(t, len([]rune(got.Head)), openingHeadMax)
	assert.True(t, strings.HasSuffix(got.Head, "…"))
	assert.NotContains(t, got.Head, "abcdefghijkl")
}
