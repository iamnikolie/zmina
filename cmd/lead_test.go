package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/shift"
)

// zmina ls folds the workers under their lead: right after it, indented in a table, saying whom they work under in the
// down line; --json keeps the file's order and has each worker's lead.
func TestLsFoldsWorkersUnderTheirLead(t *testing.T) {
	file := testCrew(t, "  alpha:\n    lead: research-lead\n  dev:\n  research-lead:\n  researcher:\n    lead: research-lead\n")

	out, _, err := zm(t, file, "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "down: dispatcher, dev, research-lead, alpha (under research-lead), researcher (under research-lead)\n")

	for _, args := range [][]string{{"ls", "--wide"}, {"ls", "--all"}} {
		out, _, err := zm(t, file, args...)
		require.NoError(t, err)

		assert.Contains(t, out, "research-lead ", args)
		assert.Regexp(t, `research-lead .*\n└ alpha .*\n└ researcher `, out, args)
	}

	js, _, err := zm(t, file, "ls", "--json")
	require.NoError(t, err)

	var views []shift.View

	require.NoError(t, json.Unmarshal([]byte(js), &views))

	lead := map[string]string{}
	order := []string{}

	for _, v := range views {
		lead[v.Role] = v.Lead
		order = append(order, v.Role)
	}

	assert.Equal(t, []string{"dispatcher", "alpha", "dev", "research-lead", "researcher"}, order, "--json keeps the file's order")
	assert.Equal(t, map[string]string{"dispatcher": "", "alpha": "research-lead", "dev": "", "research-lead": "", "researcher": "research-lead"}, lead)
}

// A crew file without lead: lists as before: no mark, no indent.
func TestLsWithoutLeadsIsUnchanged(t *testing.T) {
	file := testCrew(t, "  dev:\n  ops:\n")

	out, _, err := zm(t, file, "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "down: dispatcher, dev, ops\n")
	assert.NotContains(t, out, "under")
	assert.NotContains(t, out, "└")
}
