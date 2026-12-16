package meshing_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/pass"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
func (w *linesWorld) passOn(node string, fn func(p meshing.PassOrg)) {
	w.t.Helper()

	w.as(node, func(file string) {
		c, err := crew.LoadFor(file, node)
		require.NoError(w.t, err)

		fn(meshing.PassOrg{A: over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard}), Dir: filepath.Join(c.StateDir(), "pass")})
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

	w.passOn("beta", func(p meshing.PassOrg) {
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
		b := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
		require.NoError(t, b.ReadState(func(s *shift.Shift) error {
			for _, v := range s.State.Signals {
				if strings.Contains(v, "zmina@beta: T-2 result ready") {
					assert.Contains(t, s.State.Info, v, "an FYI stays one at home")
				}
			}

			return nil
		}))
	})

	w.passOn("beta", func(p meshing.PassOrg) {
		assert.False(t, p.Waits("k1"), "home holds it")

		back := &mesh.HandBack{ID: "beta-s1", Span: "10:00–10:10", Owner: 2, Cost: 0.5,
			Steps: map[string]map[string]int{"dev@beta": {"tell": 1}}, Done: []string{"tell dev: go on (idle)"}}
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

	w.passOn("beta", func(p meshing.PassOrg) {
		assert.Equal(t, pass.ModeStandby, p.Stand().Mode)

		c, err := crew.LoadFor(w.fileB, "beta")
		require.NoError(t, err)
		assert.Equal(t, "standing in on beta since "+last.Add(pass.Takeover).Format("15:04")+", home unreachable",
			localnode.DispatchStandOf(c, "acme", time.Now()).Line(c.Location()))
	})
}

// betaSees sets what beta's address book says of alpha: its last session, and whether alpha said org_dispatch in it.
func (w *linesWorld) betaSees(ok time.Time, takes bool) {
	w.t.Helper()

	b, err := mesh.Open(filepath.Join(w.homeB, ".zmina", "mesh"))
	require.NoError(w.t, err)
	require.NoError(w.t, b.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		for i := range ps {
			if ps[i].Name == "alpha" {
				ps[i].OK, ps[i].OrgDispatch = ok, takes
			}
		}

		return ps
	}))
}

// Review 1a: a home that did not say org_dispatch (an older zmina) is sent nothing: beta dispatches for itself, says so on
// zmina ls, and puts it on the owner's todo once, closed once home takes batches again.
func TestOlderHomeKeepsTheMembersOwnDispatcher(t *testing.T) {
	w := newOrgDispatchWorld(t)

	_, err := w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	w.passOn("beta", func(p meshing.PassOrg) {
		require.Equal(t, pass.ModeMember, p.Stand().Mode, "a home of this zmina says it")
	})

	w.betaSees(time.Now(), false)

	out, err := w.on("beta", "", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "\ndispatch: its own on beta: home alpha runs an older zmina\n")

	w.passOn("beta", func(p meshing.PassOrg) {
		assert.Equal(t, pass.ModeOwn, p.Stand().Mode)
		assert.Error(t, p.Send(context.Background(), "k1", mesh.Dispatch{Lines: []string{"[zmina] S-1 dev: idle"}}),
			"nothing is sent to a home that takes none")
		assert.False(t, p.Waits("k1"))
	})

	beat := func() {
		w.as("beta", func(file string) {
			(over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})).DispatchBeat(time.Now())
		})
	}

	beat()
	beat()

	var items []string
	w.as("beta", func(file string) {
		for _, it := range zminaItems(t, file) {
			items = append(items, it.Title)
		}
	})
	assert.Equal(t, []string{"home alpha runs an older zmina: this node dispatches for itself"}, items)

	w.betaSees(time.Now(), true)
	beat()

	w.as("beta", func(file string) { assert.Empty(t, zminaItems(t, file), "closed once home takes batches") })
}

// Review 1b and 1c: home's refusal of a batch comes back to beta's pass (never dropped as an unknown receipt); a batch for
// home still queued past Takeover is home not reached, however fresh beta's last session with it.
func TestRefusedAndStuckBatchesComeBackToTheMember(t *testing.T) {
	w := newOrgDispatchWorld(t)
	ctx := context.Background()

	_, err := w.on("alpha", "", "node", "sync")
	require.NoError(t, err)

	// A body alpha refuses: it is not from the dispatcher.
	w.as("beta", func(string) {
		me, err := localnode.Open()
		require.NoError(t, err)

		_, err = me.QueueDispatch("acme", "dev", mesh.Address{Node: "alpha", Crew: "acme"}, "k9",
			mesh.Dispatch{Lines: []string{"[zmina] S-1 dev: idle"}}, time.Now())
		require.NoError(t, err)
	})

	_, err = w.on("alpha", "", "node", "sync") // alpha takes it, and refuses it
	require.NoError(t, err)
	_, err = w.on("alpha", "", "node", "sync") // the refusal goes back to beta
	require.NoError(t, err)

	w.passOn("beta", func(p meshing.PassOrg) {
		got := p.Refusals([]string{"k1", "k9"})
		require.Len(t, got, 1)
		assert.Equal(t, "k9", got[0].Key)
		assert.Contains(t, got[0].Why, "from the dispatcher to the dispatcher")
	})

	// beta cannot reach alpha; what it sends waits. Six minutes on, with a session with alpha a minute old, beta stands in.
	w.passOn("beta", func(p meshing.PassOrg) {
		require.NoError(t, p.Send(ctx, "k1", mesh.Dispatch{Lines: []string{"[zmina] S-2 dev: busy"}}))
		require.True(t, p.Waits("k1"))
	})

	later := time.Now().Add(6 * time.Minute)
	w.betaSees(later.Add(-time.Minute), true)

	c, err := crew.LoadFor(w.fileB, "beta")
	require.NoError(t, err)

	w.as("beta", func(string) {
		st := localnode.DispatchStandOf(c, "acme", later)
		assert.Equal(t, pass.ModeStandby, st.Mode)
		assert.Equal(t, pass.WhyStuck, st.Why)
		assert.Equal(t, pass.ModeMember, localnode.DispatchStandOf(c, "acme", time.Now().Add(time.Minute)).Mode)
	})
}

// Review 2-2: a session from home that carries no crew line (an org push) tells beta nothing new of home: it still takes
// batches, and beta stays a member.
func TestHomesOtherSessionsLeaveTheMemberAMember(t *testing.T) {
	w := newOrgDispatchWorld(t)

	_, err := w.on("alpha", "", "node", "sync")
	require.NoError(t, err)
	w.passOn("beta", func(p meshing.PassOrg) { require.Equal(t, pass.ModeMember, p.Stand().Mode) })

	_, err = w.on("alpha", "", "org", "push", "beta", "--org", "corp")
	require.NoError(t, err)

	b, err := mesh.Open(filepath.Join(w.homeB, ".zmina", "mesh"))
	require.NoError(t, err)

	ps, err := b.Peers()
	require.NoError(t, err)

	for _, p := range ps {
		if p.Name == "alpha" {
			assert.True(t, p.OrgDispatch, "an org push says it too")
		}
	}

	w.passOn("beta", func(p meshing.PassOrg) { assert.Equal(t, pass.ModeMember, p.Stand().Mode) })
}

// Review 2-1: a crew of an organization the organization's dispatch does not apply to (here on one node) whose crew file
// does not read for a moment stays its own dispatcher, as before organizations; only one that runs it gets a stand not known.
func TestACrewFileMidRewriteKeepsAnOwnDispatcherOwn(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)

	file := filepath.Join(dir, "crew.yaml")
	require.NoError(t, os.WriteFile(file, []byte("org: corp\nnamespace: ~/ns\ndir: ~\nroles:\n  dispatcher: {runtime: pass}\n"+
		"  dev: {}\n"), 0o600))

	a := over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})
	c, err := a.LoadCrew()
	require.NoError(t, err)

	last := localnode.DispatchStandOf(c, "acme", time.Now())
	require.Equal(t, pass.ModeOwn, last.Mode)

	p := meshing.PassOrg{A: a, Dir: filepath.Join(dir, "pass"), Last: &last}
	assert.Equal(t, pass.Stand{}, p.Stand())

	require.NoError(t, os.WriteFile(file, []byte("org: corp\nroles: [\n"), 0o600))
	assert.Equal(t, pass.Stand{}, p.Stand(), "its own, as before")

	member := pass.Stand{Mode: pass.ModeMember, Node: "beta", Home: "alpha"}
	p.Last = &member
	assert.Equal(t, pass.ModeUnknown, p.Stand().Mode, "one that runs the organization's dispatch is not known")
}

// Review 3-3: a dispatcher's carry.json that does not read is one item on the owner's todo, closed once it reads.
func TestUnreadableCarryIsOnTheOwnersTodo(t *testing.T) {
	w := newOrgDispatchWorld(t)

	c, err := crew.LoadFor(w.fileB, "beta")
	require.NoError(t, err)

	path := filepath.Join(c.StateDir(), "pass", "carry.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte("{not json"), 0o600))

	beat := func() {
		w.as("beta", func(file string) {
			(over(&cli.App{CrewFile: file, Out: io.Discard, Err: io.Discard})).DispatchBeat(time.Now())
		})
	}

	titles := func() []string {
		var out []string

		w.as("beta", func(file string) {
			for _, it := range zminaItems(t, file) {
				out = append(out, it.Title)
			}
		})

		return out
	}

	beat()
	beat()
	assert.Equal(t, []string{"the dispatcher's carry.json does not read"}, titles())

	require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))
	beat()
	assert.Empty(t, titles())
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
	assert.Empty(t, localnode.DispatchStandOf(c, "acme", time.Now()).Line(c.Location()))
	assert.Equal(t, pass.ModeOwn, localnode.DispatchStandOf(c, "acme", time.Now()).Mode)
}
