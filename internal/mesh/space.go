package mesh

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strconv"

	"github.com/iamnikolie/zmina/internal/space"
)

// The shared space of an organization travels between a member node and the space's home under the word org_space (v1): a
// member node hands its publications over and reads home's head, history and files. Every request is the calling node's own,
// signed with its key for this session (the home node's key, the challenge it chose, a sequence that only goes up), so a relay
// that carries the session can neither make one up nor play one again; every answer is home's own, signed for the session and
// the request it answers. Content goes in chunks of at most space.StageMax, each checked, never inside an envelope.

// Ops of the shared space, and the one answer they get.
const (
	opSpacePublish = "space/publish"
	opSpaceStage   = "space/stage"
	opSpaceHead    = "space/head"
	opSpaceLog     = "space/log"
	opSpaceRead    = "space/read"
	opSpaceResult  = "space/result"
)

// spaceOpMax is the most bytes of a publication's operation one request carries: an operation holds at most space.MaxItems
// items, each a path and a hash.
const spaceOpMax = 2 << 20

// spacePageMax is the most bytes of JSON the files of a head or the revisions of a log one answer carries, before the
// envelope encodes them (base64, a third more): an answer stays well under frameMax however big the space and its
// history are. A page holds at least one entry, and the largest one (a revision of space.MaxItems moves of the
// longest paths) encodes under frameMax too.
const spacePageMax = 4 << 20

// SpaceRequest is what a member node asks of the space's home. Its node is the one the session proved; Crew is the crew it
// speaks for (home checks that the declaration binds that crew to that node), Role the role it reports, as data.
type SpaceRequest struct {
	Seq  int64  `json:"seq"`
	Org  string `json:"org"`
	Crew string `json:"crew"`
	Role string `json:"role,omitempty"`
	// Op is the operation a publish hands over, as its journal holds it.
	Op []byte `json:"op,omitempty"`
	// OpID, SHA256, Offset and Data are a chunk of content a stage carries; SHA256, Offset and Max what a read asks for.
	OpID   string `json:"op_id,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Offset int64  `json:"offset,omitempty"`
	Data   []byte `json:"data,omitempty"`
	Max    int    `json:"max,omitempty"`
	// Since is the last revision the caller's log holds (a log).
	Since string `json:"since,omitempty"`
	// Rev and After are where a head read in pages goes on: the revision its first page gave, and the last path read. Rev is
	// also the revision a read is of (none: the head).
	Rev   string `json:"rev,omitempty"`
	After string `json:"after,omitempty"`
	Sig   []byte `json:"sig,omitempty"`
}

// spaceMessage is what the calling node signs of a request: the op, the key of the home node it is for, the challenge that node
// chose for the session, and the request.
func spaceMessage(op string, server ed25519.PublicKey, challenge []byte, req SpaceRequest) []byte {
	req.Sig = nil
	raw, _ := json.Marshal(req)

	return []byte(fmt.Sprintf("zmina-space-v1\x00%s\x00%x\x00%x\x00%s", op, []byte(server), challenge, raw))
}

// SpaceResult is home's answer to a request of the shared space: the part of it the op fills.
type SpaceResult struct {
	Seq int64 `json:"seq"`
	// Outcome is what home decided of a publish.
	Outcome *space.Outcome `json:"outcome,omitempty"`
	// Have is how many bytes of the content a stage carried home now holds, Decided that its publication has an outcome.
	Have    int64 `json:"have,omitempty"`
	Decided bool  `json:"decided,omitempty"`
	// Head is home's head (head): a page of its files, the ones after the path the request named.
	Head *space.HeadInfo `json:"head,omitempty"`
	// Revisions are the revisions after the one a log named.
	Revisions []space.Revision `json:"revisions,omitempty"`
	// More says that more files of the head, or more revisions, follow this page.
	More bool `json:"more,omitempty"`
	// Data is a chunk of a file (read), Size the file's whole size.
	Data []byte `json:"data,omitempty"`
	Size int64  `json:"size,omitempty"`
}

// spaceDigest is a hash of an answer, its op and the sequence of the request it answers, which home signs.
func spaceDigest(op string, seq int64, data []byte) []byte {
	h := sha256.New()

	for _, b := range [][]byte{[]byte(op), []byte(strconv.FormatInt(seq, 10)), data} {
		var n [8]byte

		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}

	return h.Sum(nil)
}

// SpaceHome is the space's home on this node, as the mesh serves it: each call is for a caller whose node the session proved, and
// home checks against the organization's declaration it holds that it serves that caller.
type SpaceHome interface {
	Publish(ctx context.Context, org string, c space.Caller, op []byte) (space.Outcome, error)
	Stage(ctx context.Context, org string, c space.Caller, id, sum string, offset int64, data []byte) (have int64, decided bool, err error)
	Head(ctx context.Context, org string, c space.Caller, rev string) (space.HeadInfo, error)
	Log(ctx context.Context, org string, c space.Caller, since string) ([]space.Revision, bool, error)
	Read(ctx context.Context, org string, c space.Caller, rev, sum string, offset int64, max int) ([]byte, int64, error)
}

// orgSpaceCapabilityMessage is what a node signs to say it speaks org_space (v1): the side and the other side's nonce.
func orgSpaceCapabilityMessage(side string, nonce []byte) []byte {
	return []byte(fmt.Sprintf("zmina-org-space-v1\x00%s\x00%x", side, nonce))
}

func (n *Node) orgSpaceSig(side string, nonce []byte) []byte {
	return ed25519.Sign(n.Key, orgSpaceCapabilityMessage(side, nonce))
}

// serveSpace answers one request of the shared space on c. A request it refuses gets an err line and the session goes on; the
// error it returns is the session's end.
func (n *Node) serveSpace(ctx context.Context, c *conn, w wire, s *TerminalServices) error {
	res, err := n.spaceAnswer(ctx, c, w, s)
	if err != nil {
		return c.send(wire{Op: "err", Err: err.Error()})
	}

	data, err := json.Marshal(res)
	if err != nil {
		return c.send(wire{Op: "err", Err: err.Error()})
	}

	return c.send(wire{Op: opSpaceResult, Data: data, ResultSig: n.resultSig(c, opSpaceResult, "ok", spaceDigest(w.Op, res.Seq, data))})
}

func (n *Node) spaceAnswer(ctx context.Context, c *conn, w wire, s *TerminalServices) (SpaceResult, error) {
	req := w.Space

	switch {
	case !c.peer.OrgSpace:
		return SpaceResult{}, errors.New("the shared space needs both nodes to say org_space: update zmina on the calling node")
	case s == nil || s.Space == nil:
		return SpaceResult{}, errors.New("no shared space is served here; update zmina on this node")
	case req == nil:
		return SpaceResult{}, errors.New("a request of the shared space carries one")
	case len(c.callerKey) != ed25519.PublicKeySize || !ed25519.Verify(c.callerKey, spaceMessage(w.Op, n.Cert.Key, c.challenge, *req), req.Sig):
		return SpaceResult{}, errors.New("this request is not signed by the node of this session, for it: it is refused")
	case req.Seq <= c.spaceSeq:
		return SpaceResult{}, fmt.Errorf("request %d after %d on this session: one played again is refused", req.Seq, c.spaceSeq)
	case !plainCrew.MatchString(req.Org):
		return SpaceResult{}, fmt.Errorf("organization %q: an organization's name, no path", Plain(req.Org))
	case !plainCrew.MatchString(req.Crew):
		return SpaceResult{}, fmt.Errorf("crew %q: a crew's name, no path", Plain(req.Crew))
	}

	c.spaceSeq = req.Seq
	caller := space.Caller{Node: c.peer.Name, Crew: req.Crew, Role: req.Role}
	res := SpaceResult{Seq: req.Seq}

	var err error

	switch w.Op {
	case opSpacePublish:
		if len(req.Op) == 0 || len(req.Op) > spaceOpMax {
			return SpaceResult{}, fmt.Errorf("an operation is 1 to %d bytes, not %d", spaceOpMax, len(req.Op))
		}

		var out space.Outcome

		out, err = s.Space.Publish(ctx, req.Org, caller, req.Op)
		res.Outcome = &out
	case opSpaceStage:
		if len(req.Data) > space.StageMax || req.Offset < 0 {
			return SpaceResult{}, fmt.Errorf("a chunk is at most %d bytes at an offset of 0 or more", space.StageMax)
		}

		res.Have, res.Decided, err = s.Space.Stage(ctx, req.Org, caller, req.OpID, req.SHA256, req.Offset, req.Data)
	case opSpaceHead:
		var h space.HeadInfo

		if h, err = s.Space.Head(ctx, req.Org, caller, req.Rev); err == nil {
			h.Files, res.More = headPage(h.Files, req.After)
		}

		res.Head = &h
	case opSpaceLog:
		var more bool

		if res.Revisions, more, err = s.Space.Log(ctx, req.Org, caller, req.Since); err == nil {
			res.Revisions, res.More = page(res.Revisions)
			res.More = res.More || more
		}
	case opSpaceRead:
		if req.Max <= 0 || req.Max > space.StageMax || req.Offset < 0 {
			return SpaceResult{}, fmt.Errorf("a read is 1 to %d bytes at an offset of 0 or more", space.StageMax)
		}

		res.Data, res.Size, err = s.Space.Read(ctx, req.Org, caller, req.Rev, req.SHA256, req.Offset, req.Max)
	}

	return res, err
}

// headPage is the page of files, sorted by path, that comes after the path after: as many as spacePageMax holds, and
// whether more follow.
func headPage(files []space.File, after string) ([]space.File, bool) {
	from := 0
	if after != "" {
		from = sort.Search(len(files), func(i int) bool { return files[i].Path > after })
	}

	return page(files[from:])
}

// page is the first entries of all that spacePageMax holds as JSON, at least one, and whether some were left out.
func page[T any](all []T) ([]T, bool) {
	size := 0

	for i, e := range all {
		raw, err := json.Marshal(e)
		if err != nil {
			return all[:i], i < len(all)
		}

		size += len(raw) + 1
		if i > 0 && size > spacePageMax {
			return all[:i], true
		}
	}

	return all, false
}

// SpaceSession is a session with the home of a shared space, from a member node: what it asks there is this node's, signed.
type SpaceSession struct {
	n    *Node
	rw   io.ReadWriteCloser
	c    *conn
	seq  int64
	Home string
}

// OpenSpace opens a session with node, the home of a shared space. It is refused before anything is asked when node did not
// say org_space in it, so an older zmina is never sent an op it does not know.
func (n *Node) OpenSpace(ctx context.Context, t Transport, node string) (*SpaceSession, error) {
	rw, c, err := n.terminalConnect(ctx, t, node)
	if err != nil {
		return nil, err
	}

	if !c.peer.OrgSpace || len(c.serverKey) != ed25519.PublicKeySize {
		_ = rw.Close()

		return nil, fmt.Errorf("%s did not say org_space in this session: a zmina from before the shared space; update it", node)
	}

	return &SpaceSession{n: n, rw: rw, c: c, Home: node}, nil
}

// Close ends the session.
func (s *SpaceSession) Close() error {
	_ = s.c.send(wire{Op: "bye"})

	return s.rw.Close()
}

// call asks op of home and returns its answer, checked to be home's own for this request.
func (s *SpaceSession) call(op string, req SpaceRequest) (SpaceResult, error) {
	s.seq++
	req.Seq = s.seq
	req.Sig = ed25519.Sign(s.n.Key, spaceMessage(op, s.c.serverKey, s.c.challenge, req))

	if err := s.c.send(wire{Op: op, Space: &req}); err != nil {
		return SpaceResult{}, err
	}

	w, err := s.c.expect(opSpaceResult)
	if err != nil {
		return SpaceResult{}, fmt.Errorf("%s: %w", s.Home, err)
	}

	if err := s.c.verifyResult(w, "ok", spaceDigest(op, req.Seq, w.Data)); err != nil {
		return SpaceResult{}, fmt.Errorf("%s: %w", s.Home, err)
	}

	var res SpaceResult
	if err := json.Unmarshal(w.Data, &res); err != nil {
		return SpaceResult{}, fmt.Errorf("%s: its answer does not read: %w", s.Home, err)
	}

	if res.Seq != req.Seq {
		return SpaceResult{}, fmt.Errorf("%s answered request %d, not %d", s.Home, res.Seq, req.Seq)
	}

	return res, nil
}

// SpaceRemote is the home of organization Org's space reached over a session, for crew Crew of this node: what a refresh
// hands over and reads (space.Remote).
type SpaceRemote struct {
	S    *SpaceSession
	Org  string
	Crew string
}

var _ space.Remote = SpaceRemote{}

// publishRounds is how many times a publication is handed over at most in one refresh: home asks for content it does not hold,
// it is sent, and the publication is handed over again.
const publishRounds = 4

// Publish hands e over to home, sending the content home asks for in chunks, and returns what home decided.
func (r SpaceRemote) Publish(ctx context.Context, e space.Entry, blob func(sum string) ([]byte, error)) (space.Outcome, error) {
	raw, err := e.Op.Encode()
	if err != nil {
		return space.Outcome{}, err
	}

	for range publishRounds {
		res, err := r.S.call(opSpacePublish, SpaceRequest{Org: r.Org, Crew: e.Meta.Crew, Role: e.Meta.Role, Op: raw})
		if err != nil {
			return space.Outcome{}, err
		}

		out := res.Outcome
		if out == nil {
			return space.Outcome{}, fmt.Errorf("%s: its answer to publication %s holds no outcome", r.S.Home, e.Op.OpID)
		}

		if out.OpID != e.Op.OpID {
			return space.Outcome{}, fmt.Errorf("%s: its answer to publication %s is of %s", r.S.Home, e.Op.OpID, Plain(out.OpID))
		}

		if out.Status != space.Need {
			out.Reason = Plain(clip(out.Reason, putTextMax))

			return *out, nil
		}

		for _, want := range out.Need {
			decided, err := r.stage(ctx, e, want, blob)
			if err != nil {
				return space.Outcome{}, err
			}

			if decided {
				break
			}
		}
	}

	return space.Outcome{}, fmt.Errorf("%s: publication %s still wants content after %d rounds", r.S.Home, e.Op.OpID, publishRounds)
}

// stage sends home the content of want from where home's copy ends.
func (r SpaceRemote) stage(ctx context.Context, e space.Entry, want space.Want, blob func(string) ([]byte, error)) (bool, error) {
	b, err := blob(want.SHA256)
	if errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("publication %s: home wants content %s the journal does not hold", e.Op.OpID, want.SHA256)
	}

	if err != nil {
		return false, err
	}

	have := want.Have
	if have < 0 || have > int64(len(b)) {
		have = 0
	}

	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}

		end := min(int64(len(b)), have+space.StageMax)

		res, err := r.S.call(opSpaceStage, SpaceRequest{Org: r.Org, Crew: e.Meta.Crew, Role: e.Meta.Role, OpID: e.Op.OpID,
			SHA256: want.SHA256, Offset: have, Data: b[have:end]})
		if err != nil {
			return false, err
		}

		if res.Decided || res.Have >= int64(len(b)) {
			return res.Decided, nil
		}

		switch {
		case res.Have < 0:
			return false, fmt.Errorf("%s holds %d bytes of content %s", r.S.Home, res.Have, want.SHA256)
		case res.Have == have:
			// Home took nothing of a chunk that starts where it said its copy ends.
			return false, fmt.Errorf("%s took none of content %s at %d", r.S.Home, want.SHA256, have)
		}

		// Home's copy ends elsewhere than this chunk began (another refresh sent part of it): go on from there.
		have = res.Have
	}
}

// Head is home's head, read in pages: every page after the first is of the revision the first gave, so the files are
// of one head whatever lands meanwhile. The files come sorted by path, each path once, and no more than a space holds.
func (r SpaceRemote) Head(_ context.Context) (space.HeadInfo, error) {
	var info space.HeadInfo

	req := SpaceRequest{Org: r.Org, Crew: r.Crew}

	for first := true; ; first = false {
		res, err := r.S.call(opSpaceHead, req)
		if err != nil {
			return space.HeadInfo{}, err
		}

		if res.Head == nil {
			return space.HeadInfo{}, fmt.Errorf("%s: its answer holds no head", r.S.Home)
		}

		if first {
			info = space.HeadInfo{Rev: res.Head.Rev, History: res.Head.History, Files: []space.File{}}
		} else if res.Head.Rev != info.Rev {
			return space.HeadInfo{}, fmt.Errorf("%s gave a page of revision %s for a head of %s", r.S.Home, res.Head.Rev, info.Rev)
		}

		for _, f := range res.Head.Files {
			if len(info.Files) > 0 && f.Path <= req.After {
				return space.HeadInfo{}, fmt.Errorf("%s gave the head's files out of order: %q after %q", r.S.Home, f.Path, req.After)
			}

			info.Files = append(info.Files, f)
			req.After = f.Path
		}

		if len(info.Files) > space.MaxFiles {
			return space.HeadInfo{}, fmt.Errorf("%s gave a head of more than %d files, more than a space holds", r.S.Home, space.MaxFiles)
		}

		if !res.More {
			return info, nil
		}

		if len(res.Head.Files) == 0 || info.Rev == "" {
			return space.HeadInfo{}, fmt.Errorf("%s said more files follow and gave none", r.S.Home)
		}

		req.Rev = info.Rev
	}
}

// Log is home's history after since.
func (r SpaceRemote) Log(_ context.Context, since string) ([]space.Revision, bool, error) {
	res, err := r.S.call(opSpaceLog, SpaceRequest{Org: r.Org, Crew: r.Crew, Since: since})
	if err != nil {
		return nil, false, err
	}

	if len(res.Revisions) > space.LogMax {
		return nil, false, fmt.Errorf("%s sent %d revisions, more than the %d one log holds", r.S.Home, len(res.Revisions), space.LogMax)
	}

	return res.Revisions, res.More, nil
}

// Read is a file of home's head, or of revision rev on the way to it, read in chunks; the caller checks it against its
// size and hash. A home from before a read named its revision reads the head whatever rev says: content is named by its
// hash, so what it sends is the right content or none.
func (r SpaceRemote) Read(ctx context.Context, rev string, f space.File) ([]byte, error) {
	if f.Size < 0 || f.Size > space.MaxFile {
		return nil, fmt.Errorf("%s: %d bytes", f.Path, f.Size)
	}

	out := make([]byte, 0, f.Size)

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		res, err := r.S.call(opSpaceRead, SpaceRequest{Org: r.Org, Crew: r.Crew, Rev: rev, SHA256: f.SHA256, Offset: int64(len(out)),
			Max: space.StageMax})
		if err != nil {
			return nil, err
		}

		if res.Size != f.Size {
			return nil, fmt.Errorf("%s: home holds %d bytes of it, its head names %d", f.Path, res.Size, f.Size)
		}

		if len(res.Data) == 0 && int64(len(out)) < f.Size {
			return nil, fmt.Errorf("%s: home sent nothing at %d of %d bytes", f.Path, len(out), f.Size)
		}

		if int64(len(out)+len(res.Data)) > f.Size {
			return nil, fmt.Errorf("%s: home sent more than its %d bytes", f.Path, f.Size)
		}

		out = append(out, res.Data...)
		if int64(len(out)) == f.Size {
			return out, nil
		}
	}
}
