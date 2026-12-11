package usage

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/task"
)

func TestFormerHoldsRequireTheSameConversationScope(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	file := filepath.Join(t.TempDir(), "crew.yaml")
	require.NoError(t, os.WriteFile(file, []byte("name: acme\nnamespace: /ns\nroles:\n  dispatcher: {}\n  dev: {was: [dev-2]}\n"), 0o600))
	c, err := crew.Load(file)
	require.NoError(t, err)
	from := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	h := cost.Hold{Task: "T-1", Role: "dev-2", From: from, To: from.Add(time.Hour)}
	join := func(ref task.Conversation) map[formerKey][]cost.Hold {
		return formerHolds(c, "alpha", []task.Task{{ID: h.Task, Conversations: []task.Conversation{ref}}}, cost.Ledger{Holds: []cost.Hold{h}})
	}
	ref := task.Conversation{Crew: c.Name, CrewPath: c.Path, Home: c.Namespace, Node: "alpha", Role: "dev", Runtime: "claude", Session: "one", LastObservedWork: from}
	assert.Equal(t, []cost.Hold{h}, join(ref)[formerKey{"dev", "one"}])
	for _, change := range []func(*task.Conversation){
		func(r *task.Conversation) { r.Crew = "beta" },
		func(r *task.Conversation) { r.CrewPath = "elsewhere" },
		func(r *task.Conversation) { r.Home = "other" },
		func(r *task.Conversation) { r.Node = "beta" },
		func(r *task.Conversation) { r.Role = "dispatcher" },
		func(r *task.Conversation) { r.Runtime = "codex" },
		func(r *task.Conversation) { r.Session = "" },
		func(r *task.Conversation) { r.LastObservedWork = from.Add(-time.Second) },
		func(r *task.Conversation) { r.LastObservedWork = h.To },
	} {
		r := ref
		change(&r)
		assert.Empty(t, join(r), "%+v", r)
	}
	h.Role = "dev-3"
	assert.Empty(t, join(ref), "no declared old name")
	h.Role, h.To = "dev-2", time.Time{}
	assert.Empty(t, join(ref), "no retained end to the old hold")
}
