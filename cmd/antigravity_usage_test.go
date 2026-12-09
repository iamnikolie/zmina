package cmd

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/antigravity"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An Antigravity seat's turns come from its bridge's usage journal: priced at Gemini's rates, or Claude's for a
// claude-* model agy runs, and given to the task the role holds.
func TestAntigravityUsageIsPricedAndGivenToTheTask(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	crewFile := testCrew(t, "  dev:\n    runtime: antigravity\n    model: gemini-4-neon-high\n")
	_, _, err := zm(t, crewFile, "task", "new", "dev", "fix", "login")
	require.NoError(t, err)

	reg := antigravity.Registry{Dir: filepath.Join(filepath.Dir(crewFile), "antigravity")}
	at := time.Now().Add(time.Second)
	// $3 × 0.1 + $0.15 × 0.02 + $15 × 0.001 = $0.318
	require.NoError(t, reg.SaveUsage(antigravity.Usage{Session: "s1", Turn: "1", Role: "dev", Group: "dev", Model: "gemini-4-neon-high",
		Tokens:  antigravity.Tokens{Input: 100_000, Read: 20_000, Output: 1000, Thought: 900, Total: 121_000},
		Message: registry.Message{At: at, Cwd: "/work", Trigger: registry.TriggerHandoff}}))
	// $2 × 0.01 + $0.10 × 0.1 + $10 × 0.001 + $2.50 × 0.001 = $0.0425
	require.NoError(t, reg.SaveUsage(antigravity.Usage{Session: "s1", Turn: "2", Role: "dev", Group: "dev", Model: "claude-sonnet-5-5-low",
		Tokens:  antigravity.Tokens{Input: 10_000, Read: 100_000, Write: 1000, Output: 1000, Total: 112_000},
		Message: registry.Message{At: at.Add(time.Second), Cwd: "/work", Trigger: registry.TriggerOwner}}))

	out, _, err := zm(t, crewFile, "usage", "--json")
	require.NoError(t, err)

	var rep usageReport
	require.NoError(t, json.Unmarshal([]byte(out), &rep))
	require.Len(t, rep.Rows, 1)
	assert.Equal(t, "dev", rep.Rows[0].Key)
	assert.Equal(t, 2, rep.Total.Turns)
	assert.InDelta(t, .3605, rep.Total.Cost, 1e-9)
	assert.Empty(t, rep.Missing, "every model agy ran is priced")

	out, _, err = zm(t, crewFile, "usage", "--by", "model")
	require.NoError(t, err)
	assert.Contains(t, out, "gemini-4-neon")
	assert.Contains(t, out, "claude-sonnet-5-5")

	out, _, err = zm(t, crewFile, "task", "show", "1")
	require.NoError(t, err)
	assert.Contains(t, out, "cost: $0.360 API-equivalent · 2 turns · gemini-4-neon 88% · sonnet-5.5 12%")
}
