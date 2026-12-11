//go:build slow

package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/iamnikolie/zmina/internal/execution"
	"github.com/stretchr/testify/require"
)

func TestExecutionEffectsCompensateAndReconcile(t *testing.T) {
	c := testCrew(t, "  dev: {}\n")
	dir := t.TempDir()
	file := filepath.Join(dir, "calls")
	do := func(args ...string) string { t.Helper(); o, _, e := zm(t, c, args...); require.NoError(t, e); return o }
	do("task", "new", "dev", "Deliver a local artifact")
	do("execution", "save", "1", "--cursor", "ready", "--next", "store")
	effect := []string{"execution", "run", "1", "write", "--", "sh", "-c", `echo "$ZMINA_OPERATION_ID" >> "$1"; echo recorded`, "adapter", file}
	var op execution.Operation
	first := do(effect...)
	require.NoError(t, json.Unmarshal([]byte(first), &op))
	require.Equal(t, execution.Applied, op.Status)
	require.Equal(t, "recorded\n", op.Output)
	require.Equal(t, first, do(effect...))
	_, _, err := zm(t, c, "execution", "run", "1", "write", "--", "sh", "-c", "exit 1")
	require.ErrorContains(t, err, "different operation")
	undo := []string{"execution", "undo", "1", "write", "--receipt", op.Receipt, "--", "sh", "-c", `echo "undo:$ZMINA_UNDO_OF" >> "$1"`, "adapter", file}
	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err = zm(t, c, undo...)
	require.ErrorContains(t, err, "owner")
	t.Setenv("ZMINA_ROLE", "")
	require.Equal(t, do(undo...), do(undo...))
	_, _, err = zm(t, c, effect...)
	require.ErrorContains(t, err, "compensated")
	fail := []string{"execution", "run", "1", "ambiguous", "--", "sh", "-c", `echo applied >> "$1"; exit 1`, "adapter", file}
	_, _, err = zm(t, c, fail...)
	require.ErrorContains(t, err, "uncertain")
	_, _, err = zm(t, c, fail...)
	require.ErrorContains(t, err, "unknown outcome")
	_, _, err = zm(t, c, "task", "done", "1")
	require.ErrorContains(t, err, "unknown outcome")
	var st execution.State
	require.NoError(t, json.Unmarshal([]byte(do("execution", "replay", "1", "--json")), &st))
	require.Equal(t, "ambiguous", st.Uncertain())
	token := st.Operations["ambiguous"].Token
	resolve := []string{"execution", "reconcile", "1", "ambiguous", "applied", "--token", token, "--evidence", "verified with provider"}
	require.Equal(t, do(resolve...), do(resolve...))
	require.Contains(t, do(fail...), "verified with provider")
	do("task", "done", "1")
	require.Contains(t, do("execution", "replay", "1"), "replay verified")
	got, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, op.ID+"\nundo:"+op.ID+"\napplied\n", string(got))
}
