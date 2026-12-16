package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The restarts usage counts say how they ended, where the rotation records tell: matched by role, reason and the time of the start;
// a restart with no record is counted as such, and a crew with none is unchanged.
func TestUsageSplitsRestartsByOutcome(t *testing.T) {
	crewFile := testCrew(t, "  dev:\n  backend:\n")
	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	now := time.Now()
	log := cli.EventLog(c)

	for _, e := range []events.Event{
		{TS: now.Add(-3 * time.Hour), Role: "dev", Event: "restarted", Task: "T-1", Detail: "context 262k over restart_at 250k; note T-1 aa"},
		{TS: now.Add(-2 * time.Hour), Role: "dev", Event: "restarted", Task: "T-1", Detail: "context 262k over restart_at 250k; note T-1 bb"},
		{TS: now.Add(-1 * time.Hour), Role: "dev#2", Event: "restarted", Task: "T-2", Detail: "idle 51m at 140k, near restart_idle 1h; note T-2 cc"},
		{TS: now.Add(-30 * time.Minute), Role: "backend", Event: "restarted", Task: "T-3", Detail: "context 300k over restart_at 250k; note T-3 dd"},
	} {
		require.NoError(t, log.Add(e))
	}

	closed := func(id, outcome string, at time.Time) string {
		return fmt.Sprintf(`{"id":%q,"at":%q,"phase":"closed","outcome":%q}`, id, at.UTC().Format(time.RFC3339Nano), outcome)
	}

	// dev: one rebuilt, one lost, each started with its event; dev#2: one still open; backend: no record.
	rotationRecord(t, crewFile, "dev", append(append(
		rotationLinesAt("r1", "dev", "restart_at", "context 262k over restart_at 250k", now.Add(-3*time.Hour)),
		closed("r1", "rebuilt", now.Add(-3*time.Hour+time.Minute))),
		append(rotationLinesAt("r2", "dev", "restart_at", "context 262k over restart_at 250k", now.Add(-2*time.Hour)),
			closed("r2", "lost", now.Add(-2*time.Hour+10*time.Minute)))...)...)
	rotationRecord(t, crewFile, "dev#2", rotationLinesAt("r3", "dev#2", "restart_idle", "idle 51m at 140k, near restart_idle 1h", now.Add(-time.Hour))...)

	out, _, err := zm(t, crewFile, "usage")
	require.NoError(t, err)
	assert.Contains(t, out, "Restarted fresh 4 times: dev 3 (context 2, idle 1; rebuilt 1, lost 1, open 1), backend 1 (context 1, idle 0).", out)

	out, _, err = zm(t, crewFile, "usage", "--json")
	require.NoError(t, err)

	var report usage.Report
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Len(t, report.Restarts, 4)

	got := map[string]string{}
	for _, r := range report.Restarts {
		got[r.Task+r.Why[:4]] = r.Outcome
	}

	assert.Equal(t, "lost", got["T-1cont"], "the later of the two, the one the later record is of")
	assert.Equal(t, "open", got["T-2idle"])
	assert.Empty(t, got["T-3cont"])
}

// doctor says of a rotation open for over an hour, which nothing is following; of a younger one, a closed one and a compact it
// says nothing.
func TestDoctorSaysOfARotationOpenTooLong(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  lead: {}\n  sage: {}\n")

	out, _, _ := zm(t, file, "doctor")
	assert.NotContains(t, out, "rotations")

	now := time.Now()
	rotationRecord(t, file, "dev", rotationLinesAt("old00001", "dev", "restart_at", "context 262k over restart_at 250k", now.Add(-80*time.Minute))...)
	rotationRecord(t, file, "lead", rotationLinesAt("new00002", "lead", "restart_at", "context 262k over restart_at 250k", now.Add(-20*time.Minute))...)
	rotationRecord(t, file, "sage", rotationLinesAt("cmp00003", "sage", "compact", "context 200k over 150k", now.Add(-5*time.Hour))...)

	out, _, _ = zm(t, file, "doctor")
	assert.Contains(t, out, "warn  rotations dev: rotation old00001 (restart_at) has been open for 1h, started: ")
	assert.Contains(t, out, "was not confirmed to have its context, and the role may be at work in it; zmina sys rotation show dev")

	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, " rotations ") {
			assert.NotContains(t, line, "abort", "nothing destructive is hinted at: the role may be at work")
			assert.NotContains(t, line, "--resume")
		}
	}

	assert.NotContains(t, out, "new00002")
	assert.NotContains(t, out, "cmp00003")

	path := filepath.Join(filepath.Dir(file), "rotations", "dev.jsonl")
	before, err := os.ReadFile(path)
	require.NoError(t, err)

	_, _, _ = zm(t, file, "doctor")

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(before), string(after), "doctor writes nothing")
	assert.False(t, strings.Contains(string(after), "closed"))
}
