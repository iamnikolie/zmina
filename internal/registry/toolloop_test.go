package registry

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLastReportsOnlyUnchangedFailedCalls(t *testing.T) {
	call := func(id, command, result string) string {
		return fmt.Sprintf(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":%q,"name":"Bash","input":{"command":%q}}]}}
{"type":"user","timestamp":"2026-01-01T10:01:00Z","message":{"content":[{"type":"tool_result","tool_use_id":%q,"is_error":true,"content":%q}]}}
`, id, command, id, result)
	}
	one, two, three := call("a", "check", "missing file"), call("b", "check", "missing file"), call("c", "check", "missing file")
	path := filepath.Join(t.TempDir(), "events.jsonl")
	last := func(lines string) Turn {
		require.NoError(t, os.WriteFile(path, []byte(lines), 0600))
		turn, err := LastIn(path)
		require.NoError(t, err)
		return turn
	}
	turn := last(one + two + three)
	require.NotNil(t, turn.Loop)
	require.Equal(t, 3, turn.Loop.Count)
	raw, err := json.Marshal(turn.Loop)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "missing file")
	require.NotContains(t, string(raw), "check")
	for label, lines := range map[string]string{
		"same call id":     one + two + two,
		"success":          one + two + strings.ReplaceAll(three, "true", "false"),
		"different result": one + two + call("c", "check", "other"),
		"different input":  one + two + call("c", "other", "missing file"),
		"another turn":     one + two + "{\"type\":\"user\",\"message\":{\"content\":\"next\"}}\n" + three,
		"unpaired result":  one + two + strings.Replace(three, `"tool_use_id":"c"`, `"tool_use_id":"d"`, 1),
		"foreground wait":  strings.ReplaceAll(one+two+three, "check", "sleep 60"),
	} {
		require.Nil(t, last(lines).Loop, label)
	}
}
