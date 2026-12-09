package antigravity

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEachTurnsUsageIsJournaledOnTheModelItRanOn(t *testing.T) {
	r, _, _ := testRunner(t)
	r.o.Role, r.o.Name = "dev#2", "zm-dev-2"
	require.NoError(t, r.openSession(""))
	respond(t, r, `{"sessionId":"s1","models":{"currentModelId":"gemini-4-neon-high"}}`)

	require.NoError(t, r.input("[zmina] T-1 ready"))
	respond(t, r, `{"stopReason":"end_turn","usage":{"inputTokens":9430,"outputTokens":862,"cachedReadTokens":0,
		"cachedWriteTokens":0,"thoughtTokens":860,"totalTokens":10292}}`)
	require.NoError(t, r.input("again"))
	respond(t, r, `{"stopReason":"end_turn","usage":{"inputTokens":3154,"outputTokens":23,"cachedReadTokens":7216,
		"cachedWriteTokens":0,"thoughtTokens":21,"totalTokens":10393}}`)
	require.NoError(t, r.input("no usage"))
	respond(t, r, `{"stopReason":"end_turn"}`)

	turns, err := r.o.Registry.UsageSessions(time.Time{})
	require.NoError(t, err)
	require.Len(t, turns, 2, "a turn agy gave no usage is not journaled")

	first, second := turns[0], turns[1]
	assert.Equal(t, "s1", first.Session)
	assert.Equal(t, "dev#2", first.Role)
	assert.Equal(t, "dev", first.Group)
	assert.Equal(t, "gemini-4-neon-high", first.Model)
	assert.Equal(t, "gemini-4-neon", first.Message.Model, "priced under its family")
	assert.Equal(t, "/work", first.Message.Cwd)
	assert.Equal(t, registry.TriggerNotice, first.Message.Trigger, "what started the turn is kept: a zmina notice")
	assert.Equal(t, registry.TriggerOwner, second.Message.Trigger, "the owner's own line")
	assert.Equal(t, 9430, first.Message.Input)
	assert.Equal(t, 862, first.Message.Output, "the thinking is in the output already, never added twice")
	assert.Equal(t, 0, first.Message.Read)
	assert.Equal(t, 3154, second.Message.Input)
	assert.Equal(t, 7216, second.Message.Read)
	assert.NotEqual(t, first.Message.ID, second.Message.ID)
	assert.False(t, first.Message.At.After(second.Message.At))

	later, err := r.o.Registry.UsageSessions(second.Message.At.Add(time.Nanosecond))
	require.NoError(t, err)
	assert.Empty(t, later, "turns before the time asked are left out")
}

func TestASeatsModelIsTheOneItSet(t *testing.T) {
	r, _, _ := testRunner(t)
	r.o.Model = "claude-sonnet-5-5-low"
	require.NoError(t, r.openSession(""))
	respond(t, r, `{"sessionId":"s1","models":{"currentModelId":"gemini-4-neon-high"}}`)
	assert.Equal(t, "gemini-4-neon-high", r.model, "until agy took the seat's model")
	respond(t, r, `{}`)
	assert.Equal(t, "claude-sonnet-5-5-low", r.model)
}

func TestSavingATurnTwiceKeepsOne(t *testing.T) {
	reg := Registry{Dir: t.TempDir()}
	u := Usage{Session: "s1", Turn: "t1", Role: "dev", Model: "gemini-4-carbon-high", Tokens: Tokens{Input: 10, Output: 5},
		Message: registry.Message{At: time.Now()}}
	require.NoError(t, reg.SaveUsage(u))
	u.Tokens.Input = 99
	require.NoError(t, reg.SaveUsage(u))

	turns, err := reg.UsageSessions(time.Time{})
	require.NoError(t, err)
	require.Len(t, turns, 1)
	assert.Equal(t, 10, turns[0].Message.Input)

	files, _ := filepath.Glob(filepath.Join(reg.Dir, "usage", "*", "*.json"))
	require.Len(t, files, 1)
	st, err := os.Stat(files[0])
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())

	assert.Error(t, reg.SaveUsage(Usage{Turn: "t1"}), "no session")
	assert.Error(t, reg.SaveUsage(Usage{Session: "s1", Turn: "t2", Tokens: Tokens{Output: -1}}))
}

func TestCacheWritesByFamily(t *testing.T) {
	reg := Registry{Dir: t.TempDir()}
	at := time.Now()
	require.NoError(t, reg.SaveUsage(Usage{Session: "s1", Turn: "1", Model: "gemini-4-hydrogen-low", Tokens: Tokens{Input: 10, Write: 4, Output: 1},
		Message: registry.Message{At: at}}))
	require.NoError(t, reg.SaveUsage(Usage{Session: "s1", Turn: "2", Model: "claude-opus-5-5-high", Tokens: Tokens{Input: 10, Write: 4, Output: 1},
		Message: registry.Message{At: at.Add(time.Second)}}))

	turns, err := reg.UsageSessions(time.Time{})
	require.NoError(t, err)
	require.Len(t, turns, 2)
	assert.Equal(t, 4, turns[0].Message.Write, "Gemini: one write rate")
	assert.Zero(t, turns[0].Message.Write5m)
	assert.Equal(t, "claude-opus-5-5", turns[1].Message.Model)
	assert.Equal(t, 4, turns[1].Message.Write5m, "Claude: the API's default five-minute cache")
	assert.Zero(t, turns[1].Message.Write)
}

func TestPriceModel(t *testing.T) {
	for id, want := range map[string]string{
		"gemini-4-neon-high":            "gemini-4-neon",
		"gemini-4-neon-xhigh":           "gemini-4-neon",
		"gemini-4-carbon-medium":        "gemini-4-carbon",
		"gemini-4-hydrogen-low":         "gemini-4-hydrogen",
		"gemini-pro-orchestrator":       "gemini-4-carbon",
		"gemini-pro-orchestrator-neon":  "gemini-4-neon",
		"gemini-pro-orchestrator-argon": "gemini-4-argon",
		"claude-opus-5-5-low":           "claude-opus-5-5",
		"claude-sonnet-5-5-high":        "claude-sonnet-5-5",
		"gemini-4-neon":                 "gemini-4-neon",
		"":                              "",
	} {
		assert.Equal(t, want, PriceModel(id), id)
	}
}
