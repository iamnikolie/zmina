package mesh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/space"
	"github.com/iamnikolie/zmina/internal/transcript"
)

const trSession = "0b9a2f4e-1c2d-4e5f-8a9b-0c1d2e3f4a5b"

// trTarget is the taking side of a conversation in a test: a stage and a namespace in temp dirs, placing for dir, as the node's
// service does. It records every chunk it was given.
type trTarget struct {
	stage         transcript.Stage
	ns, dir, home string

	mu    sync.Mutex
	calls []TranscriptCall
}

func newTrTarget(t *testing.T) *trTarget {
	t.Helper()

	root := t.TempDir()

	return &trTarget{stage: transcript.Stage{Dir: filepath.Join(root, "stage")}, ns: filepath.Join(root, "ns"),
		dir: filepath.Join(root, "home", "work"), home: filepath.Join(root, "home")}
}

func (g *trTarget) take(c TranscriptCall) (TranscriptResult, error) {
	g.mu.Lock()
	g.calls = append(g.calls, c)
	g.mu.Unlock()

	tr := transcript.Transfer{ID: c.Transfer, Session: c.Session, Sum: c.SHA256, Size: c.Size, From: c.Node, Role: c.Role}

	have, done, err := g.stage.Put(tr, c.Offset, c.Data)
	switch {
	case err != nil:
		return TranscriptResult{}, err
	case done != nil:
		return TranscriptResult{Have: have, Placed: true, Path: done.Placed.Path}, nil
	case have < c.Size:
		return TranscriptResult{Have: have}, nil
	}

	data, err := g.stage.Data(tr)
	if err != nil {
		return TranscriptResult{}, err
	}

	p, err := transcript.Place(g.ns, g.dir, g.home, data, c.SHA256, nil)
	if err != nil {
		return TranscriptResult{}, err
	}

	if _, err := g.stage.Finish(tr, p, time.Now()); err != nil {
		return TranscriptResult{}, err
	}

	return TranscriptResult{Have: have, Placed: true, Path: p.Path}, nil
}

func (g *trTarget) taken() []TranscriptCall {
	g.mu.Lock()
	defer g.mu.Unlock()

	return append([]TranscriptCall(nil), g.calls...)
}

// trWorld is two nodes of a crew over pipes: worker sends a conversation, hub takes it into its trTarget.
func trWorld(t *testing.T) (worker *Node, target *trTarget, transport *boundPipes) {
	t.Helper()

	_, worker, target, transport = trWorldOwned(t)

	return worker, target, transport
}

func trWorldOwned(t *testing.T) (owner, worker *Node, target *trTarget, transport *boundPipes) {
	t.Helper()

	owner = newOwner(t, "owner")
	worker = enroll(t, owner, "worker")
	hub := enroll(t, owner, "hub")
	addPeer(t, worker, "hub")

	target = newTrTarget(t)
	transport = &boundPipes{nodes: map[string]*Node{"hub": hub}, services: map[string]*TerminalServices{"hub": {Transcript: target.take}}}

	return owner, worker, target, transport
}

// bigBundle packs a conversation of the worker's namespace whose jsonl is over size bytes, of lines that name the worker's dir.
func bigBundle(t *testing.T, size int) (transcript.Bundle, string) {
	t.Helper()

	root := t.TempDir()
	home := filepath.Join(root, "home")
	dir := filepath.Join(home, "src", "acme")
	ns := filepath.Join(root, "ns")

	proj, err := transcript.ProjectDir(ns, dir)
	require.NoError(t, err)

	var body bytes.Buffer

	noise := make([]byte, 3000)

	for body.Len() < size {
		_, _ = rand.Read(noise)

		raw, err := json.Marshal(map[string]any{"type": "user", "sessionId": trSession, "cwd": dir, "message": noise})
		require.NoError(t, err)

		body.Write(raw)
		body.WriteByte('\n')
	}

	require.NoError(t, os.MkdirAll(filepath.Join(proj, trSession, "subagents"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(proj, trSession+".jsonl"), body.Bytes(), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(proj, trSession, "subagents", "agent-a1.jsonl"), body.Bytes()[:1000], 0o600))

	b, err := transcript.Pack(ns, dir, home, trSession)
	require.NoError(t, err)

	return b, dir
}

func trSend(data []byte) TranscriptSend {
	return TranscriptSend{Crew: "acme", Role: "dev", Session: trSession, Transfer: "tr-0123456789ab", Data: data}
}

// A conversation over a chunk goes in several signed chunks of at most StageMax, from the node that sends it; the target places it
// under its own namespace for its own dir, and the sender gets where.
func TestTranscriptGoesInChunksAndIsPlaced(t *testing.T) {
	worker, target, transport := trWorld(t)
	b, srcDir := bigBundle(t, space.StageMax+space.StageMax/2)
	require.Greater(t, len(b.Data), space.StageMax)

	res, err := worker.SendTranscript(putCtx(t), transport, "hub", trSend(b.Data))
	require.NoError(t, err)
	assert.True(t, res.Placed)

	calls := target.taken()
	require.GreaterOrEqual(t, len(calls), 2, "more than one chunk")

	var got int

	for i, c := range calls {
		assert.LessOrEqual(t, len(c.Data), space.StageMax)
		assert.Equal(t, int64(got), c.Offset, "chunk %d goes on where the last ended", i)
		assert.Equal(t, "worker", c.Node, "the session's node is the sender")
		assert.Equal(t, b.Sum, c.SHA256)
		got += len(c.Data)
	}

	assert.Equal(t, len(b.Data), got)

	proj, err := transcript.ProjectDir(target.ns, target.dir)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(proj, trSession+".jsonl"), res.Path)

	placed, err := os.ReadFile(res.Path)
	require.NoError(t, err)
	assert.NotContains(t, string(placed), srcDir, "the sender's dir is rewritten")
	assert.Contains(t, string(placed), `"cwd":"`+target.dir+`"`)
	assert.FileExists(t, filepath.Join(proj, trSession, "subagents", "agent-a1.jsonl"))
}

// A sending cut short goes on where the target's copy ends: what it holds is not sent again.
func TestTranscriptSentAgainGoesOnWhereTheTargetsCopyEnds(t *testing.T) {
	worker, target, transport := trWorld(t)
	b, _ := bigBundle(t, space.StageMax+space.StageMax/2)
	tr := transcript.Transfer{ID: "tr-0123456789ab", Session: trSession, Sum: b.Sum, Size: int64(len(b.Data)), From: "worker", Role: "dev"}

	have, _, err := target.stage.Put(tr, 0, b.Data[:space.StageMax])
	require.NoError(t, err)
	require.Equal(t, int64(space.StageMax), have)

	res, err := worker.SendTranscript(putCtx(t), transport, "hub", trSend(b.Data))
	require.NoError(t, err)
	assert.True(t, res.Placed)

	var sent int
	for _, c := range target.taken() {
		if c.Offset >= int64(space.StageMax) {
			sent += len(c.Data)
		}
	}

	assert.Equal(t, len(b.Data)-space.StageMax, sent, "only the rest went again in a chunk the target took")

	// Once placed, the same transfer is answered where it went, and places nothing again.
	res2, err := worker.SendTranscript(putCtx(t), transport, "hub", trSend(b.Data))
	require.NoError(t, err)
	assert.Equal(t, res.Path, res2.Path)
}

// A conversation over transcript.Max is refused before any node is reached.
func TestTranscriptOverMaxIsRefusedBeforeConnecting(t *testing.T) {
	worker, _, _ := trWorld(t)

	dialed := false
	transport := transportFunc(func(context.Context, Addr) (io.ReadWriteCloser, error) {
		dialed = true

		return nil, errors.New("unreachable")
	})

	_, err := worker.SendTranscript(putCtx(t), transport, "hub", trSend(make([]byte, transcript.Max+1)))
	require.ErrorContains(t, err, "1 to")
	_, err = worker.SendTranscript(putCtx(t), transport, "hub", trSend(nil))
	require.ErrorContains(t, err, "1 to")

	bad := trSend([]byte("x"))
	bad.Session = "../etc"
	_, err = worker.SendTranscript(putCtx(t), transport, "hub", bad)
	require.ErrorContains(t, err, "conversation")
	assert.False(t, dialed)
}

// signedChunk is a chunk of a small conversation at seq, signed by key for the session's node.
func signedChunk(key ed25519.PrivateKey, seq int64) func(c *conn) wire {
	return func(c *conn) wire {
		data := []byte("a chunk")
		req := TranscriptRequest{Seq: seq, Crew: "acme", Role: "dev", Session: trSession, Transfer: "tr-0123456789ab",
			SHA256: strings.Repeat("c", 64), Size: 100, Offset: 0, Data: data}
		req.Sig = ed25519.Sign(key, transcriptMessage(opTranscriptStage, c.serverKey, c.challenge, req))

		return wire{Op: opTranscriptStage, Transcript: &req}
	}
}

// A chunk signed by another key than the session's node, or played again on the session, is refused and reaches no service; the
// session goes on.
func TestTranscriptChunkRefusals(t *testing.T) {
	worker, target, transport := trWorld(t)

	_, other, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)

	got := rawSpace(t, worker, transport, signedChunk(other, 1), signedChunk(worker.Key, 1), signedChunk(worker.Key, 1),
		signedChunk(worker.Key, 2))
	require.Len(t, got, 4)

	assert.Equal(t, "err", got[0].Op)
	assert.Contains(t, got[0].Err, "not signed by the node of this session")
	assert.Equal(t, opTranscriptResult, got[1].Op)
	assert.Equal(t, "err", got[2].Op)
	assert.Contains(t, got[2].Err, "played again")
	assert.Equal(t, opTranscriptResult, got[3].Op)
	assert.Len(t, target.taken(), 2, "only the chunks taken reach the service")
}

// The signature covers the node it is for, the session's challenge and every field: a chunk altered or sent elsewhere is no chunk.
func TestTranscriptMessageBindsTheNodeAndTheChunk(t *testing.T) {
	_, key, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)

	pub := key.Public().(ed25519.PublicKey)
	server, _, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	other, _, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)

	ch := []byte("challenge")
	req := TranscriptRequest{Seq: 1, Crew: "acme", Role: "dev", Session: trSession, Transfer: "tr-0123456789ab", Size: 10, Data: []byte("x")}
	req.Sig = ed25519.Sign(key, transcriptMessage(opTranscriptStage, server, ch, req))

	assert.True(t, ed25519.Verify(pub, transcriptMessage(opTranscriptStage, server, ch, req), req.Sig))
	assert.False(t, ed25519.Verify(pub, transcriptMessage(opTranscriptStage, other, ch, req), req.Sig), "another node")
	assert.False(t, ed25519.Verify(pub, transcriptMessage(opTranscriptStage, server, []byte("other"), req), req.Sig), "another session")

	for name, alter := range map[string]func(*TranscriptRequest){
		"seq":    func(r *TranscriptRequest) { r.Seq = 2 },
		"role":   func(r *TranscriptRequest) { r.Role = "ops" },
		"data":   func(r *TranscriptRequest) { r.Data = []byte("y") },
		"offset": func(r *TranscriptRequest) { r.Offset = 1 },
	} {
		altered := req
		alter(&altered)
		assert.False(t, ed25519.Verify(pub, transcriptMessage(opTranscriptStage, server, ch, altered), req.Sig), name)
	}
}

// A node whose caller did not say crew_sync takes no conversation, nor does one with no service for it.
func TestTranscriptServerRefusesWithoutCrewSyncOrService(t *testing.T) {
	worker, target, _ := trWorld(t)
	w := signedChunk(worker.Key, 1)(&conn{})
	svc := &TerminalServices{Transcript: target.take}

	_, err := worker.transcriptAnswer(&conn{peer: Peer{Name: "old"}}, w, svc)
	require.ErrorContains(t, err, "crew_sync")

	_, err = worker.transcriptAnswer(&conn{peer: Peer{Name: "new", CrewSync: true}}, w, &TerminalServices{})
	require.ErrorContains(t, err, "takes no conversation")
	assert.Empty(t, target.taken())
}

// A node of a zmina from before this op says unknown op: the sender says to update it.
func TestTranscriptToAnOlderNodeSaysUpdateIt(t *testing.T) {
	owner, worker, _, _ := trWorldOwned(t)
	old := enroll(t, owner, "old")

	transport, sent := oldNodeSigning(t, old, func(h *wire, nonce []byte) {
		h.CrewSync = true
		h.CrewSyncSig = ed25519.Sign(old.Key, crewSyncCapabilityMessage("server", nonce))
	})
	addPeer(t, worker, "old")

	_, err := worker.SendTranscript(putCtx(t), transport, "old", trSend([]byte("a conversation")))
	require.ErrorContains(t, err, "update it")
	assert.Equal(t, []string{opTranscriptStage}, sent())
}

// A node that did not say crew_sync is sent nothing.
func TestTranscriptToANodeWithoutCrewSyncIsRefused(t *testing.T) {
	owner, worker, _, _ := trWorldOwned(t)
	old := enroll(t, owner, "old")
	addPeer(t, worker, "old")

	transport, sent := oldNode(t, old, nil)

	_, err := worker.SendTranscript(putCtx(t), transport, "old", trSend([]byte("a conversation")))
	require.ErrorContains(t, err, "did not say crew_sync")
	assert.NotContains(t, sent(), opTranscriptStage, "no chunk left this node")
}

// CheckTranscriptCall refuses what is no name or no size: the service never sees a path where a name goes.
func TestCheckTranscriptCall(t *testing.T) {
	ok := TranscriptCall{Crew: "acme", Role: "dev", Session: trSession, Transfer: "tr-0123456789ab", SHA256: strings.Repeat("a", 64),
		Size: 10, Data: []byte("x")}
	require.NoError(t, CheckTranscriptCall(ok))

	for name, c := range map[string]struct {
		alter func(*TranscriptCall)
		says  string
	}{
		"crew path":    {func(c *TranscriptCall) { c.Crew = "../x" }, "crew"},
		"role copy":    {func(c *TranscriptCall) { c.Role = "dev#2" }, "role"},
		"session path": {func(c *TranscriptCall) { c.Session = "a/b" }, "conversation"},
		"transfer":     {func(c *TranscriptCall) { c.Transfer = "tr-xyz" }, "transfer"},
		"sum":          {func(c *TranscriptCall) { c.SHA256 = "abc" }, "sha256"},
		"size zero":    {func(c *TranscriptCall) { c.Size = 0 }, "1 to"},
		"size over":    {func(c *TranscriptCall) { c.Size = transcript.Max + 1 }, "1 to"},
		"past size":    {func(c *TranscriptCall) { c.Offset = 10 }, "chunk"},
		"chunk big":    {func(c *TranscriptCall) { c.Size = transcript.Max; c.Data = make([]byte, space.StageMax+1) }, "chunk"},
	} {
		call := ok
		c.alter(&call)
		assert.ErrorContains(t, CheckTranscriptCall(call), c.says, name)
	}
}
