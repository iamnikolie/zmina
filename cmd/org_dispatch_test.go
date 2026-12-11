package cmd

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/pass"
	"github.com/iamnikolie/zmina/internal/shift"
)

// orgDispatchCrew is crew acme of organization corp over alpha and beta: dev on beta, lead on alpha, the built-in
// dispatcher on both.
const orgDispatchCrew = "org: corp\nname: %s\nnamespace: ~/ns\ndir: ~\nhome: alpha\nnodes:\n  alpha: {}\n  beta: {}\n" +
	"roles:\n  dispatcher: {runtime: pass}\n  dev: {place: beta}\n  lead: {place: alpha}\n"

// newOrgDispatchWorld is acme on alpha and beta, organization corp declared over it with home alpha, held by both nodes.
func newOrgDispatchWorld(t *testing.T) *linesWorld {
	t.Helper()

	w := newLinesWorld(t, orgDispatchCrew, orgDispatchCrew)
	w.orgSet("corp", "--home", "alpha", "--member", "acme=alpha,beta")

	return w
}

// passOn is the pass's way to home on node, run there.
func (w *linesWorld) passOn(node string, fn func(p passOrg)) {
	w.t.Helper()

	w.as(node, func(file string) {
		fn(passOrg{a: &app{crew: file, out: io.Discard, err: io.Discard}})
	})
}

// signals are the lines that wait for node's dispatcher, one string.
func (w *linesWorld) signals(node string) string {
	w.t.Helper()

	return strings.Join(w.state(node).Signals, "\n")
}

// Items 11, 12 and 16 over the mesh: beta, a member that reached home, hands its dispatcher's lines to alpha, whose
// dispatcher gets them under their sources on beta; a stand-in's hand-back is counted on alpha once; a body taken back
// before it left is never noted there; zmina ls says who dispatches on each node, and since when beta stands in.
func TestDispatchGoesHomeOverTheMesh(t *testing.T) {
	w := newOrgDispatchWorld(t)
	ctx := context.Background()

	out, err := w.on("alpha", "", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "\ndispatch: home alpha\n")

	out, err = w.on("beta", "", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "\ndispatch: standing in on beta, home alpha never reached\n")

	// alpha's round reaches beta: beta has exchanged with home now.
	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	out, err = w.on("beta", "", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "\ndispatch: home alpha\n")

	w.passOn("beta", func(p passOrg) {
		require.Equal(t, pass.ModeMember, p.Stand().Mode)
		require.NoError(t, p.Send(ctx, "k1", mesh.Dispatch{Lines: []string{
			"[zmina] S-4 dev: idle for 25m, holding T-1 open, waiting on nothing · FYI zmina: T-2 result ready"}}))
		assert.True(t, p.Waits("k1"), "beta has no way to alpha: it waits for alpha's round")
	})

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	sig := w.signals("alpha")
	assert.Contains(t, sig, "dev@beta: idle for 25m, holding T-1 open, waiting on nothing")
	assert.Contains(t, sig, "zmina@beta: T-2 result ready")
	assert.Empty(t, w.signals("beta"), "beta notes nothing of it")

	w.as("alpha", func(file string) {
		b := &app{crew: file, out: io.Discard, err: io.Discard}
		require.NoError(t, b.readState(func(s *shift.Shift) error {
			for _, v := range s.State.Signals {
				if strings.Contains(v, "zmina@beta: T-2 result ready") {
					assert.Contains(t, s.State.Info, v, "an FYI stays one at home")
				}
			}

			return nil
		}))
	})

	w.passOn("beta", func(p passOrg) {
		assert.False(t, p.Waits("k1"), "home holds it")

		back := &mesh.HandBack{ID: "beta-s1", Span: "10:00–10:10", Owner: 2, Cost: 0.5,
			Steps: map[string][]string{"dev@beta": {"tell"}}, Done: []string{"tell dev: go on (idle)"}}
		require.NoError(t, p.Send(ctx, "back-1", mesh.Dispatch{Back: back,
			Lines: []string{"[zmina] zmina@beta: left for home by the stand-in: tell lead: look (x)"}}))
		// The same hand-back again, under another key: home takes it once.
		require.NoError(t, p.Send(ctx, "back-2", mesh.Dispatch{Back: back}))

		// A body taken back before it left is never home's.
		require.NoError(t, p.Send(ctx, "k2", mesh.Dispatch{Lines: []string{"[zmina] S-5 dev: busy for 3h"}}))
		there, err := p.Reclaim("k2")
		require.NoError(t, err)
		assert.True(t, there)
		assert.False(t, p.Waits("k2"))
	})

	_, err = w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	sig = w.signals("alpha")
	assert.Contains(t, sig, "zmina@beta: left for home by the stand-in: tell lead: look (x)")
	assert.Equal(t, 1, strings.Count(sig, "beta stood in while home was out of reach (10:00–10:10, its clock): 1 step, 2 owner questions"))
	assert.NotContains(t, sig, "busy for 3h")

	c, err := crew.LoadFor(w.fileA, "alpha")
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(c.StateDir(), "pass", "backs.json"))
	require.NoError(t, err)
	backs := string(raw)
	assert.Equal(t, 1, strings.Count(backs, `"id":"beta-s1"`))
	assert.Contains(t, backs, `"owner":2`)

	// beta has not reached alpha for six minutes: it stands in since five minutes after the last exchange.
	b, err := mesh.Open(filepath.Join(w.homeB, ".zmina", "mesh"))
	require.NoError(t, err)

	last := time.Now().Add(-6 * time.Minute)
	require.NoError(t, b.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		for i := range ps {
			if ps[i].Name == "alpha" {
				ps[i].OK = last
			}
		}

		return ps
	}))

	out, err = w.on("beta", "", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "\ndispatch: standing in on beta since "+last.Add(pass.Takeover).Format("15:04")+", home unreachable\n")

	w.passOn("beta", func(p passOrg) {
		assert.Equal(t, pass.ModeStandby, p.Stand().Mode)

		c, err := crew.LoadFor(w.fileB, "beta")
		require.NoError(t, err)
		assert.Equal(t, "standing in on beta since "+last.Add(pass.Takeover).Format("15:04")+", home unreachable",
			dispatchOf("acme", c, time.Now()).Dispatches)
	})
}

// Item 15: a crew in no organization says nothing of who dispatches it, on zmina ls and its page; its dispatcher is its own.
func TestNoOrganizationNoDispatchLine(t *testing.T) {
	body := strings.Replace(orgDispatchCrew, "org: corp\n", "", 1)
	w := newLinesWorld(t, body, body)

	for _, node := range []string{"alpha", "beta"} {
		out, err := w.on(node, "", "ls")
		require.NoError(t, err)
		assert.NotContains(t, out, "dispatch:", node)
	}

	c, err := crew.LoadFor(w.fileA, "alpha")
	require.NoError(t, err)
	assert.Empty(t, dispatchOf("acme", c, time.Now()).Dispatches)
	assert.Equal(t, pass.ModeOwn, dispatchStandOf(c, "acme", time.Now()).Mode)
}
