package messaging

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// queue ls puts what may have reached the role apart from what did not, each under its own words, and lists a line
// typed into the role that has not landed.
func TestQueueLsSeparatesAttentionRequiredFromFailed(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	now := time.Now()

	failedLines(t, file, "dev", &shift.Sent{Line: "[dispatcher] T-3 look at this", At: now.Add(-2 * time.Minute)},
		shift.Failed{Line: "[dispatcher] refused line", Error: "tmux refused", At: now.Add(-time.Hour)},
		shift.Failed{Line: "[dispatcher] maybe there", Error: shift.UnclearTyping + " (tmux: timed out)", At: now.Add(-time.Hour)})

	out, _, err := zm(t, file, "queue", "ls")
	require.NoError(t, err)

	assert.Regexp(t, `typed +\[dispatcher\] T-3 look at this \(typed into its prompt \d\d-\d\d \d\d:\d\d, 2m ago, not landed yet`, out)
	assert.Regexp(t, `attention required \(may have reached dev; look before retrying.*--unclear.*\):\n +\[dispatcher\] maybe there \(typing broke and may have reached the pane`, out)
	assert.Regexp(t, `failed \(nothing reached dev; .*\):\n +\[dispatcher\] refused line \(tmux refused`, out)
	assert.Less(t, strings.Index(out, "attention required"), strings.Index(out, "failed ("), "the line to look at comes first")
}

// --json carries the kind of each failed line and the line in flight.
func TestQueueLsJSONCarriesTheKindOfEachFailedLine(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	now := time.Now()

	failedLines(t, file, "dev", &shift.Sent{Line: "typed a moment ago", At: now},
		shift.Failed{Line: "refused", Error: "tmux refused", At: now},
		shift.Failed{Line: "maybe there", Error: shift.UnclearEnded, At: now})

	out, _, err := zm(t, file, "queue", "ls", "--json")
	require.NoError(t, err)

	var qs []struct {
		Role   string `json:"role"`
		Sent   *struct{ Line string }
		Failed []struct {
			Line    string `json:"line"`
			Error   string `json:"error"`
			Unclear bool   `json:"unclear"`
		} `json:"failed"`
	}

	require.NoError(t, json.Unmarshal([]byte(out), &qs))
	require.Len(t, qs, 1)
	require.NotNil(t, qs[0].Sent)
	assert.Equal(t, "typed a moment ago", qs[0].Sent.Line)
	require.Len(t, qs[0].Failed, 2)
	assert.False(t, qs[0].Failed[0].Unclear)
	assert.Equal(t, "refused", qs[0].Failed[0].Line)
	assert.True(t, qs[0].Failed[1].Unclear)
	assert.Equal(t, shift.UnclearEnded, qs[0].Failed[1].Error)
}

// queue retry puts back the lines nothing reached and leaves the others, saying how many and why; --unclear puts back
// those too.
func TestQueueRetrySkipsLinesThatNeedAttentionUnlessAsked(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	now := time.Now()

	failedLines(t, file, "dev", nil,
		shift.Failed{Line: "refused", Error: "tmux refused", At: now},
		shift.Failed{Line: "maybe there", Error: shift.UnclearTyping, At: now})

	out, _, err := zm(t, file, "queue", "retry", "dev")
	require.NoError(t, err)
	assert.Contains(t, out, "dev: 1 lines back in the inbox")
	assert.Contains(t, out, "dev: 1 lines left failed: they may have reached the role")
	assert.Contains(t, out, "zmina --crew "+txt.QuoteArg(file)+" lines retry 'dev' --unclear")

	out, _, err = zm(t, file, "queue", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "inbox    refused")
	assert.Contains(t, out, "attention required")
	assert.NotContains(t, out, "failed (nothing reached")

	out, _, err = zm(t, file, "queue", "retry", "dev", "--unclear")
	require.NoError(t, err)
	assert.Contains(t, out, "dev: 1 lines back in the inbox")
	assert.NotContains(t, out, "left failed")

	out, _, err = zm(t, file, "queue", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "inbox    maybe there")
	assert.NotContains(t, out, "attention required")
}
