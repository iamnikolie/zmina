package todolist

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
)

// The fields only pushes and plugins read are exported for them, and never reach the JSON (todo ls --json, the page).
func TestItemJSONKeepsInternalFieldsOut(t *testing.T) {
	it := Item{ID: "A-1", Kind: "decision", Created: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), ByAlarm: true, Class: "decide",
		Named: "a title", Action: &asks.Action{Node: "beta"}}

	raw, err := json.Marshal(it)
	require.NoError(t, err)

	assert.JSONEq(t, `{"id":"A-1","kind":"decision","text":"","created":"2026-01-02T03:04:05Z"}`, string(raw))
}
