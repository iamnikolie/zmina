package spending

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/usage"
)

// A peer that did not know its own name when it answered usage --cells (no node of its own on that machine) leaves every row's node
// empty: this side puts the peer's name on each kind of row, so that none of them is read as another node's or as no node's.
func TestPeerUsageNamesThePeerOnEveryKindOfRow(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	answer, err := json.Marshal(usage.PeerCells{
		Cells:          []cost.Cell{{Crew: "acme", Role: "dev"}},
		Restarts:       []usage.Restart{{Crew: "acme", Role: "dev"}},
		Lessons:        []usage.Lesson{{Crew: "acme"}},
		Fills:          []usage.Fill{{Crew: "acme", Role: "dev"}},
		Stretches:      []usage.Stretch{{Crew: "acme", Role: "dev"}},
		Asks:           []usage.Ask{{Crew: "acme", Role: "dev"}},
		ReviewFindings: []usage.Review{{Crew: "acme", Review: "T-1", Reviewer: "reviewer", At: at}},
		Plants:         []usage.Plant{{Crew: "acme", Review: "T-1", Seat: "reviewer", At: at}},
	})
	require.NoError(t, err)

	file := filepath.Join(t.TempDir(), "answer.json")
	require.NoError(t, os.WriteFile(file, answer, 0o600))

	// The words zmina would be asked are the rest of the line: a comment to sh.
	peer := mesh.Peer{Name: "beta", Addrs: []mesh.Addr{{Cmd: "cat " + file + " #"}}}

	got, err := peerUsage(context.Background(), peer, "24h", false)
	require.NoError(t, err)

	assert.Equal(t, "beta", got.Cells[0].Node, "cells")
	assert.Equal(t, "beta", got.Restarts[0].Node, "restarts")
	assert.Equal(t, "beta", got.Lessons[0].Node, "lessons")
	assert.Equal(t, "beta", got.Fills[0].Node, "fills")
	assert.Equal(t, "beta", got.Stretches[0].Node, "stretches")
	assert.Equal(t, "beta", got.Asks[0].Node, "asks")
	assert.Equal(t, "beta", got.ReviewFindings[0].Node, "review findings")
	assert.Equal(t, "beta", got.Plants[0].Node, "plants")

	// A row the peer did name keeps its own name.
	named, err := json.Marshal(usage.PeerCells{Plants: []usage.Plant{{Node: "gamma", Crew: "acme"}}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, named, 0o600))

	got, err = peerUsage(context.Background(), peer, "24h", false)
	require.NoError(t, err)
	assert.Equal(t, "gamma", got.Plants[0].Node)
}
