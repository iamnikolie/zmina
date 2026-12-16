package spending

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/usage"
)

// An old dev-2 session and dev#2 today have the same title. Only the recorded session and its held
// window are evidence, and a second task in that conversation still makes the turn shared.
func TestUsageFormerRoleConversation(t *testing.T) {
	file := testCrew(t, "  dev: {was: [dev-2, dev-3]}\n")
	c := mustCrew(t, file)
	title := c.Roles["dev"].Session + "-2"
	projects := filepath.Join(c.Namespace, "projects", "-acme")
	usageWrite(t, filepath.Join(projects, "first.jsonl"), usageSession(title, "m1", "m2", "m3", "m4", "m5"))
	usageWrite(t, filepath.Join(projects, "reused.jsonl"), usageSession(title, "m6", "m7"))
	home, err := filepath.EvalSymlinks(c.Namespace)
	require.NoError(t, err)
	st := &task.Store{Dir: c.Layout().Tasks()}
	log := &events.Log{Path: c.Layout().Events()}
	at := func(minute int) time.Time { return time.Date(2026, 3, 10, 12, minute, 0, 0, time.UTC) }
	for _, tc := range []struct {
		id, session, role  string
		from, to, observed int
	}{
		{"T-1", "first", "dev-2", 1, 4, 1},
		{"T-2", "first", "dev-2", 2, 3, 2},
		{"T-3", "other", "dev-3", 1, 4, 1},
		{"T-4", "first", "dev-2", 1, 4, 4},
	} {
		require.NoError(t, st.Put(task.Task{ID: tc.id, Role: tc.role, State: task.Done, Created: at(tc.from), Updated: at(tc.to),
			Conversations: []task.Conversation{{Crew: c.Name, CrewPath: c.Path, Role: tc.role, Runtime: "claude",
				Home: home, Session: tc.session, LastObservedWork: at(tc.observed)}}}))
		require.NoError(t, log.Add(events.Event{TS: at(tc.from), Role: tc.role, Event: "task", Task: tc.id, Detail: "new: check acme"}))
		require.NoError(t, log.Add(events.Event{TS: at(tc.to), Role: tc.role, Event: "task", Task: tc.id, Detail: "done"}))
	}

	raw, _, err := zm(t, file, "usage", "--json", "--by", "task", "--since", "3650d")
	require.NoError(t, err)
	var report usage.Report
	require.NoError(t, json.Unmarshal([]byte(raw), &report))
	got := map[string]int{}
	for _, row := range report.Rows {
		got[row.Key] = row.Turns
	}
	assert.Equal(t, map[string]int{"T-1": 2, "shared T-1+T-2": 1, cost.Untasked: 4}, got)
	assert.Equal(t, 7, report.Total.Turns)
	assert.InDelta(t, 0.080016*7, report.Total.Cost, 1e-9)
}
