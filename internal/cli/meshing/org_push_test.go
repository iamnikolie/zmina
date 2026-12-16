package meshing_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// orgPushWorld is the owner node alpha (orgWorld: crews web and office) and beta, a node of its own whose declarations are kept in
// a directory of their own (store), reached over pipes and serving org/put with orgops.KeepOrg, as a node does.
type orgPushWorld struct {
	t     *testing.T
	web   string
	beta  *mesh.Node
	store org.Store
	puts  []string
	fail  error
}

func (w *orgPushWorld) Dial(ctx context.Context, a mesh.Addr) (io.ReadWriteCloser, error) {
	left, right := net.Pipe()
	stop := context.AfterFunc(ctx, func() { _ = left.Close() })

	go func() {
		defer stop()
		defer func() { _ = right.Close() }()

		_ = w.beta.ServeTerminals(ctx, right, func(string, string, string, string, time.Time) error { return nil }, time.Now,
			&mesh.TerminalServices{OrgPut: w.service}, nil)
	}()

	return left, nil
}

func (w *orgPushWorld) service(name string, payload []byte, by string) (mesh.OrgPutResult, error) {
	w.puts = append(w.puts, by+"|"+name)

	if w.fail != nil {
		return mesh.OrgPutResult{}, w.fail
	}

	res, _, err := orgops.KeepOrg(w.store, w.beta.Owner, name, payload)

	return res, err
}

func newOrgPushWorld(t *testing.T) *orgPushWorld {
	t.Helper()

	web, _ := orgWorld(t)

	bdir := t.TempDir()
	req, err := mesh.Init(bdir, "beta")
	require.NoError(t, err)

	g, err := mesh.SignRequest(localnode.MeshDir(), req, time.Now())
	require.NoError(t, err)
	require.NoError(t, mesh.Accept(bdir, g))

	beta, err := mesh.Open(bdir)
	require.NoError(t, err)

	w := &orgPushWorld{t: t, web: web, beta: beta, store: org.Store{Dir: t.TempDir()}}
	w.meet(true, nil)

	_, _, err = zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha", "--member", "office=beta")
	require.NoError(t, err)

	return w
}

// meet records beta in alpha's book as its last session left it: saying org_v1 or not, telling the revs it holds.
func (w *orgPushWorld) meet(orgV1 bool, orgs []mesh.OrgRev) {
	w.t.Helper()

	me, err := mesh.Open(localnode.MeshDir())
	require.NoError(w.t, err)

	cert := w.beta.Cert
	require.NoError(w.t, me.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		out := ps[:0]
		for _, p := range ps {
			if p.Name != "beta" {
				out = append(out, p)
			}
		}

		return append(out, mesh.Peer{Name: "beta", Addrs: []mesh.Addr{{Cmd: "beta"}}, Source: "hand", Cert: &cert, OK: time.Now(),
			TerminalV2: true, CrewSync: true, OrgV1: orgV1, Orgs: orgs})
	}))
}

func (w *orgPushWorld) push(args ...string) (string, string, error) {
	w.t.Helper()

	var out, errb bytes.Buffer

	root := newRoot(over(&cli.App{Out: &out, Err: &errb, PushTransport: w}))
	root.SetArgs(append([]string{"--crew", w.web, "org", "push"}, args...))
	err := root.Execute()

	return out.String(), errb.String(), err
}

// betaRev is the rev of acme beta holds, 0 for none.
func (w *orgPushWorld) betaRev() int64 {
	w.t.Helper()

	d, err := w.store.Load("acme", w.beta.Owner)
	if err != nil {
		require.ErrorIs(w.t, err, os.ErrNotExist)

		return 0
	}

	return d.Rev
}

// The owner's push puts his declaration on the node, the same one again writes nothing, and the next rev replaces it.
func TestOrgPushSendsTheDeclaration(t *testing.T) {
	w := newOrgPushWorld(t)

	out, errOut, err := w.push("beta")
	require.NoError(t, err, errOut)
	assert.Equal(t, "pushed organization acme rev 1 to beta: it held none\n", out)
	assert.Equal(t, int64(1), w.betaRev())
	assert.Equal(t, []string{"mesh alpha|acme"}, w.puts)

	// What beta keeps is the owner's own declaration, byte for byte.
	mine, err := os.ReadFile(localnode.OrgStore().Path("acme"))
	require.NoError(t, err)
	theirs, err := os.ReadFile(w.store.Path("acme"))
	require.NoError(t, err)
	assert.Equal(t, mine, theirs)

	out, _, err = w.push("beta")
	require.NoError(t, err)
	assert.Equal(t, "beta already holds organization acme rev 1: nothing written\n", out)

	_, _, err = zm(t, w.web, "org", "set", "acme", "--member", "office=alpha,beta")
	require.NoError(t, err)

	out, _, err = w.push("beta", "--org", "acme")
	require.NoError(t, err)
	assert.Equal(t, "pushed organization acme rev 2 to beta: it held rev 1\n", out)
	assert.Equal(t, int64(2), w.betaRev())
}

// A push that names no node goes to every node of the declaration's crews but this one, and to a node that told an older rev: the
// node of a crew a newer rev dropped hears of the drop, and nothing of it opens there any more.
func TestOrgPushWithNoNodeReachesTheNodeOfADroppedCrew(t *testing.T) {
	w := newOrgPushWorld(t)

	_, _, err := w.push()
	require.NoError(t, err)
	assert.Equal(t, int64(1), w.betaRev())

	// Rev 2 drops office, the one crew on beta; beta told rev 1 in its last session.
	_, _, err = zm(t, w.web, "org", "set", "acme", "--drop", "office")
	require.NoError(t, err)
	w.meet(true, []mesh.OrgRev{{Name: "acme", Rev: 1}})

	out, errOut, err := w.push()
	require.NoError(t, err, errOut)
	assert.Contains(t, out, "pushed organization acme rev 2 to beta: it held rev 1 (beta runs none of its crews")
	assert.Equal(t, int64(2), w.betaRev())

	d, err := w.store.Load("acme", w.beta.Owner)
	require.NoError(t, err)
	assert.Error(t, org.Member(d, org.Side{Crew: "office", Node: "beta", Says: "acme", Read: true}), "office is out on beta")
}

// org push is the owner's hand, never a role's: refused before anything is read or sent, on the owner's node.
func TestOrgPushIsNotARolesCommand(t *testing.T) {
	w := newOrgPushWorld(t)

	for _, role := range []string{"dev", "dispatcher"} {
		t.Setenv("ZMINA_ROLE", role)

		_, _, err := w.push("beta")
		require.ErrorContains(t, err, "zmina org push is the owner's; a role ("+role+") does not run it")
	}

	assert.Empty(t, w.puts)
	assert.Zero(t, w.betaRev())

	t.Setenv("ZMINA_ROLE", "")

	_, errOut, err := w.push("beta")
	require.NoError(t, err, errOut)
	assert.Equal(t, int64(1), w.betaRev())
}

// Only the owner's node signs a push; a node that does not say org_v1 is never sent one; a node this one does not know is refused.
func TestOrgPushRefusals(t *testing.T) {
	w := newOrgPushWorld(t)

	_, errOut, err := w.push("alpha")
	require.Error(t, err)
	assert.Contains(t, errOut, "alpha is this node")

	_, errOut, err = w.push("gamma")
	require.Error(t, err)
	assert.Contains(t, errOut, "gamma is not a node this one knows")

	_, _, err = w.push("beta", "--org", "other")
	require.ErrorContains(t, err, "organization other")

	w.meet(false, nil)

	_, errOut, err = w.push("beta")
	require.Error(t, err)
	assert.Contains(t, errOut, "beta did not say org_v1 in its last session")
	assert.Empty(t, w.puts, "nothing was sent")

	w.meet(true, nil)
	require.NoError(t, os.Remove(filepath.Join(localnode.MeshDir(), "owner.key")))

	_, _, err = w.push("beta")
	require.ErrorContains(t, err, "owner.key")
	assert.Empty(t, w.puts)
}

// A node that holds a higher rev keeps it: the push says this node is behind, and writes nothing.
func TestOrgPushToANodeAheadWritesNothing(t *testing.T) {
	w := newOrgPushWorld(t)

	_, _, err := zm(t, w.web, "org", "set", "acme", "--member", "office=alpha,beta")
	require.NoError(t, err)

	_, _, err = w.push("beta")
	require.NoError(t, err)

	// This node goes back to rev 1, as a node that missed rev 2 would hold it.
	d := org.Declaration{V: org.Version, Name: "acme", Rev: 1, Home: "alpha",
		Crews: map[string]org.Crew{"web": {Nodes: []string{"alpha"}}, "office": {Nodes: []string{"beta"}}}}
	require.NoError(t, os.WriteFile(localnode.OrgStore().Path("acme"), ownerSigned(t, d), 0o600))

	_, errOut, err := w.push("beta")
	require.Error(t, err)
	assert.Contains(t, errOut, "it holds organization acme rev 2, above rev 1 this node holds: nothing written")
	assert.Equal(t, int64(2), w.betaRev())
}

// ownerSigned is d signed by this node's owner key, as its file holds it.
func ownerSigned(t *testing.T, d org.Declaration) []byte {
	t.Helper()

	me, err := mesh.Open(localnode.MeshDir())
	require.NoError(t, err)

	d.Sig, err = me.OwnerSign(d.Message())
	require.NoError(t, err)

	raw, err := d.Encode()
	require.NoError(t, err)

	return raw
}

// A push taken on this node leaves org-changed in the log of each crew of it that the declaration lists, with who sent it.
func TestLocalOrgPutLogsTheChange(t *testing.T) {
	web, office := orgWorld(t)

	raw := ownerSigned(t, org.Declaration{V: org.Version, Name: "acme", Rev: 4, Home: "alpha", Crews: map[string]org.Crew{"web": {Nodes: []string{"alpha"}}}})

	a := over(&cli.App{Out: io.Discard, Err: io.Discard})

	res, err := a.LocalOrgPut("acme", raw, "mesh gamma")
	require.NoError(t, err)
	assert.Equal(t, mesh.OrgPutDone, res.Status)

	got, err := (&events.Log{Path: filepath.Join(filepath.Dir(web), "events.jsonl")}).Read(events.Filter{})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "org-changed", got[0].Event)
	assert.Equal(t, "mesh gamma", got[0].By)
	assert.Contains(t, got[0].Detail, "organization acme rev 4")

	none, _ := (&events.Log{Path: filepath.Join(filepath.Dir(office), "events.jsonl")}).Read(events.Filter{})
	assert.Empty(t, none, "office is not listed and does not name it")
}

// The first push to a node that held nothing, then a rev that takes its last crew away before any other session: the node took rev 1
// (its push's hello told none), so a push that names no node still reaches it with the drop, and node ls says it was in sync.
func TestOrgPushFirstPushThenDropWithoutSync(t *testing.T) {
	w := newOrgPushWorld(t)
	// beta tells in its hellos what it holds, as openNode makes a node do.
	w.beta.Orgs = func() []mesh.OrgRev { return orgops.HeldRevs(w.store, w.beta.Owner) }

	_, errOut, err := w.push()
	require.NoError(t, err, errOut)
	require.Equal(t, int64(1), w.betaRev())

	out, _, err := zm(t, w.web, "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "  org acme: rev 1, in sync with beta\n")

	_, _, err = zm(t, w.web, "org", "set", "acme", "--drop", "office")
	require.NoError(t, err)

	out, errOut, err = w.push()
	require.NoError(t, err, errOut)
	assert.Contains(t, out, "pushed organization acme rev 2 to beta: it held rev 1 (beta runs none of its crews")
	assert.Equal(t, int64(2), w.betaRev())

	d, err := w.store.Load("acme", w.beta.Owner)
	require.NoError(t, err)
	assert.Error(t, org.Member(d, org.Side{Crew: "office", Node: "beta", Says: "acme", Read: true}), "office is out on beta")
}

// A push with no answer leaves the node a recipient: a later rev that drops its crews goes to it, and until it answers drift says
// it may hold an older rev.
func TestOrgPushWithNoAnswerKeepsTheNodeARecipient(t *testing.T) {
	w := newOrgPushWorld(t)
	w.fail = errors.New("disk full")

	_, _, err := w.push()
	require.Error(t, err)
	assert.Equal(t, int64(0), w.betaRev())

	_, _, err = zm(t, w.web, "org", "set", "acme", "--drop", "office")
	require.NoError(t, err)

	out, _, err := zm(t, w.web, "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "behind: beta (sent rev 1, no answer; runs none of its crews now)")

	w.fail = nil
	out, errOut, err := w.push()
	require.NoError(t, err, errOut)
	assert.Contains(t, out, "pushed organization acme rev 2 to beta: it held none (beta runs none of its crews")

	out, _, err = zm(t, w.web, "node", "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "behind")
}

// A push cut short after its own hello, with no answer and nothing noted after it: the node told rev none in that hello, after
// the push was noted, yet may have kept rev 1. Once a rev drops its crews, node ls and doctor still say it may hold an older rev,
// until a hello tells the rev that was sent.
func TestOrgPushInterruptedAfterItsHelloStillShowsDrift(t *testing.T) {
	w := newOrgPushWorld(t)

	raw, err := os.ReadFile(localnode.OrgStore().Path("acme"))
	require.NoError(t, err)

	// What the sender left when it died: the push noted, then the hello of its session (rev none), then beta kept rev 1.
	require.NoError(t, localnode.OrgStore().NoteSending("acme", "beta", 1, time.Now().Add(-time.Minute)))
	w.meet(true, nil)
	_, _, err = orgops.KeepOrg(w.store, w.beta.Owner, "acme", raw)
	require.NoError(t, err)
	require.Equal(t, int64(1), w.betaRev())

	_, _, err = zm(t, w.web, "org", "set", "acme", "--drop", "office")
	require.NoError(t, err)

	out, _, err := zm(t, w.web, "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "behind: beta (sent rev 1, no answer; runs none of its crews now)")

	out, _, _ = zm(t, w.web, "doctor")
	assert.Contains(t, out, "behind: beta (sent rev 1, no answer; runs none of its crews now)")

	// A later hello that tells the rev sent settles it: beta holds rev 1.
	w.meet(true, []mesh.OrgRev{{Name: "acme", Rev: 1}})

	out, _, err = zm(t, w.web, "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "behind: beta (rev 1, runs none of its crews now)")
}

// zmina node ls says which peers say org_v1, the revs they told, and the drift of each organization this node holds.
func TestNodeLsSaysOrgV1AndDrift(t *testing.T) {
	w := newOrgPushWorld(t)
	w.meet(true, []mesh.OrgRev{{Name: "acme", Rev: 1}})

	out, _, err := zm(t, w.web, "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "crew_sync · org_v1")
	assert.Contains(t, out, "orgs: acme rev 1")
	assert.Contains(t, out, "  org acme: rev 1, in sync with beta\n")

	_, _, err = zm(t, w.web, "org", "set", "acme", "--member", "office=alpha,beta")
	require.NoError(t, err)

	out, _, err = zm(t, w.web, "node", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "  org acme: rev 2 here; behind: beta (rev 1)")

	out, _, err = zm(t, w.web, "doctor")
	_ = err
	assert.Contains(t, out, "behind: beta (rev 1)")
}
