//go:build slow

package cmd

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/require"
)

func TestCoordCycleAcrossCertifiedNodes(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")
	file, _ := nodeHome(t)
	peer := farBox(t, os.Getenv("HOME"), file)
	coordTask(t, file, task.Task{Role: "dispatcher", State: task.Waiting, On: "box/ops/T-1"})
	coordTask(t, peer, task.Task{Role: "dev", State: task.Waiting, On: "laptop/default/T-1", Asked: "unrelated private text"})
	out := coordRun(t, file, "coord", "waits", "--include", "box/ops", "--json")
	var graph coord.Graph
	require.NoError(t, json.Unmarshal([]byte(out), &graph))
	require.Empty(t, graph.Problems)
	require.Len(t, graph.Sources, 2)
	require.Len(t, graph.Cycles, 1)
	require.NotContains(t, out, "private")
	require.Empty(t, outboxBodies(t))
}
