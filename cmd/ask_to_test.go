package cmd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
)

// zmina show names whom an ask is addressed to: a role when it has a to, the owner when it has none, as before.
func TestShowSaysWhomAnAskIsFor(t *testing.T) {
	file := testCrew(t, "  lead: {}\n  worker: {}\n")

	c, err := crew.Load(file)
	require.NoError(t, err)

	store := &asks.Store{Dir: c.Layout().Asks()}
	now := time.Now()

	_, err = store.Add(asks.Ask{Kind: asks.Decision, Text: "which source?", Rec: "the docs", Role: "worker", To: "lead"}, now)
	require.NoError(t, err)
	_, err = store.Add(asks.Ask{Kind: asks.Check, Text: "sign in", Role: "worker"}, now)
	require.NoError(t, err)

	out, _, err := zm(t, file, "show", "A-1")
	require.NoError(t, err)
	assert.Contains(t, out, "  decision for lead · ")
	assert.NotContains(t, out, "for the owner")

	out, _, err = zm(t, file, "show", "A-2")
	require.NoError(t, err)
	assert.Contains(t, out, "  check for the owner · ")
}
