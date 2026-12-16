package mesh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/space"
)

// fakeHome is a home that needs the content of every put before it lands it, keeps what is staged, and serves one file.
type fakeHome struct {
	mu      sync.Mutex
	callers []space.Caller
	staged  map[string][]byte
	chunks  int
	file    []byte
}

func (h *fakeHome) seen(c space.Caller) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.callers = append(h.callers, c)
}

func (h *fakeHome) Publish(_ context.Context, _ string, c space.Caller, raw []byte) (space.Outcome, error) {
	h.seen(c)

	op, err := space.Decode(raw)
	if err != nil {
		return space.Outcome{}, err
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	var need []space.Want

	for _, it := range op.Items {
		if b := h.staged[it.SHA256]; it.Action == space.ActionPut && (int64(len(b)) != it.Size || space.Sum(b) != it.SHA256) {
			need = append(need, space.Want{SHA256: it.SHA256, Size: it.Size, Have: int64(len(b))})
		}
	}

	if len(need) > 0 {
		return space.Outcome{OpID: op.OpID, Status: space.Need, Need: need}, nil
	}

	return space.Outcome{OpID: op.OpID, Status: space.Landed, Rev: "0123456789abcdef0123456789abcdef01234567"}, nil
}

func (h *fakeHome) Stage(_ context.Context, _ string, c space.Caller, _, sum string, offset int64, data []byte) (int64, bool, error) {
	h.seen(c)
	h.mu.Lock()
	defer h.mu.Unlock()

	if offset != int64(len(h.staged[sum])) {
		return int64(len(h.staged[sum])), false, nil
	}

	h.staged[sum] = append(h.staged[sum], data...)
	h.chunks++

	return int64(len(h.staged[sum])), false, nil
}

func (h *fakeHome) Head(_ context.Context, _ string, c space.Caller, _ string) (space.HeadInfo, error) {
	h.seen(c)

	return space.HeadInfo{Rev: "0123456789abcdef0123456789abcdef01234567", Files: []space.File{{Path: "web/big.bin", Size: int64(len(h.file)),
		SHA256: space.Sum(h.file)}}}, nil
}

func (h *fakeHome) Log(_ context.Context, _ string, c space.Caller, _ string) ([]space.Revision, bool, error) {
	h.seen(c)

	return []space.Revision{{Rev: "0123456789abcdef0123456789abcdef01234567", Role: "dev", Node: "worker", Crew: "web"}}, false, nil
}

func (h *fakeHome) Read(_ context.Context, _ string, c space.Caller, _, sum string, offset int64, max int) ([]byte, int64, error) {
	h.seen(c)

	if sum != space.Sum(h.file) {
		return nil, 0, fs.ErrNotExist
	}

	end := min(int64(len(h.file)), offset+int64(max))

	return h.file[offset:end], int64(len(h.file)), nil
}

// spaceWorld is a home node and a member node over pipes: the member reaches home's fakeHome.
func spaceWorld(t *testing.T) (member *Node, home *fakeHome, transport *boundPipes) {
	t.Helper()

	owner := newOwner(t, "owner")
	member = enroll(t, owner, "worker")
	hub := enroll(t, owner, "hub")
	addPeer(t, member, "hub")

	big := bytes.Repeat([]byte("0123456789abcdef"), (space.StageMax+space.StageMax/2)/16)
	home = &fakeHome{staged: map[string][]byte{}, file: big}
	transport = &boundPipes{nodes: map[string]*Node{"hub": hub}, services: map[string]*TerminalServices{"hub": {Space: home}}}

	return member, home, transport
}

// A publication goes to home in signed requests: home asks for its content, gets it in chunks of at most StageMax, and lands it;
// home sees the caller's node as the session proved it and the crew and role it names. A file of home's head comes back in chunks.
func TestSpaceSessionPublishesAndReads(t *testing.T) {
	member, home, transport := spaceWorld(t)

	s, err := member.OpenSpace(putCtx(t), transport, "hub")
	require.NoError(t, err)

	defer func() { _ = s.Close() }()

	content := bytes.Repeat([]byte("x"), space.StageMax+10)
	op := space.Operation{V: space.Version, OpID: space.NewOpID(), Org: "acme",
		Items: []space.Item{{Action: space.ActionPut, Path: "web/a.txt", SHA256: space.Sum(content), Size: int64(len(content))}}}
	r := SpaceRemote{S: s, Org: "acme", Crew: "web"}

	out, err := r.Publish(putCtx(t), space.Entry{Op: op, Meta: space.Meta{Crew: "web", Role: "dev"}}, func(sum string) ([]byte, error) {
		if sum != space.Sum(content) {
			return nil, fs.ErrNotExist
		}

		return content, nil
	})
	require.NoError(t, err)
	assert.Equal(t, space.Landed, out.Status)
	assert.Equal(t, 2, home.chunks, "a content over StageMax goes in two chunks")
	assert.Equal(t, content, home.staged[space.Sum(content)])

	for _, c := range home.callers {
		assert.Equal(t, space.Caller{Node: "worker", Crew: "web", Role: "dev"}, c)
	}

	info, err := r.Head(putCtx(t))
	require.NoError(t, err)
	require.Len(t, info.Files, 1)

	got, err := r.Read(putCtx(t), "", info.Files[0])
	require.NoError(t, err)
	assert.Equal(t, home.file, got)

	revs, more, err := r.Log(putCtx(t), "")
	require.NoError(t, err)
	assert.False(t, more)
	assert.Equal(t, "worker", revs[0].Node)
}

// rawSpace opens a session to hub and sends one request as sign makes it, then reads the answer.
func rawSpace(t *testing.T, member *Node, transport Transport, reqs ...func(c *conn) wire) []wire {
	t.Helper()

	rw, c, err := member.terminalConnect(putCtx(t), transport, "hub")
	require.NoError(t, err)

	defer func() { _ = rw.Close() }()

	var out []wire

	for _, mk := range reqs {
		require.NoError(t, c.send(mk(c)))

		var w wire
		require.NoError(t, c.dec.Decode(&w))

		out = append(out, w)
	}

	return out
}

func signedHead(key ed25519.PrivateKey, seq int64) func(c *conn) wire {
	return func(c *conn) wire {
		req := SpaceRequest{Seq: seq, Org: "acme", Crew: "web"}
		req.Sig = ed25519.Sign(key, spaceMessage(opSpaceHead, c.serverKey, c.challenge, req))

		return wire{Op: opSpaceHead, Space: &req}
	}
}

// A request signed by another key than the session's, or played again on the session, is refused; the session goes on.
func TestSpaceRequestRefusals(t *testing.T) {
	member, home, transport := spaceWorld(t)

	_, other, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)

	got := rawSpace(t, member, transport, signedHead(other, 1), signedHead(member.Key, 1), signedHead(member.Key, 1),
		signedHead(member.Key, 2))
	require.Len(t, got, 4)

	assert.Equal(t, "err", got[0].Op)
	assert.Contains(t, got[0].Err, "not signed by the node of this session")
	assert.Equal(t, opSpaceResult, got[1].Op)
	assert.Equal(t, "err", got[2].Op)
	assert.Contains(t, got[2].Err, "played again")
	assert.Equal(t, opSpaceResult, got[3].Op)

	var res SpaceResult
	require.NoError(t, json.Unmarshal(got[3].Data, &res))
	assert.Equal(t, int64(2), res.Seq)
	assert.Len(t, home.callers, 2, "home is asked only for the requests taken")
}

// An answer a relay altered, or one to another request, is not taken: home signs what it answered, for the session and the
// request.
func TestSpaceAnswerIsHomes(t *testing.T) {
	member, _, transport := spaceWorld(t)

	rw, c, err := member.terminalConnect(putCtx(t), transport, "hub")
	require.NoError(t, err)

	defer func() { _ = rw.Close() }()

	require.NoError(t, c.send(signedHead(member.Key, 1)(c)))

	w, err := c.expect(opSpaceResult)
	require.NoError(t, err)
	require.NoError(t, c.verifyResult(w, "ok", spaceDigest(opSpaceHead, 1, w.Data)), "home's own answer is taken")

	assert.Error(t, c.verifyResult(w, "ok", spaceDigest(opSpaceHead, 2, w.Data)), "not as the answer to another request")
	assert.Error(t, c.verifyResult(w, "ok", spaceDigest(opSpaceLog, 1, w.Data)), "nor to another op")

	altered := bytes.Replace(w.Data, []byte("web/big.bin"), []byte("web/bad.bin"), 1)
	require.NotEqual(t, w.Data, altered)
	assert.Error(t, c.verifyResult(w, "ok", spaceDigest(opSpaceHead, 1, altered)), "nor what a relay altered")
}

// A home error is the caller's error, and the publication is not taken for decided.
func TestSpaceHomeErrorIsTheError(t *testing.T) {
	member, _, transport := spaceWorld(t)
	transport.services["hub"] = &TerminalServices{Space: errHome{&fakeHome{}}}

	s, err := member.OpenSpace(putCtx(t), transport, "hub")
	require.NoError(t, err)

	defer func() { _ = s.Close() }()

	_, err = SpaceRemote{S: s, Org: "acme", Crew: "web"}.Head(putCtx(t))
	require.ErrorContains(t, err, "not bound to crew web")
}

type errHome struct{ *fakeHome }

func (errHome) Head(context.Context, string, space.Caller, string) (space.HeadInfo, error) {
	return space.HeadInfo{}, errors.New("node worker is not bound to crew web")
}

// bigHome is a home whose head and history are as big as a space may be: heads of 50,000 files of 204-byte paths, and
// 200 revisions of 1,000 items each. Each head it is asked for without a revision is a new one; one asked for by revision
// is that one.
type bigHome struct {
	fakeHome

	mu    sync.Mutex
	heads int
	revs  []string
	logs  int
}

func bigRev(prefix byte, i int) string {
	return fmt.Sprintf("%c%039x", prefix, i)
}

func bigPath(i int) string { return "web/" + strings.Repeat("a", 195) + fmt.Sprintf("%05d", i) }

func (h *bigHome) Head(_ context.Context, _ string, _ space.Caller, rev string) (space.HeadInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.revs = append(h.revs, rev)

	if rev == "" {
		h.heads++
		rev = bigRev('a', h.heads)
	}

	info := space.HeadInfo{Rev: rev, History: 1 << 30, Files: make([]space.File, 0, 50000)}
	for i := range 50000 {
		info.Files = append(info.Files, space.File{Path: bigPath(i), Size: 1, SHA256: space.Sum([]byte(rev))})
	}

	return info, nil
}

func (h *bigHome) Log(_ context.Context, _ string, _ space.Caller, since string) ([]space.Revision, bool, error) {
	h.mu.Lock()
	h.logs++
	h.mu.Unlock()

	from := 0
	if since != "" {
		_, _ = fmt.Sscanf(since[1:], "%x", &from)
	}

	var out []space.Revision

	for i := from + 1; i <= 200 && len(out) < space.LogMax; i++ {
		items := make([]space.Item, 0, space.MaxItems)
		for j := range space.MaxItems {
			items = append(items, space.Item{Action: space.ActionPut, Path: bigPath(j), SHA256: space.Sum(nil)})
		}

		out = append(out, space.Revision{Rev: bigRev('b', i), Parent: bigRev('b', i-1), OpID: space.NewOpID(), Role: "dev",
			Node: "worker", Crew: "web", Items: items})
	}

	return out, false, nil
}

// A head and a history as big as a space may hold come over a real session in pages, each well under the frame limit: one
// whole answer would not pass it. Every page of a head is of the revision its first page gave, though home's head moves.
func TestSpaceHeadAndLogComeInPages(t *testing.T) {
	member, _, transport := spaceWorld(t)
	home := &bigHome{}
	transport.services["hub"] = &TerminalServices{Space: home}

	whole, err := home.Head(putCtx(t), "acme", space.Caller{}, "")
	require.NoError(t, err)

	raw, err := json.Marshal(SpaceResult{Head: &whole})
	require.NoError(t, err)
	require.Greater(t, len(raw)*4/3, frameMax, "the head is past what one answer can carry")

	home.heads, home.revs = 0, nil

	// The session lives as long as the context it was dialed with: a head of 50000 files and 200 full revisions take
	// longer than putCtx's 5s under the race detector, and past a minute on a loaded CI runner, so this test's session and
	// calls get three.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	s, err := member.OpenSpace(ctx, transport, "hub")
	require.NoError(t, err)

	defer func() { _ = s.Close() }()

	r := SpaceRemote{S: s, Org: "acme", Crew: "web"}

	info, err := r.Head(ctx)
	require.NoError(t, err)
	require.Len(t, info.Files, 50000)
	assert.Equal(t, bigRev('a', 1), info.Rev)
	assert.Equal(t, whole.Files[len(whole.Files)-1].Path, info.Files[len(info.Files)-1].Path)
	assert.Equal(t, space.Sum([]byte(info.Rev)), info.Files[49999].SHA256, "the last page is of the first page's revision")

	require.Greater(t, len(home.revs), 3, "the head came in pages")
	assert.Equal(t, "", home.revs[0])

	for _, rev := range home.revs[1:] {
		assert.Equal(t, info.Rev, rev, "every page after the first names its revision")
	}

	var got []space.Revision

	for since := ""; ; {
		revs, more, err := r.Log(ctx, since)
		require.NoError(t, err)

		got = append(got, revs...)
		if !more {
			break
		}

		since = revs[len(revs)-1].Rev
	}

	require.Len(t, got, 200)
	assert.Equal(t, bigRev('b', 200), got[199].Rev)
	assert.Len(t, got[199].Items, space.MaxItems)
	assert.Greater(t, home.logs, 3, "the history came in pages")
}
