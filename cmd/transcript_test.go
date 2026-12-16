package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/transcript"
)

const transcriptSID = "5c1e0d2a-3b4c-4d5e-8f60-718293a4b5c6"

// roamWorld is a moveWorld whose crew also has a role placed on both nodes, the crew file the same on both, with a conversation of that
// role on alpha.
func roamWorld(t *testing.T) *moveWorld {
	t.Helper()

	w := newMoveWorld(t, "alpha")

	for _, node := range []string{"alpha", "beta"} {
		raw, err := os.ReadFile(w.file(node))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(w.file(node), []byte(strings.TrimRight(string(raw), "\n")+
			"\n  roam: {place: [alpha, beta], dir: ~/work/acme}\n"), 0o600))
	}

	// claude names its project folder, and the cwd of its lines, by the real path of its directory.
	realAlpha := transcript.RealDir(w.repo("alpha"))
	proj, err := transcript.ProjectDir(filepath.Join(w.homes["alpha"], "ns"), realAlpha)
	require.NoError(t, err)

	var body strings.Builder
	for i := range 3 {
		raw, err := json.Marshal(map[string]any{"type": "user", "sessionId": transcriptSID, "cwd": realAlpha,
			"message": map[string]any{"role": "user", "content": fmt.Sprintf("line %d", i)}})
		require.NoError(t, err)
		body.Write(raw)
		body.WriteByte('\n')
	}

	require.NoError(t, os.MkdirAll(filepath.Join(proj, transcriptSID, "subagents"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(proj, transcriptSID+".jsonl"), []byte(body.String()), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(proj, transcriptSID, "subagents", "agent-a1.jsonl"), []byte(body.String()), 0o600))

	return w
}

// sendAs runs sendTranscript of role name as alpha, to node.
func (w *moveWorld) sendAs(name, node string) (res mesh.TranscriptResult, err error) {
	w.t.Helper()

	w.as("alpha", func() {
		a := w.ownerApp(io.Discard, io.Discard)
		a.CrewFile = w.file("alpha")

		var cr *crew.Crew

		cr, err = crew.Load(w.file("alpha"))
		if err != nil {
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		res, err = a.SendTranscript(ctx, w.nodes["alpha"], cr, name, node, transcriptSID, cli.NewTransfer(), "")
	})

	return res, err
}

// A role placed on both nodes takes its conversation from alpha to beta: placed under beta's namespace for beta's working directory,
// with the cwd of its lines rewritten, and nothing deleted on alpha.
func TestTranscriptTravelsToTheOtherPlaceOfItsRole(t *testing.T) {
	w := roamWorld(t)

	res, err := w.sendAs("roam", "beta")
	require.NoError(t, err)
	require.True(t, res.Placed)

	realBeta := transcript.RealDir(w.repo("beta"))
	proj, err := transcript.ProjectDir(filepath.Join(w.homes["beta"], "ns"), realBeta)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(proj, transcriptSID+".jsonl"), res.Path)

	placed, err := os.ReadFile(res.Path)
	require.NoError(t, err)
	assert.Contains(t, string(placed), `"cwd":"`+realBeta+`"`)
	assert.NotContains(t, string(placed), "alpha-home")
	assert.FileExists(t, filepath.Join(proj, transcriptSID, "subagents", "agent-a1.jsonl"))

	src, err := transcript.ProjectDir(filepath.Join(w.homes["alpha"], "ns"), transcript.RealDir(w.repo("alpha")))
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(src, transcriptSID+".jsonl"), "the source keeps its copy")

	// The stage keeps the receipt only.
	stage, err := os.ReadDir(filepath.Join(w.homes["beta"], ".zmina", "ops", "transcripts"))
	require.NoError(t, err)

	for _, e := range stage {
		assert.False(t, strings.HasSuffix(e.Name(), ".part"), e.Name())
	}
}

// A conversation goes only between two places of a Claude role that is not the dispatcher, and only to a node that said crew_sync.
func TestTranscriptRefusals(t *testing.T) {
	w := roamWorld(t)

	for _, c := range []struct{ role, node, says string }{
		{"dev", "beta", "placed on alpha"},
		{"dispatcher", "beta", "dispatcher"},
		{"roam", "alpha", "to itself"},
		{"roam", "gamma", "does not list both"},
		{"nobody", "beta", "no role"},
	} {
		_, err := w.sendAs(c.role, c.node)
		require.ErrorContains(t, err, c.says, c.role+" to "+c.node)
	}

	w.meet(false)

	_, err := w.sendAs("roam", "beta")
	require.ErrorContains(t, err, "crew_sync")
}

// The node that takes a conversation checks the sender is a place of the role too: a chunk from a node that is not is refused, and
// nothing is staged.
func TestLocalTranscriptRefusesASenderThatIsNoPlaceOfTheRole(t *testing.T) {
	w := roamWorld(t)

	var err error

	w.as("beta", func() {
		a := w.peerApp()
		_, err = cockpit.Services(a.App).Transcript(mesh.TranscriptCall{Node: "alpha", Crew: "ops", Role: "dev", Session: transcriptSID,
			Transfer: "tr-0123456789ab", SHA256: strings.Repeat("a", 64), Size: 10, Data: []byte("x")})
	})

	require.ErrorContains(t, err, "placed on")
	assert.NoDirExists(t, filepath.Join(w.homes["beta"], ".zmina", "ops", "transcripts"))
}
