package meshing_test

import (
	"context"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/space"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// homeOverPipes serves alpha, this test's node, to a caller over pipes as a node does: the shared space's home is meshing.SpaceHome.
type homeOverPipes struct{ alpha *mesh.Node }

func (h homeOverPipes) Dial(ctx context.Context, _ mesh.Addr) (io.ReadWriteCloser, error) {
	left, right := net.Pipe()
	stop := context.AfterFunc(ctx, func() { _ = left.Close() })

	go func() {
		defer stop()
		defer func() { _ = right.Close() }()

		_ = h.alpha.ServeTerminals(ctx, right, func(string, string, string, string, time.Time) error { return nil }, time.Now,
			&mesh.TerminalServices{Space: meshing.SpaceHome{}}, nil)
	}()

	return left, nil
}

// twoNodeSpace is acme with its home on alpha (this test's node, crew web) and crew office on beta, a node of its own that
// reaches alpha over pipes; beta's copy of the space is in a folder of its own. Commands run as web's role dev.
func twoNodeSpace(t *testing.T) (web string, beta *mesh.Node, betaSpace space.Org, transport mesh.Transport) {
	t.Helper()

	web, office := orgWorld(t)
	sayOrg(t, web, "acme")
	sayOrg(t, office, "acme")

	// The copies are read-only: they go after the test like the rest.
	t.Cleanup(func() { unlockTree(localnode.OrgStore().Dir) })

	_, _, err := zm(t, web, "org", "set", "acme", "--home", "alpha", "--member", "web=alpha", "--member", "office=beta", "--space-max", "64M")
	require.NoError(t, err)

	t.Setenv("ZMINA_ROLE", "dev")

	bdir := t.TempDir()
	req, err := mesh.Init(bdir, "beta")
	require.NoError(t, err)

	g, err := mesh.SignRequest(localnode.MeshDir(), req, time.Now())
	require.NoError(t, err)
	require.NoError(t, mesh.Accept(bdir, g))

	beta, err = mesh.Open(bdir)
	require.NoError(t, err)
	require.NoError(t, beta.UpdatePeers(func(ps []mesh.Peer) []mesh.Peer {
		return append(ps, mesh.Peer{Name: "alpha", Addrs: []mesh.Addr{{Cmd: "alpha"}}, Source: "hand"})
	}))

	alpha, err := mesh.Open(localnode.MeshDir())
	require.NoError(t, err)

	sdir := t.TempDir()
	t.Cleanup(func() { unlockTree(sdir) })

	return web, beta, space.Open(sdir, "acme"), homeOverPipes{alpha: alpha}
}

func unlockTree(dir string) {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}

		return nil
	})
}

func spaceCtx(t *testing.T) context.Context {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)

	return ctx
}

// betaRemote is a session from beta to alpha, the home, for crew office.
func betaRemote(t *testing.T, beta *mesh.Node, transport mesh.Transport) mesh.SpaceRemote {
	t.Helper()

	s, err := beta.OpenSpace(spaceCtx(t), transport, "alpha")
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })

	return mesh.SpaceRemote{S: s, Org: "acme", Crew: "office"}
}

// A file web's role publishes on alpha lands at home with zmina space refresh; one refresh on beta, over the mesh, gives it byte
// for byte, and space log names the role, node, crew and time of it.
func TestSpaceFilePublishedOnAlphaIsOnBetaAfterOneRefresh(t *testing.T) {
	web, beta, betaSpace, transport := twoNodeSpace(t)
	body := "a,b\n1,2\n"

	_, _, err := zm(t, web, "space", "put", draft(t, "x.csv", body), "web/analysis/x.csv")
	require.NoError(t, err)

	out, _, err := zm(t, web, "space", "refresh")
	require.NoError(t, err)
	assert.Regexp(t, `landed [0-9a-f]{12} at rev [0-9a-f]{12}\n`, out)
	assert.Contains(t, out, "1 new revisions")
	assert.Empty(t, spacePending(t), "a publication that landed leaves the journal")

	s, err := betaSpace.Sync(spaceCtx(t), betaRemote(t, beta, transport))
	require.NoError(t, err)
	assert.Equal(t, 1, s.Fetched)

	got, err := os.ReadFile(filepath.Join(betaSpace.View(), "web", "analysis", "x.csv"))
	require.NoError(t, err)
	assert.Equal(t, body, string(got), "beta's copy is byte-equal")

	log, err := betaSpace.Log()
	require.NoError(t, err)
	require.Len(t, log, 1)
	assert.Equal(t, [3]string{"dev", "alpha", "web"}, [3]string{log[0].Role, log[0].Node, log[0].Crew})

	out, _, err = zm(t, web, "space", "log", "web/analysis/x.csv")
	require.NoError(t, err)
	assert.Regexp(t, `^[0-9a-f]{12}  \d{4}-\d\d-\d\d \d\d:\d\d:\d\d  dev@alpha/web  put web/analysis/x.csv \(8 B\)\n$`, out)

	out, _, err = zm(t, web, "space", "log", "common")
	require.NoError(t, err)
	assert.Contains(t, out, "no revision")

	out, _, err = zm(t, web, "space", "status")
	require.NoError(t, err)
	assert.Contains(t, out, "copy: rev ")
	assert.Contains(t, out, "last refresh: ")
	assert.Contains(t, out, "pending: none")
}

// officeEntry is a publication of office's role on beta put straight to home, around every check of beta's client.
func officeEntry(crew, p, body string) (space.Entry, func(string) ([]byte, error)) {
	op := space.Operation{V: space.Version, OpID: space.NewOpID(), Org: "acme",
		Items: []space.Item{{Action: space.ActionPut, Path: p, SHA256: space.Sum([]byte(body)), Size: int64(len(body))}}}

	return space.Entry{Op: op, Meta: space.Meta{Crew: crew, Role: "clerk"}}, func(sum string) ([]byte, error) {
		if sum != op.Items[0].SHA256 {
			return nil, fs.ErrNotExist
		}

		return []byte(body), nil
	}
}

// Rights are checked at home: office's role publishing under web/ or under any */tasks/ is refused, common/ takes it, and beta
// speaking for web, a crew the declaration binds to alpha only, is not served.
func TestSpaceRightsAreCheckedAtHome(t *testing.T) {
	_, beta, _, transport := twoNodeSpace(t)
	r := betaRemote(t, beta, transport)

	for _, p := range []string{"web/y.txt", "office/tasks/beta/T-1.md", "common/tasks/y.txt", "web/tasks/alpha/T-1.md"} {
		e, blob := officeEntry("office", p, "note\n")

		out, err := r.Publish(spaceCtx(t), e, blob)
		require.NoError(t, err, p)
		assert.Equal(t, space.Refused, out.Status, p)
		assert.NotEmpty(t, out.Reason, p)
	}

	e, blob := officeEntry("office", "common/y.txt", "note\n")
	out, err := r.Publish(spaceCtx(t), e, blob)
	require.NoError(t, err)
	assert.Equal(t, space.Landed, out.Status, "common/ takes it")

	e, blob = officeEntry("web", "web/z.txt", "note\n")
	_, err = betaRemote(t, beta, transport).Publish(spaceCtx(t), e, blob)
	require.ErrorContains(t, err, "binds crew web to alpha, not to node beta")
}
