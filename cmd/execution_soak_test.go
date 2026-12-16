//go:build slow

package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/execution"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/require"
)

// Rebuild the CLI and its shift at every call. Only persisted files carry the
// workflow across simulated hours, including both sides of the commit boundary.
func TestExecutionThreeDays(t *testing.T) {
	file := testCrew(t, "  dev: {}\n  qa: {}\n")
	dir := t.TempDir()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	calls := 0
	invoke := func(failure string, args ...string) string {
		t.Helper()
		calls++
		var out, stderr bytes.Buffer
		root := newRoot(&app{App: &cli.App{}, out: &out, err: &stderr, shiftSeams: func(s *shift.Shift) { s.Now = func() time.Time { return now } }})
		root.SetArgs(append([]string{"--crew", file}, args...))
		err := root.Execute()
		if failure == "" {
			require.NoError(t, err, "%v %s", args, stderr.String())
		} else {
			require.ErrorContains(t, err, failure)
		}
		return out.String()
	}
	invoke("", "task", "new", "dev", "Prepare a guide")
	invoke("", "todo", "add", "Pick a style")
	id := "T-1"
	invoke("", "execution", "save", id, "--cursor", "opened", "--next", "draft", "--watch", "A-1")
	status := func() execution.State {
		t.Helper()
		var st execution.State
		require.NoError(t, json.Unmarshal([]byte(invoke("", "execution", "replay", id, "--json")), &st))
		return st
	}
	receipt := filepath.Join(dir, "applied")
	gate := filepath.Join(dir, "ready")
	effect := []string{"execution", "run", id, "publish", "--", "sh", "-c", `test -f "$1" || exit 2; echo "$ZMINA_OPERATION_ID" >> "$2"; exit 1`, "adapter", gate, receipt}
	observation := filepath.Join(dir, "input")
	var op execution.Operation
	for hour := 0; hour <= 72; hour++ {
		if hour > 0 {
			now = now.Add(time.Hour)
		}
		switch hour {
		case 12:
			invoke("", "todo", "answer", "A-1", "short")
			invoke("review before resuming", "execution", "resume", id)
			invoke("A-1 changed", effect...)
			require.Empty(t, status().Operations)
			invoke("", "execution", "save", id, "--cursor", "reviewed", "--next", "write", "--revalidate")
		case 18:
			invoke("uncertain", effect...)
			require.NoFileExists(t, receipt)
			op = status().Operations["publish"]
		case 24:
			invoke("unknown outcome", effect...)
			invoke("", "execution", "reconcile", id, "publish", "absent", "--token", op.Token, "--evidence", "store empty")
			require.NoError(t, os.WriteFile(gate, nil, 0600))
			invoke("uncertain", effect...)
			invoke("matching", "execution", "reconcile", id, "publish", "absent", "--token", op.Token, "--evidence", "old observation")
			require.Equal(t, op.ID, status().Operations["publish"].ID)
		case 36:
			invoke("unknown outcome", effect...)
			got, err := os.ReadFile(receipt)
			require.NoError(t, err)
			require.Equal(t, op.ID+"\n", string(got))
			invoke("", "execution", "reconcile", id, "publish", "applied", "--token", status().Operations["publish"].Token, "--evidence", "found by ID")
			invoke("", effect...)
		case 48:
			invoke("", "task", "park", id, "--note", "check final delivery")
			invoke("", "later", "take", "1", "qa")
			id = "T-2"
			invoke("review before resuming", "execution", "resume", id)
			invoke("", "execution", "save", id, "--cursor", "transferred", "--next", "check", "--revalidate")
		}
		key := fmt.Sprintf("hour-%d", hour)
		require.NoError(t, os.WriteFile(observation, []byte(now.String()), 0600))
		invoke("", "execution", "observe", id, key, "--file", observation)
		if hour%6 == 0 && (hour < 18 || hour >= 36) {
			invoke("", "execution", "save", id, "--cursor", key, "--next", "monitor")
		}
		var resumed execution.State
		require.NoError(t, json.Unmarshal([]byte(invoke("", "execution", "resume", id, "--json")), &resumed))
		require.Equal(t, status(), resumed)
	}
	st := status()
	require.Len(t, st.Observations, 73)
	require.Equal(t, "hour-72", st.Checkpoint.Cursor)
	require.Equal(t, execution.Applied, st.Operations["publish"].Status)
	invoke("", "task", "done", id)
	data, err := os.ReadFile(receipt)
	require.NoError(t, err)
	require.Equal(t, op.ID+"\n", string(data))
	var j execution.Journal
	require.NoError(t, json.Unmarshal([]byte(invoke("", "execution", "replay", id, "--history")), &j))
	require.Equal(t, 72*time.Hour, j.Events[len(j.Events)-1].At.Sub(j.Events[0].At))
	t.Logf("72 simulated hours, %d fresh command invocations, %d events, 73 full replays compared, one externally observed effect", calls, st.Seq)
}
