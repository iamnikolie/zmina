package checkup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/pass"
	"github.com/iamnikolie/zmina/internal/recovery"
	"github.com/stretchr/testify/require"
)

func TestRecoveryReportAndCandidateReplayAreReadOnly(t *testing.T) {
	file := testCrew(t, "  dev:\n    boot: hello\n")
	c, err := crew.Load(file)
	require.NoError(t, err)
	history := cli.EventLog(c)
	now := time.Now()
	for _, e := range []events.Event{
		{TS: now.Add(-30 * time.Minute), Role: "dispatcher", Event: "told", Detail: "[zmina] dev: idle for 20m, holds T-1 open, waiting on nothing"},
		{TS: now.Add(-29 * time.Minute), Role: "dev", Event: "recovery-nudge", Task: "T-1"},
		{TS: now.Add(-10 * time.Minute), Role: "dev", Event: "task", Task: "T-1", Detail: "done"},
	} {
		require.NoError(t, history.Add(e))
	}
	before, err := os.ReadFile(history.Path)
	require.NoError(t, err)
	out, _, err := zm(t, file, "recovery", "--within", "20m", "--json")
	require.NoError(t, err)
	var report recovery.Analysis
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	require.Equal(t, []recovery.Tally{{Kind: "nudge", Progress: 1}}, report.Totals)
	candidate := filepath.Join(t.TempDir(), "candidate.yaml")
	require.NoError(t, os.WriteFile(candidate, []byte("dispatch:\n  orders:\n    - id: try-idle\n      when: {notice: idle-holding}\n      do: {tell: 'try another approach'}\n"), 0600))
	out, _, err = zm(t, file, "recovery", "replay", "--candidate", candidate, "--json")
	require.NoError(t, err)
	var replay pass.ReplayReport
	require.NoError(t, json.Unmarshal([]byte(out), &replay))
	require.Equal(t, 1, replay.Changed)
	require.Equal(t, 1, replay.Candidate.Steps[pass.OpTell])
	for _, invalid := range []string{"dispatch: {unknown: 1}", "dispatch: {limits: {nudges: 9}}", "dispatch: {}\n---\ndispatch: {}"} {
		require.NoError(t, os.WriteFile(candidate, []byte(invalid), 0600))
		_, _, err = zm(t, file, "recovery", "replay", "--candidate", candidate)
		require.Error(t, err)
	}
	after, err := os.ReadFile(history.Path)
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.NoFileExists(t, filepath.Join(c.StateDir(), "state.json"))
	require.NoFileExists(t, filepath.Join(c.StateDir(), "pass", "rungs.json"))
}
