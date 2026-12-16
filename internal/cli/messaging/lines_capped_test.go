package messaging

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/doctor"
	"github.com/iamnikolie/zmina/internal/shift"
)

// A line at the repeat limit can still need attention when the delivery queue is empty.
func TestLinesUnackedCappedWithEmptyQueues(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  qa: {}\n")
	c := mustCrew(t, file)
	l, err := shift.Lock(c.StateDir())
	require.NoError(t, err)
	first := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	l.Acks = map[string]*shift.Ack{
		"S-1": {ID: "S-1", Role: "dev", First: first, Last: first, Renotes: 3, Text: "check the draft"},
		"S-2": {ID: "S-2", Role: "dev", First: first, Last: first, Renotes: 2, Text: "one repeat left"},
		"S-3": {ID: "S-3", Role: "qa", First: first, Last: first, Renotes: 3, Text: "test the draft"},
	}
	require.NoError(t, l.Save())
	before, err := os.ReadFile(c.Layout().State())
	require.NoError(t, err)

	out, _, err := zm(t, file, "lines", "unacked", "--role", "dev", "--capped")
	require.NoError(t, err)
	assert.Contains(t, out, "S-1  dev")
	assert.Contains(t, out, "repeat limit reached")
	assert.Contains(t, out, "zmina lines show S-n")
	assert.NotContains(t, out, "S-2")
	assert.NotContains(t, out, "S-3")
	out, _, err = zm(t, file, "lines", "unacked", "--all", "--capped", "--json")
	require.NoError(t, err)
	var got []shift.Ack
	require.NoError(t, json.Unmarshal([]byte(out), &got))
	assert.Equal(t, []shift.Ack{*l.Acks["S-1"], *l.Acks["S-3"]}, got)
	out, _, err = zm(t, file, "lines", "unacked", "--role", "dispatcher", "--capped")
	require.NoError(t, err)
	assert.Contains(t, out, "no unacked line has reached the repeat limit")
	_, _, err = zm(t, file, "lines", "unacked", "--capped", "--brief")
	require.ErrorContains(t, err, "capped")

	st, err := shift.Read(c.StateDir())
	require.NoError(t, err)
	var warnings []string
	doctor.CheckUnacked(st, func(name, level, format string, args ...any) {
		warnings = append(warnings, name+" "+level+" "+fmt.Sprintf(format, args...))
	})
	require.Len(t, warnings, 2)
	assert.Contains(t, warnings[0], "state warn dev has 1 unacked line at the repeat limit")
	assert.Contains(t, warnings[1], "zmina lines unacked --capped --role qa")
	after, err := os.ReadFile(c.Layout().State())
	require.NoError(t, err)
	assert.Equal(t, before, after)
}
