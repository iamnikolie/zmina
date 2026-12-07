package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/mesh"
)

// TestLineForAnUnknownNode: a line for a node that is not in the address book is refused before anything is queued,
// by send, its old name, a report and an alarm; one already in the outbox is said to be stuck and dropped by hand.
func TestLineForAnUnknownNode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZMINA_ROLE", "")

	crewText := "namespace: " + filepath.Join(home, "ns") + "\ndir: " + home +
		"\nclaude: /usr/bin/true\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n  dev:\n    boot: hello\n"
	def := filepath.Join(home, ".zmina", "crew.yaml")

	require.NoError(t, os.MkdirAll(filepath.Dir(def), 0o700))
	require.NoError(t, os.WriteFile(def, []byte(crewText), 0o600))

	_, _, err := zm(t, def, "node", "init", "--name", "laptop", "--owner")
	require.NoError(t, err)
	_, _, err = zm(t, def, "node", "peer", "add", "box", "--cmd", "false")
	require.NoError(t, err)

	const refusal = "no node nowhere in this node's address book, so the line would wait in the outbox and never leave; " +
		"nothing is queued. Nodes: laptop (this node), box; crews here: default."

	for _, args := range [][]string{
		{"tell", "nowhere", "hi"},
		{"tell", "nowhere/ops", "hi"},
		{"tell", "nowhere/ops", "--report-key", "status", "ready"},
		{"remind", "+1h", "look", "--to", "nowhere"},
	} {
		_, _, err = zm(t, def, args...)
		require.ErrorContains(t, err, refusal, "%v", args)
	}

	// A name that is no node, crew or role stays send's own refusal: nothing is queued either way.
	_, _, err = zm(t, def, "send", "nowhere", "hi")
	require.Error(t, err)

	me, err := mesh.Open(filepath.Join(home, ".zmina", "mesh"))
	require.NoError(t, err)

	out, err := me.Outbox()
	require.NoError(t, err)
	require.Empty(t, out, "nothing was queued")

	// One written before the refusal, as an older zmina left it, and one for a peer.
	queue := func(to, body string) mesh.Envelope {
		addr, err := mesh.ParseAddress(to)
		require.NoError(t, err)

		e, err := me.NewEnvelope("default", addr, body, time.Now())
		require.NoError(t, err)
		require.NoError(t, me.Queue(e))

		return e
	}

	lost := queue("nowhere", "for a node that is none")
	other := queue("nowhere/ops", "and another")
	kept := queue("box/ops", "for a peer")

	said, _, err := zm(t, def, "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, said, "waits: laptop/default → nowhere, since ")
	assert.Contains(t, said, ": for a node that is none [stuck: no node nowhere in the address book; to drop it: zmina node drop "+lost.ID+"]")
	assert.Regexp(t, regexp.MustCompile(`(?m)→ box/ops, since .+: for a peer$`), said, "a line for a peer just now is not stuck")

	said, _, err = zm(t, def, "doctor")
	_ = err
	assert.Contains(t, said, "2 line(s) wait in the outbox and will not leave: no node nowhere in the address book")

	// A role that is not the dispatcher drops nothing; the dispatcher its crew's own lines; the hand any.
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, def, "node", "drop", lost.ID)
	require.ErrorContains(t, err, "the owner drops any line, a crew's dispatcher the lines its crew wrote")

	t.Setenv("ZMINA_ROLE", "dispatcher")

	said, _, err = zm(t, def, "node", "drop", lost.ID)
	require.NoError(t, err)
	assert.Contains(t, said, "dropped "+lost.ID+": laptop/default → nowhere")

	t.Setenv("ZMINA_ROLE", "")

	// A Codex session with no role, while the state does not read, cannot be told from a seat: never the owner.
	statePath := filepath.Join(home, ".zmina", "state.json")
	saved, readErr := os.ReadFile(statePath)
	require.NoError(t, os.WriteFile(statePath, []byte(`{"version":999}`), 0o600))
	t.Setenv("CODEX_THREAD_ID", "thread-fixture")

	_, _, err = zm(t, def, "node", "drop", other.ID)
	require.ErrorContains(t, err, "zmina node drop of any line is the owner's")

	left, err := me.Outbox()
	require.NoError(t, err)
	require.Len(t, left, 2, "nothing dropped on an identity that does not read")

	t.Setenv("CODEX_THREAD_ID", "")

	if readErr == nil {
		require.NoError(t, os.WriteFile(statePath, saved, 0o600))
	} else {
		require.NoError(t, os.Remove(statePath))
	}

	_, _, err = zm(t, def, "node", "drop", lost.ID)
	require.ErrorContains(t, err, "no envelope "+lost.ID+" in the outbox")
	_, _, err = zm(t, def, "node", "drop")
	require.ErrorContains(t, err, "name the envelopes")
	_, _, err = zm(t, def, "node", "drop", kept.ID, "--to", "box")
	require.ErrorContains(t, err, "not both")
	_, _, err = zm(t, def, "node", "drop", "--to", "elsewhere")
	require.ErrorContains(t, err, "nothing waits for elsewhere")

	said, _, err = zm(t, def, "node", "drop", "--to", "nowhere")
	require.NoError(t, err)
	assert.Contains(t, said, "dropped "+other.ID)

	out, err = me.Outbox()
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, kept.ID, out[0].ID)
	assert.FileExists(t, filepath.Join(home, ".zmina", "mesh", "dropped", lost.ID+".json"))
	assert.FileExists(t, filepath.Join(home, ".zmina", "mesh", "dropped", other.ID+".json"))
}
