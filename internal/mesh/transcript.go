package mesh

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/space"
	"github.com/iamnikolie/zmina/internal/transcript"
)

// A Claude conversation of a role travels from one node of its crew to another as transcript/stage: the node that sends it is the one
// the conversation leaves, not the owner's, so each request is that node's own, signed with its key for this session (the target's
// key, the challenge it chose, a sequence that only goes up), as a request of the shared space is; every answer is the target's own,
// signed for the session and the request it answers. The conversation goes in chunks of at most space.StageMax, the whole at most
// transcript.Max, refused before a byte past it is read; only nodes that said crew_sync take or send it. Never through the org space.

const (
	opTranscriptStage  = "transcript/stage"
	opTranscriptResult = "transcript/result"
)

// TranscriptRequest is a chunk of a conversation one node sends another: of crew Crew's role Role, conversation Session, in transfer
// Transfer, whose whole is Size bytes with sha256 SHA256; Data are the bytes at Offset.
type TranscriptRequest struct {
	Seq      int64  `json:"seq"`
	Crew     string `json:"crew"`
	Role     string `json:"role"`
	Session  string `json:"session"`
	Transfer string `json:"transfer"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	Offset   int64  `json:"offset"`
	Data     []byte `json:"data,omitempty"`
	Sig      []byte `json:"sig,omitempty"`
}

// transcriptMessage is what the sending node signs of a request: the op, the key of the node it is for, the challenge that node
// chose for the session, and the request.
func transcriptMessage(op string, server ed25519.PublicKey, challenge []byte, req TranscriptRequest) []byte {
	req.Sig = nil
	raw, _ := json.Marshal(req)

	return []byte(fmt.Sprintf("zmina-transcript-v1\x00%s\x00%x\x00%x\x00%s", op, []byte(server), challenge, raw))
}

// TranscriptCall is a chunk as the target's service gets it, once the mesh has checked that the node of the session signed it for
// this node, and that its names and sizes are what they claim to be. Node is the node that sent it, as the session proved it.
type TranscriptCall struct {
	Node                                  string
	Crew, Role, Session, Transfer, SHA256 string
	Size, Offset                          int64
	Data                                  []byte
}

// TranscriptResult is the target's answer to a chunk: how many bytes of the conversation it holds, and once all of them came and
// matched their sum, that it placed it, and where (Path, its jsonl there).
type TranscriptResult struct {
	Seq    int64  `json:"seq"`
	Have   int64  `json:"have"`
	Placed bool   `json:"placed,omitempty"`
	Path   string `json:"path,omitempty"`
}

// CheckTranscriptCall refuses a chunk whose names, ids or sizes are not what they claim to be: no path, no option, no command is a
// crew, a role, a conversation or a transfer.
func CheckTranscriptCall(c TranscriptCall) error {
	switch {
	case !plainCrew.MatchString(c.Crew):
		return fmt.Errorf("crew %q: a crew's name, no path", Plain(c.Crew))
	case !plainRole.MatchString(c.Role):
		return fmt.Errorf("role %q: a role's name (a copy, dev#2, does not hop)", Plain(c.Role))
	case !transcript.PlainSession(c.Session):
		return fmt.Errorf("conversation %q: an id of letters, digits and dashes", Plain(c.Session))
	case !transcript.PlainTransfer(c.Transfer):
		return fmt.Errorf("transfer %q: tr- and twelve hex digits", Plain(c.Transfer))
	case !plainSum.MatchString(c.SHA256):
		return errors.New("sha256: 64 hex digits")
	case c.Size <= 0 || c.Size > transcript.Max:
		return fmt.Errorf("a conversation of %d bytes: 1 to %d travel", c.Size, transcript.Max)
	case len(c.Data) > space.StageMax || c.Offset < 0 || c.Offset+int64(len(c.Data)) > c.Size:
		return fmt.Errorf("a chunk is at most %d bytes, at an offset of 0 or more, within the conversation's size", space.StageMax)
	}

	return nil
}

// serveTranscript answers one chunk on c. A chunk it refuses gets an err line and the session goes on; the error it returns is the
// session's end.
func (n *Node) serveTranscript(c *conn, w wire, s *TerminalServices) error {
	res, err := n.transcriptAnswer(c, w, s)
	if err != nil {
		return c.send(wire{Op: "err", Err: err.Error()})
	}

	data, err := json.Marshal(res)
	if err != nil {
		return c.send(wire{Op: "err", Err: err.Error()})
	}

	return c.send(wire{Op: opTranscriptResult, Data: data,
		ResultSig: n.resultSig(c, opTranscriptResult, "ok", spaceDigest(w.Op, res.Seq, data))})
}

func (n *Node) transcriptAnswer(c *conn, w wire, s *TerminalServices) (TranscriptResult, error) {
	req := w.Transcript

	switch {
	case !c.peer.CrewSync:
		return TranscriptResult{}, errors.New("a conversation travels only between nodes that say crew_sync: update zmina on the sending node")
	case s == nil || s.Transcript == nil:
		return TranscriptResult{}, errors.New("this node takes no conversation; update zmina on it")
	case req == nil:
		return TranscriptResult{}, errors.New("a chunk of a conversation carries one")
	case len(c.callerKey) != ed25519.PublicKeySize ||
		!ed25519.Verify(c.callerKey, transcriptMessage(w.Op, n.Cert.Key, c.challenge, *req), req.Sig):
		return TranscriptResult{}, errors.New("this chunk is not signed by the node of this session, for it: it is refused")
	case req.Seq <= c.transcriptSeq:
		return TranscriptResult{}, fmt.Errorf("chunk %d after %d on this session: one played again is refused", req.Seq, c.transcriptSeq)
	}

	call := TranscriptCall{Node: c.peer.Name, Crew: req.Crew, Role: req.Role, Session: req.Session, Transfer: req.Transfer,
		SHA256: req.SHA256, Size: req.Size, Offset: req.Offset, Data: req.Data}
	if err := CheckTranscriptCall(call); err != nil {
		return TranscriptResult{}, err
	}

	c.transcriptSeq = req.Seq

	res, err := s.Transcript(call)
	res.Seq = req.Seq

	return res, err
}

// TranscriptSend is a conversation this node sends: of crew Crew's role Role, conversation Session, packed as Data, in transfer
// Transfer (one id for every try of the same sending, so a try that was cut short goes on where the target's copy ends).
type TranscriptSend struct {
	Crew, Role, Session, Transfer string
	Data                          []byte
}

// SendTranscript sends a packed conversation to node in chunks and returns the target's answer once it placed it. It is refused before
// anything is sent when the conversation is over transcript.Max, or the target did not say crew_sync in this session.
func (n *Node) SendTranscript(ctx context.Context, t Transport, node string, s TranscriptSend) (TranscriptResult, error) {
	size := int64(len(s.Data))
	if size == 0 || size > transcript.Max {
		return TranscriptResult{}, fmt.Errorf("a conversation of %d bytes: 1 to %d travel", size, transcript.Max)
	}

	sum := transcript.Sum(s.Data)

	base := TranscriptRequest{Crew: s.Crew, Role: s.Role, Session: s.Session, Transfer: s.Transfer, SHA256: sum, Size: size}
	if err := CheckTranscriptCall(TranscriptCall{Crew: base.Crew, Role: base.Role, Session: base.Session, Transfer: base.Transfer,
		SHA256: sum, Size: size}); err != nil {
		return TranscriptResult{}, err
	}

	rw, c, err := n.terminalConnect(ctx, t, node)
	if err != nil {
		return TranscriptResult{}, err
	}

	defer func() { _ = c.send(wire{Op: "bye"}); _ = rw.Close() }()

	if !c.peer.CrewSync || len(c.serverKey) != ed25519.PublicKeySize {
		return TranscriptResult{}, fmt.Errorf("%s did not say crew_sync in this session: a zmina from before crew push; update it, then zmina node sync", node)
	}

	var seq, have int64

	for {
		if err := ctx.Err(); err != nil {
			return TranscriptResult{}, err
		}

		req := base
		seq++
		req.Seq, req.Offset = seq, have
		req.Data = s.Data[have:min(size, have+space.StageMax)]
		req.Sig = ed25519.Sign(n.Key, transcriptMessage(opTranscriptStage, c.serverKey, c.challenge, req))

		if err := c.send(wire{Op: opTranscriptStage, Transcript: &req}); err != nil {
			return TranscriptResult{}, err
		}

		w, err := c.expect(opTranscriptResult)
		if err != nil {
			if strings.Contains(err.Error(), `unknown op "transcript/stage"`) {
				return TranscriptResult{}, fmt.Errorf("%s: its zmina takes no conversation (transcript/stage): update it", node)
			}

			return TranscriptResult{}, fmt.Errorf("%s: %w", node, err)
		}

		if err := c.verifyResult(w, "ok", spaceDigest(opTranscriptStage, seq, w.Data)); err != nil {
			return TranscriptResult{}, fmt.Errorf("%s: %w", node, err)
		}

		var res TranscriptResult
		if err := json.Unmarshal(w.Data, &res); err != nil {
			return TranscriptResult{}, fmt.Errorf("%s: its answer does not read: %w", node, err)
		}

		switch {
		case res.Seq != seq:
			return TranscriptResult{}, fmt.Errorf("%s answered chunk %d, not %d", node, res.Seq, seq)
		case res.Placed:
			return res, nil
		case res.Have < 0 || res.Have > size:
			return TranscriptResult{}, fmt.Errorf("%s holds %d bytes of a conversation of %d", node, res.Have, size)
		case res.Have == size:
			return TranscriptResult{}, fmt.Errorf("%s holds the whole conversation and did not place it", node)
		case res.Have == have && len(req.Data) > 0:
			return TranscriptResult{}, fmt.Errorf("%s took none of the conversation at %d", node, have)
		}

		// The target's copy ends where this chunk did, or elsewhere (a try that was cut short sent part of it): go on from there.
		have = res.Have
	}
}
