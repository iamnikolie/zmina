package mesh

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/chat"
)

// protocolVersion is the version a node speaks; a node refuses a session with a newer one it does not know.
const protocolVersion = 1

// Deliver hands an envelope addressed to this node to one of its crews ("" for the node's default crew), with its id
// and when its writer sent it (zero when the envelope's time does not read).
type Deliver func(crew, from, id, body string, sent time.Time) error

// wire is one line of the protocol, JSON over the stream. A session is: hello (both ways), auth, ok, then any of
// push → ack, pull → envs → ack → ok, and bye.
type wire struct {
	// TellReceipts, in a hello, says the node sends and takes receipts for plain lines (tell_receipts); its
	// signature, over the other side's nonce, is TellReceiptsSig (in the server's hello, in the client's auth).
	TellReceipts    bool   `json:"tell_receipts,omitempty"`
	TellReceiptsSig []byte `json:"tell_receipts_sig,omitempty"`
	// Crews, in a hello, is how this node's crews stand (JSON of []CrewHealth, kept as sent because its signature is
	// over those bytes); CrewsSig, over the other side's nonce, in the server's hello and the client's auth.
	Crews           []byte     `json:"crews,omitempty"`
	CrewsSig        []byte     `json:"crews_sig,omitempty"`
	ReportsV2       bool       `json:"reports_v2,omitempty"`
	PublicationsSig []byte     `json:"publications_sig,omitempty"`
	ReportsV1       bool       `json:"reports_v1,omitempty"`
	CapsSig         []byte     `json:"caps_sig,omitempty"`
	Op              string     `json:"op"`
	V               int        `json:"v,omitempty"`
	Cert            *Cert      `json:"cert,omitempty"`
	Nonce           []byte     `json:"nonce,omitempty"`
	Sig             []byte     `json:"sig,omitempty"`
	Peers           []Peer     `json:"peers,omitempty"`
	Envs            []Envelope `json:"envs,omitempty"`
	IDs             []string   `json:"ids,omitempty"`
	Err             string     `json:"err,omitempty"`
	// Wait, on a pull, is how many seconds the peer may hold it for something to arrive; on a call/back, how many seconds
	// the caller gives the live calls (callBackGrant).
	Wait int `json:"wait,omitempty"`
	// BodyMax, in a hello, is the longest body the node takes (BodyMax); an older node sends none.
	BodyMax  int              `json:"body_max,omitempty"`
	Terminal *TerminalRequest `json:"terminal,omitempty"`
	Targets  []TerminalTarget `json:"targets,omitempty"`
	Data     []byte           `json:"data,omitempty"`
	Cols     uint16           `json:"cols,omitempty"`
	Rows     uint16           `json:"rows,omitempty"`
	Node     string           `json:"node,omitempty"`
	Via      []string         `json:"via,omitempty"`
	Text     string           `json:"text,omitempty"`
	Chat     *chat.Snapshot   `json:"chat,omitempty"`
	// TerminalV2, in a hello, says the node takes (and, for the owner, sends) owner-signed requests bound to the node
	// they are for; its signature, over the other side's nonce, is TerminalV2Sig (in the server's hello, in the
	// client's auth).
	TerminalV2    bool   `json:"terminal_v2,omitempty"`
	TerminalV2Sig []byte `json:"terminal_v2_sig,omitempty"`
	// CrewSync, in a hello, says the node takes (and, for the owner, sends) the owner's push of a crew file (crew/put);
	// its signature, over the other side's nonce, is CrewSyncSig (in the server's hello, in the client's auth).
	CrewSync    bool   `json:"crew_sync,omitempty"`
	CrewSyncSig []byte `json:"crew_sync_sig,omitempty"`
	// WorkAct, in a hello, says the node takes (and, for the owner, sends) the owner's write to a work of one of its crews
	// (work/act); its signature, over the other side's nonce, is WorkActSig (in the server's hello, in the client's auth).
	WorkAct    bool   `json:"work_act,omitempty"`
	WorkActSig []byte `json:"work_act_sig,omitempty"`
	// CrewLines, in a hello, says the node takes typed bodies between roles (CrewBody), for itself and to carry on; its
	// signature, over the other side's nonce and the body cap it told, is CrewLinesSig (in the server's hello, in the
	// client's auth).
	CrewLines    bool   `json:"crew_lines,omitempty"`
	CrewLinesSig []byte `json:"crew_lines_sig,omitempty"`
	// OrgLines, in a hello, says the node takes typed bodies between the crews of an organization (a line and its
	// receipts, from one crew to another), for itself and to carry on: version 1, apart from crew_lines and said only with
	// it. Its signature, over the other side's nonce and the body cap it told, is OrgLinesSig (in the server's hello, in
	// the client's auth).
	OrgLines    bool   `json:"org_lines,omitempty"`
	OrgLinesSig []byte `json:"org_lines_sig,omitempty"`
	// OrgV1, in a hello, says the node takes (and, for the owner, sends) the owner's push of an organization's declaration
	// (org/put); Orgs are the declarations it holds with their revs (JSON of []OrgRev, kept as sent). OrgV1Sig, over the other
	// side's nonce and those bytes, is in the server's hello and the client's auth: a rev told without the word is not read.
	OrgV1    bool   `json:"org_v1,omitempty"`
	Orgs     []byte `json:"orgs,omitempty"`
	OrgV1Sig []byte `json:"org_v1_sig,omitempty"`
	// OrgSpace, in a hello, says the node speaks org_space (v1): the shared space of an organization, between a member node and
	// the space's home. Its signature, over the other side's nonce, is OrgSpaceSig (in the server's hello, in the client's auth).
	OrgSpace    bool   `json:"org_space,omitempty"`
	OrgSpaceSig []byte `json:"org_space_sig,omitempty"`
	// OrgDispatch, in a hello, says the node's zmina takes a dispatch body (KindDispatch): a crew's batch for its dispatcher
	// on the organization's home. It tells of the build, not of the session: said in every hello, whatever the session
	// carries, so that no session (an org push, a terminal) tells a peer it takes none. Its signature, over the other
	// side's nonce, is OrgDispatchSig (in the server's hello, in the client's auth).
	OrgDispatch    bool   `json:"org_dispatch,omitempty"`
	OrgDispatchSig []byte `json:"org_dispatch_sig,omitempty"`
	// CallBack, in a hello, says the node's zmina speaks call/back (callback.go): as the server it takes one and runs the live calls
	// it keeps for the caller over the stream, as the caller it answers them. It tells of the build, as OrgDispatch does. Its
	// signature, over the other side's nonce, is CallBackSig (in the server's hello, in the client's auth).
	CallBack    bool   `json:"call_back,omitempty"`
	CallBackSig []byte `json:"call_back_sig,omitempty"`
	// Call is the session of a call-back a call/open, call/data or call/close is of.
	Call int `json:"call,omitempty"`
	// Space is a request of the shared space (space/...), signed by the node that asks.
	Space *SpaceRequest `json:"space,omitempty"`
	// Transcript is a chunk of a conversation one node of a crew sends another (transcript/stage), signed by the node that sends it.
	Transcript *TranscriptRequest `json:"transcript,omitempty"`
	// Hop is a step of the hop of a role that one node of a crew sends another (role/hop), signed by the node that sends it.
	Hop *HopRequest `json:"hop,omitempty"`
	// Twin is entries of a twin role's stream one node of a crew sends another (twin/entries), signed by the node that sends them.
	Twin *TwinRequest `json:"twin,omitempty"`
	// ResultSig is the node's signature over its answer to an op of boundCaller (resultMessage): the session's challenge, the op, the
	// status and a hash of what it carries, so that a relay cannot answer for the node or alter what it said.
	ResultSig []byte `json:"result_sig,omitempty"`
	// Revoked, in a hello, is the highest revocation list the sender holds: the owner's signature is on it, so it
	// needs no capability word, and an older zmina ignores it.
	Revoked *Revocations `json:"revoked,omitempty"`
}

type conn struct {
	peer      Peer // Capabilities authenticated on this connection, not a later address-book snapshot.
	enc       *json.Encoder
	dec       *wireDecoder
	challenge []byte
	// serverKey is, on the calling side, the key the far node proved in its hello: what a bound request is addressed to.
	serverKey ed25519.PublicKey
	// callerKey is, on the serving side, the key the caller proved in its hello and its auth: the node this session is with.
	callerKey ed25519.PublicKey
	// now is the serving side's clock.
	now func() time.Time
	// spaceSeq is, on the serving side, the sequence of the last request of the shared space taken on this session.
	spaceSeq int64
	// transcriptSeq is, on the serving side, the sequence of the last chunk of a conversation taken on this session.
	transcriptSeq int64
	// hopSeq is, on the serving side, the sequence of the last step of a hop taken on this session.
	hopSeq int64
	// twinSeq is, on the serving side, the sequence of the last request of a twin's stream taken on this session.
	twinSeq int64
}

func newConn(rw io.ReadWriter) *conn {
	return &conn{enc: json.NewEncoder(rw), dec: &wireDecoder{reader: bufio.NewReader(rw)}}
}

func (c *conn) send(w wire) error { return c.enc.Encode(w) }

// expect reads the next line and refuses anything but op (an err line ends the session with its message).
func (c *conn) expect(op string) (wire, error) {
	var w wire
	if err := c.dec.Decode(&w); err != nil {
		return w, fmt.Errorf("waiting for %s: %w", op, err)
	}

	if w.Op == "err" {
		// What a peer says is no line for a terminal to act on.
		return w, fmt.Errorf("peer: %s", Plain(w.Err))
	}

	if w.Op != op {
		return w, fmt.Errorf("peer sent %q, want %q", w.Op, op)
	}

	return w, nil
}

// expectOneOf is expect for a line that may be any of ops.
func (c *conn) expectOneOf(ops ...string) (wire, error) {
	var w wire
	if err := c.dec.Decode(&w); err != nil {
		return w, fmt.Errorf("waiting for %s: %w", strings.Join(ops, " or "), err)
	}

	if w.Op == "err" {
		return w, fmt.Errorf("peer: %s", Plain(w.Err))
	}

	if !slices.Contains(ops, w.Op) {
		return w, fmt.Errorf("peer sent %q, want %s", w.Op, strings.Join(ops, " or "))
	}

	return w, nil
}

func helloMessage(role string, nonce []byte) []byte {
	return []byte("zmina-hello\x00" + role + "\x00" + string(nonce))
}

func nonce() ([]byte, error) {
	b := make([]byte, 24)
	_, err := rand.Read(b)

	return b, err
}

// Session is one sync with one peer: what went each way.
type Session struct {
	Peer string
	Addr string
	Out  int
	In   int
	// Problems are envelopes not taken, on this side or the peer's: refused, or a crew that cannot take one now.
	Problems []string
	Err      error
}

// Serve answers one session on r/w: the peer side of `zmina node serve --stdio`.
func (n *Node) Serve(rw io.ReadWriter, deliver Deliver, now func() time.Time) error {
	return n.ServeTerminals(context.Background(), rw, deliver, now, nil, nil)
}

// ServeTerminals adds live terminal services to the ordinary mesh session. Terminal requests require
// proof of the owner key in addition to the usual node authentication.
func (n *Node) ServeTerminals(ctx context.Context, rw io.ReadWriter, deliver Deliver, now func() time.Time,
	services *TerminalServices, transport Transport,
) error {
	return n.serve(ctx, rw, deliver, now, services, transport, "")
}

// serve is ServeTerminals; want, when set, is the only node it serves (a session opened on a call-back comes from the node called).
func (n *Node) serve(ctx context.Context, rw io.ReadWriter, deliver Deliver, now func() time.Time,
	services *TerminalServices, transport Transport, want string,
) error {
	c := newConn(rw)
	c.now = now

	fail := func(err error) error {
		_ = c.send(wire{Op: "err", Err: err.Error()})

		return err
	}

	hi, err := c.expect("hello")
	if err != nil {
		return err
	}

	if hi.V > protocolVersion {
		return fail(fmt.Errorf("protocol %d is newer than this zmina's %d: update zmina here", hi.V, protocolVersion))
	}

	if hi.Cert == nil {
		return fail(errors.New("hello without a certificate"))
	}

	if err := hi.Cert.Verify(n.Owner); err != nil {
		return fail(err)
	}

	if err := n.admitCert(*hi.Cert, hi.Revoked, now()); err != nil {
		return fail(err)
	}

	mine, err := nonce()
	if err != nil {
		return fail(err)
	}
	c.challenge = mine

	told, err := n.told()
	if err != nil {
		return fail(err)
	}

	crews := n.crewData()
	orgs := n.orgData()

	held, err := n.Revocations()
	if err != nil {
		return fail(err)
	}

	if held.Has(n.Cert.Key) {
		return fail(fmt.Errorf("the key of %s was revoked by its owner: this node opens no session", n.Name))
	}

	err = c.send(wire{Op: "hello", V: protocolVersion, Cert: &n.Cert, Nonce: mine, Crews: crews, Revoked: revocationsIfAny(held),
		CrewsSig: ed25519.Sign(n.Key, crewsMessage("server", hi.Nonce, crews)),
		Sig:      ed25519.Sign(n.Key, helloMessage("server", hi.Nonce)), Peers: told, BodyMax: BodyMax, ReportsV1: true, ReportsV2: true, PublicationsSig: ed25519.Sign(n.Key, publicationCapabilityMessage("server", hi.Nonce, BodyMax, true)), CapsSig: ed25519.Sign(n.Key, capabilityMessage("server", hi.Nonce, BodyMax, true)),
		TellReceipts: true, TellReceiptsSig: ed25519.Sign(n.Key, tellReceiptCapabilityMessage("server", hi.Nonce, BodyMax)),
		TerminalV2: true, TerminalV2Sig: ed25519.Sign(n.Key, terminalV2CapabilityMessage("server", hi.Nonce)),
		CrewSync: true, CrewSyncSig: ed25519.Sign(n.Key, crewSyncCapabilityMessage("server", hi.Nonce)),
		WorkAct: true, WorkActSig: n.workActSig("server", hi.Nonce),
		CrewLines: n.CrewLines != nil, CrewLinesSig: n.crewLinesSig("server", hi.Nonce),
		OrgLines: n.saysOrgLines(), OrgLinesSig: n.orgLinesSig("server", hi.Nonce),
		OrgV1: true, Orgs: orgs, OrgV1Sig: n.orgV1Sig("server", hi.Nonce, orgs),
		OrgSpace: true, OrgSpaceSig: n.orgSpaceSig("server", hi.Nonce),
		OrgDispatch: true, OrgDispatchSig: n.orgDispatchSig("server", hi.Nonce),
		CallBack: true, CallBackSig: n.callBackSig("server", hi.Nonce)})
	if err != nil {
		return err
	}

	auth, err := c.expect("auth")
	if err != nil {
		return err
	}

	if !ed25519.Verify(hi.Cert.Key, helloMessage("client", mine), auth.Sig) {
		return fail(errors.New("the caller did not prove its key"))
	}

	caller := hi.Cert.Name
	if caller == n.Name {
		return fail(errors.New("a node does not call itself"))
	}

	if want != "" && caller != want {
		return fail(fmt.Errorf("a session on the call-back of %s comes from it, not from %s", want, caller))
	}

	if hi.ReportsV1 && !ed25519.Verify(hi.Cert.Key, capabilityMessage("client", mine, hi.BodyMax, true), auth.CapsSig) {
		return fail(errors.New("unauthenticated reports_v1 capability"))
	}
	if hi.ReportsV2 && (!hi.ReportsV1 || !ed25519.Verify(hi.Cert.Key, publicationCapabilityMessage("client", mine, hi.BodyMax, hi.ReportsV1), auth.PublicationsSig)) {
		return fail(errors.New("unauthenticated reports_v2 capability"))
	}
	if hi.TellReceipts && !ed25519.Verify(hi.Cert.Key, tellReceiptCapabilityMessage("client", mine, hi.BodyMax), auth.TellReceiptsSig) {
		return fail(errors.New("unauthenticated tell_receipts capability"))
	}
	if hi.TerminalV2 && !ed25519.Verify(hi.Cert.Key, terminalV2CapabilityMessage("client", mine), auth.TerminalV2Sig) {
		return fail(errors.New("unauthenticated terminal_v2 capability"))
	}
	if hi.CrewSync && !ed25519.Verify(hi.Cert.Key, crewSyncCapabilityMessage("client", mine), auth.CrewSyncSig) {
		return fail(errors.New("unauthenticated crew_sync capability"))
	}
	if hi.WorkAct && !ed25519.Verify(hi.Cert.Key, workActCapabilityMessage("client", mine), auth.WorkActSig) {
		return fail(errors.New("unauthenticated work_act capability"))
	}
	if hi.CrewLines && !ed25519.Verify(hi.Cert.Key, crewLinesCapabilityMessage("client", mine, hi.BodyMax), auth.CrewLinesSig) {
		return fail(errors.New("unauthenticated crew_lines capability"))
	}
	if hi.OrgLines && (!hi.CrewLines || !ed25519.Verify(hi.Cert.Key, orgLinesCapabilityMessage("client", mine, hi.BodyMax), auth.OrgLinesSig)) {
		return fail(errors.New("unauthenticated org_lines capability"))
	}
	if len(hi.Crews) > 0 && !ed25519.Verify(hi.Cert.Key, crewsMessage("client", mine, hi.Crews), auth.CrewsSig) {
		return fail(errors.New("unauthenticated crew health"))
	}
	if hi.OrgV1 && !ed25519.Verify(hi.Cert.Key, orgV1CapabilityMessage("client", mine, hi.Orgs), auth.OrgV1Sig) {
		return fail(errors.New("unauthenticated org_v1 capability"))
	}
	if hi.OrgSpace && !ed25519.Verify(hi.Cert.Key, orgSpaceCapabilityMessage("client", mine), auth.OrgSpaceSig) {
		return fail(errors.New("unauthenticated org_space capability"))
	}
	if hi.OrgDispatch && !ed25519.Verify(hi.Cert.Key, orgDispatchCapabilityMessage("client", mine), auth.OrgDispatchSig) {
		return fail(errors.New("unauthenticated org_dispatch capability"))
	}
	if hi.CallBack && !ed25519.Verify(hi.Cert.Key, callBackCapabilityMessage("client", mine), auth.CallBackSig) {
		return fail(errors.New("unauthenticated call_back capability"))
	}
	c.callerKey = hi.Cert.Key
	c.peer = Peer{Name: caller, BodyMax: hi.BodyMax, ReportsV1: hi.ReportsV1, ReportsV2: hi.ReportsV2, TellReceipts: hi.TellReceipts,
		TerminalV2: hi.TerminalV2, CrewSync: hi.CrewSync, CrewLines: hi.CrewLines, OrgLines: hi.OrgLines, Crews: readCrewHealth(hi.Crews),
		OrgV1: hi.OrgV1, OrgSpace: hi.OrgSpace, WorkAct: hi.WorkAct, OrgDispatch: hi.OrgDispatch, CallBack: hi.CallBack}
	if hi.OrgV1 {
		c.peer.Orgs = readOrgRevs(hi.Orgs)
	}
	if err := n.metPeer(*hi.Cert, hi.Peers, c.peer, now()); err != nil {
		return fail(err)
	}

	if err := c.send(wire{Op: "ok"}); err != nil {
		return err
	}

	// The caller proved its key: from here a frame may be as big as a certified node sends.
	c.dec.raise()

	for {
		var w wire
		if err := c.dec.Decode(&w); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}

			return err
		}

		switch w.Op {
		case "terminal/list", "terminal/open", "terminal/history", "chat/read", "chat/send", "chat/action", "chat/upload", "chat/file", "chat/paths", "chat/rolefile", "chat/looked",
			"crew/status", "todo/act", "alarm/act", "item/read", "crew/put", "org/put", "role/move", "role/take", "work/act":
			return n.serveTerminal(ctx, c, w, services)
		case opSpacePublish, opSpaceStage, opSpaceHead, opSpaceLog, opSpaceRead:
			// A refresh asks several things on one session: it goes on after each answer.
			if err := n.serveSpace(ctx, c, w, services); err != nil {
				return err
			}
		case opTranscriptStage:
			// A conversation goes in several chunks on one session: it goes on after each answer.
			if err := n.serveTranscript(c, w, services); err != nil {
				return err
			}
		case opRoleHop:
			// A session may carry several steps of a hop: it goes on after each answer.
			if err := n.serveHop(c, w, services); err != nil {
				return err
			}
		case opCallBack:
			// The node that calls in asks for the live calls that wait for it: the session goes on after them.
			if err := n.serveCallBack(ctx, c, services, transport, w.Wait); err != nil {
				return err
			}
		case opTwinEntries:
			// A session may carry several requests of a twin's stream: it goes on after each answer.
			if err := n.serveTwin(c, w, services); err != nil {
				return err
			}
		case "terminal/tunnel":
			return n.serveTunnel(ctx, rw, c, w, transport)
		case "bye":
			return nil
		case "push":
			ids, rerr := n.receiveFrom(&c.peer, w.Envs, deliver, now())

			ack := wire{Op: "ack", IDs: ids}
			if rerr != nil {
				ack.Err = rerr.Error()
			}

			if err := c.send(ack); err != nil {
				return err
			}
		case "pull":
			book, err := n.Peers()
			if err != nil {
				return fail(err)
			}

			out, blocked := n.handFor(c.peer, book)

			// A held pull waits here, looking every half second, until something is for the caller.
			for end := now().Add(time.Duration(min(w.Wait, 60)) * time.Second); len(out) == 0 && now().Before(end); {
				time.Sleep(pollEvery)

				if book, err = n.Peers(); err != nil {
					return fail(err)
				}

				out, blocked = n.handFor(c.peer, book)
			}

			if err := c.send(wire{Op: "envs", Envs: out, Err: strings.Join(blocked, "; ")}); err != nil {
				return err
			}

			ack, err := c.expect("ack")
			if err != nil {
				return err
			}

			taken := sent(out, ack.IDs)
			n.Unqueue(taken)
			n.notTaken(out, taken, c.peer.Name, ack.Err)

			if err := c.send(wire{Op: "ok"}); err != nil {
				return err
			}
		default:
			return fail(fmt.Errorf("unknown op %q", w.Op))
		}
	}
}

// notTaken records, for each typed body handed to peer and not taken, why: the lines of the peer's answer that name
// it. It stays queued here and its reason shows (PendingError) until the next hand.
func (n *Node) notTaken(hand []Envelope, taken []string, peer, why string) {
	for _, e := range hand {
		if !IsCrewBody(e.Body) || slices.Contains(taken, e.ID) {
			continue
		}

		var lines []string
		for l := range strings.SplitSeq(why, "\n") {
			if strings.Contains(l, e.ID) {
				lines = append(lines, Plain(l))
			}
		}

		problem := fmt.Sprintf("crew line %s pending: %s did not take it", e.ID, peer)
		if len(lines) > 0 {
			problem += ": " + strings.Join(lines, "; ")
		}

		_ = n.setPendingError(e.ID, problem)
	}
}

// pollEvery is how often a held pull looks at the outbox.
const pollEvery = 500 * time.Millisecond

// sent is the ids acked that were sent: a peer cannot make this node drop an envelope it was not handed.
func sent(out []Envelope, ids []string) []string {
	var ok []string

	for _, e := range out {
		if slices.Contains(ids, e.ID) {
			ok = append(ok, e.ID)
		}
	}

	return ok
}

// Call runs one session with the peer over rw: hello, then hand it what is for it, then take what it has for this
// node. It returns how many envelopes went each way, and why some were not taken (on either side): those do
// not fail the session.
func (n *Node) Call(rw io.ReadWriter, want string, deliver Deliver, now func() time.Time) (out, in int, problems []string, err error) {
	return n.Hold(rw, want, deliver, now, time.Time{})
}

// pullWait is how long one pull of a held session waits for something to arrive at the peer.
const pullWait = 10 * time.Second

// Hold is Call kept open until the time given: it hands over and takes in rounds, each pull waiting up to pullWait
// at the peer for something for this node, so a line on either side moves within seconds while nothing moves when
// there is nothing. A zero until is one round.
// A node that answers live calls (Answer) asks the peer, after a first round that does not wait, for the ones it keeps
// for it (call/back), and answers them on this stream for callBackBudget at most; the held rounds go on after them. So
// what goes between the two nodes moves in every session, however long the live calls take over several of them.
func (n *Node) Hold(rw io.ReadWriter, want string, deliver Deliver, now func() time.Time, until time.Time) (out, in int,
	problems []string, err error,
) {
	c := newConn(rw)

	peer, err := n.open(c, want, now)
	if err != nil {
		return 0, 0, nil, err
	}

	callBack := n.Answer != nil && c.peer.CallBack

	for first := true; ; first = false {
		wait := time.Duration(0)
		if left := until.Sub(now()); left > time.Second && (!first || !callBack) {
			wait = min(pullWait, left)
		}

		o, i, p, err := n.round(c, peer, deliver, now, wait)
		out, in, problems = out+o, in+i, append(problems, p...)

		if err != nil {
			return out, in, problems, err
		}

		if first && callBack {
			if err := n.callBackIn(c, deliver, now, callBackBudget(now(), until)); err != nil {
				return out, in, problems, err
			}

			if until.Sub(now()) > time.Second {
				continue
			}

			break
		}

		if wait == 0 {
			break
		}
	}

	_ = c.send(wire{Op: "bye"})

	return out, in, problems, nil
}

// open is the hello: both sides prove their keys and tell each other the nodes they know. It returns the peer's
// name.
func (n *Node) open(c *conn, want string, now func() time.Time) (string, error) {
	if err := n.Cert.Expired(now()); err != nil {
		return "", err
	}

	held, err := n.Revocations()
	if err != nil {
		return "", err
	}

	if held.Has(n.Cert.Key) {
		return "", fmt.Errorf("the key of %s was revoked by its owner: this node opens no session", n.Name)
	}

	mine, err := nonce()
	if err != nil {
		return "", err
	}

	told, err := n.told()
	if err != nil {
		return "", err
	}

	crews := n.crewData()
	orgs := n.orgData()

	if err := c.send(wire{Op: "hello", V: protocolVersion, Cert: &n.Cert, Nonce: mine, Peers: told, Crews: crews, Revoked: revocationsIfAny(held),
		BodyMax: BodyMax, ReportsV1: true, ReportsV2: true, TellReceipts: true, TerminalV2: true, CrewSync: true, WorkAct: true,
		CrewLines: n.CrewLines != nil, OrgLines: n.saysOrgLines(), OrgV1: true, Orgs: orgs, OrgSpace: true,
		OrgDispatch: true, CallBack: true}); err != nil {
		return "", err
	}

	hi, err := c.expect("hello")
	if err != nil {
		return "", err
	}
	c.challenge = hi.Nonce

	if hi.Cert == nil {
		return "", errors.New("the peer sent no certificate")
	}

	if err := hi.Cert.Verify(n.Owner); err != nil {
		return "", err
	}

	if err := n.admitCert(*hi.Cert, hi.Revoked, now()); err != nil {
		return "", err
	}

	if !ed25519.Verify(hi.Cert.Key, helloMessage("server", mine), hi.Sig) {
		return "", errors.New("the peer did not prove its key")
	}

	if hi.ReportsV1 && !ed25519.Verify(hi.Cert.Key, capabilityMessage("server", mine, hi.BodyMax, true), hi.CapsSig) {
		return "", errors.New("unauthenticated reports_v1 capability")
	}
	if hi.ReportsV2 && (!hi.ReportsV1 || !ed25519.Verify(hi.Cert.Key, publicationCapabilityMessage("server", mine, hi.BodyMax, hi.ReportsV1), hi.PublicationsSig)) {
		return "", errors.New("unauthenticated reports_v2 capability")
	}
	if hi.TellReceipts && !ed25519.Verify(hi.Cert.Key, tellReceiptCapabilityMessage("server", mine, hi.BodyMax), hi.TellReceiptsSig) {
		return "", errors.New("unauthenticated tell_receipts capability")
	}
	if hi.TerminalV2 && !ed25519.Verify(hi.Cert.Key, terminalV2CapabilityMessage("server", mine), hi.TerminalV2Sig) {
		return "", errors.New("unauthenticated terminal_v2 capability")
	}
	if hi.CrewSync && !ed25519.Verify(hi.Cert.Key, crewSyncCapabilityMessage("server", mine), hi.CrewSyncSig) {
		return "", errors.New("unauthenticated crew_sync capability")
	}
	if hi.WorkAct && !ed25519.Verify(hi.Cert.Key, workActCapabilityMessage("server", mine), hi.WorkActSig) {
		return "", errors.New("unauthenticated work_act capability")
	}
	if hi.CrewLines && !ed25519.Verify(hi.Cert.Key, crewLinesCapabilityMessage("server", mine, hi.BodyMax), hi.CrewLinesSig) {
		return "", errors.New("unauthenticated crew_lines capability")
	}
	if hi.OrgLines && (!hi.CrewLines || !ed25519.Verify(hi.Cert.Key, orgLinesCapabilityMessage("server", mine, hi.BodyMax), hi.OrgLinesSig)) {
		return "", errors.New("unauthenticated org_lines capability")
	}
	if len(hi.Crews) > 0 && !ed25519.Verify(hi.Cert.Key, crewsMessage("server", mine, hi.Crews), hi.CrewsSig) {
		return "", errors.New("unauthenticated crew health")
	}
	if hi.OrgV1 && !ed25519.Verify(hi.Cert.Key, orgV1CapabilityMessage("server", mine, hi.Orgs), hi.OrgV1Sig) {
		return "", errors.New("unauthenticated org_v1 capability")
	}
	if hi.OrgSpace && !ed25519.Verify(hi.Cert.Key, orgSpaceCapabilityMessage("server", mine), hi.OrgSpaceSig) {
		return "", errors.New("unauthenticated org_space capability")
	}
	if hi.OrgDispatch && !ed25519.Verify(hi.Cert.Key, orgDispatchCapabilityMessage("server", mine), hi.OrgDispatchSig) {
		return "", errors.New("unauthenticated org_dispatch capability")
	}
	if hi.CallBack && !ed25519.Verify(hi.Cert.Key, callBackCapabilityMessage("server", mine), hi.CallBackSig) {
		return "", errors.New("unauthenticated call_back capability")
	}
	if want != "" && hi.Cert.Name != want {
		return "", fmt.Errorf("this address reaches %s, not %s", hi.Cert.Name, want)
	}

	if err := c.send(wire{Op: "auth", Sig: ed25519.Sign(n.Key, helloMessage("client", hi.Nonce)), CapsSig: ed25519.Sign(n.Key, capabilityMessage("client", hi.Nonce, BodyMax, true)), PublicationsSig: ed25519.Sign(n.Key, publicationCapabilityMessage("client", hi.Nonce, BodyMax, true)),
		TellReceiptsSig: ed25519.Sign(n.Key, tellReceiptCapabilityMessage("client", hi.Nonce, BodyMax)),
		TerminalV2Sig:   ed25519.Sign(n.Key, terminalV2CapabilityMessage("client", hi.Nonce)),
		CrewSyncSig:     ed25519.Sign(n.Key, crewSyncCapabilityMessage("client", hi.Nonce)),
		WorkActSig:      n.workActSig("client", hi.Nonce),
		CrewLinesSig:    n.crewLinesSig("client", hi.Nonce),
		OrgLinesSig:     n.orgLinesSig("client", hi.Nonce),
		CrewsSig:        ed25519.Sign(n.Key, crewsMessage("client", hi.Nonce, crews)),
		OrgV1Sig:        n.orgV1Sig("client", hi.Nonce, orgs),
		OrgSpaceSig:     n.orgSpaceSig("client", hi.Nonce),
		OrgDispatchSig:  n.orgDispatchSig("client", hi.Nonce),
		CallBackSig:     n.callBackSig("client", hi.Nonce)}); err != nil {
		return "", err
	}

	if _, err := c.expect("ok"); err != nil {
		return "", err
	}

	// The peer proved its key: from here a frame may be as big as a certified node sends.
	c.dec.raise()

	c.peer = Peer{Name: hi.Cert.Name, BodyMax: hi.BodyMax, ReportsV1: hi.ReportsV1, ReportsV2: hi.ReportsV2, TellReceipts: hi.TellReceipts,
		TerminalV2: hi.TerminalV2, CrewSync: hi.CrewSync, CrewLines: hi.CrewLines, OrgLines: hi.OrgLines, Crews: readCrewHealth(hi.Crews),
		OrgV1: hi.OrgV1, OrgSpace: hi.OrgSpace, WorkAct: hi.WorkAct, OrgDispatch: hi.OrgDispatch, CallBack: hi.CallBack}
	if hi.OrgV1 {
		c.peer.Orgs = readOrgRevs(hi.Orgs)
	}
	c.serverKey = hi.Cert.Key

	return hi.Cert.Name, n.metPeer(*hi.Cert, hi.Peers, c.peer, now())
}

// round hands the peer what is for it, then takes what it has for this node, the pull waiting up to wait at the
// peer for something to come.
func (n *Node) round(c *conn, peer string, deliver Deliver, now func() time.Time, wait time.Duration) (out, in int,
	problems []string, err error,
) {
	book, err := n.Peers()
	if err != nil {
		return 0, 0, problems, err
	}

	hand, blocked := n.handFor(c.peer, book)
	problems = append(problems, blocked...)
	if len(hand) > 0 {
		if err := c.send(wire{Op: "push", Envs: hand}); err != nil {
			return 0, 0, problems, err
		}

		ack, err := c.expect("ack")
		if err != nil {
			return 0, 0, problems, err
		}

		acked := sent(hand, ack.IDs)
		n.Unqueue(acked)
		out = len(acked)
		n.notTaken(hand, acked, peer, ack.Err)

		if ack.Err != "" {
			problems = append(problems, peer+": "+ack.Err)
		}
	}

	start := now()

	if err := c.send(wire{Op: "pull", Wait: int(wait / time.Second)}); err != nil {
		return out, 0, problems, err
	}

	got, err := c.expect("envs")
	if err != nil {
		return out, 0, problems, err
	}

	if got.Err != "" {
		problems = append(problems, peer+": "+got.Err)
	}
	ids, rerr := n.receiveFrom(&c.peer, got.Envs, deliver, now())
	if rerr != nil {
		problems = append(problems, rerr.Error())
	}

	ackBack := wire{Op: "ack", IDs: ids}
	if rerr != nil {
		ackBack.Err = rerr.Error() // an older peer reads the ids only
	}
	if err := c.send(ackBack); err != nil {
		return out, len(ids), problems, err
	}

	if _, err := c.expect("ok"); err != nil {
		return out, len(ids), problems, err
	}

	// A peer that does not wait (an older zmina) answers at once: wait here instead of asking again at once.
	if len(got.Envs) == 0 && wait > 0 {
		if left := wait - now().Sub(start); left > 0 {
			time.Sleep(left)
		}
	}

	return out, len(ids), problems, nil
}

// told is what this node tells a peer about: itself and every node it has a certificate for, with only the
// addresses that may be told (ssh, never a command line).
func (n *Node) told() ([]Peer, error) {
	book, err := n.Peers()
	if err != nil {
		return nil, err
	}

	out := []Peer{{Name: n.Name, Cert: &n.Cert}}

	for _, p := range book {
		if p.Cert == nil {
			continue
		}

		t := Peer{Name: p.Name, Cert: p.Cert, Direct: p.direct(), CrewLines: p.direct() && p.CrewLines,
			OrgLines: p.direct() && p.CrewLines && p.OrgLines}

		for _, a := range p.Addrs {
			if a.SSH != "" {
				t.Addrs = append(t.Addrs, Addr{SSH: a.SSH})
			}
		}

		out = append(out, t)
	}

	return out, nil
}

func capabilityMessage(side string, nonce []byte, max int, reports bool) []byte {
	return []byte(fmt.Sprintf("zmina-caps\x00%s\x00%x\x00%d\x00%t", side, nonce, max, reports))
}
func publicationCapabilityMessage(side string, nonce []byte, max int, legacy bool) []byte {
	return append([]byte("zmina-reports-v2\x00"), capabilityMessage(side, nonce, max, legacy)...)
}

// terminalV2CapabilityMessage is what a node signs to say it takes owner requests bound to the node they are for
// (terminal_v2): the side and the other side's nonce, so the word cannot be replayed on another connection.
func terminalV2CapabilityMessage(side string, nonce []byte) []byte {
	return []byte(fmt.Sprintf("zmina-terminal-v2-cap\x00%s\x00%x", side, nonce))
}

// crewSyncCapabilityMessage is what a node signs to say it takes the owner's push of a crew file (crew_sync): the side
// and the other side's nonce, so the word cannot be replayed on another connection.
func crewSyncCapabilityMessage(side string, nonce []byte) []byte {
	return []byte(fmt.Sprintf("zmina-crew-sync-cap\x00%s\x00%x", side, nonce))
}

// tellReceiptCapabilityMessage is what a node signs to say it sends and takes receipts for plain lines.
func tellReceiptCapabilityMessage(side string, nonce []byte, max int) []byte {
	return append([]byte("zmina-tell-receipts-v1\x00"), capabilityMessage(side, nonce, max, true)...)
}

// crewLinesCapabilityMessage is what a node signs to say it takes typed bodies between roles (crew_lines): the side,
// the other side's nonce and the body cap it told, so the word cannot be replayed on another connection nor the cap
// raised under it.
func crewLinesCapabilityMessage(side string, nonce []byte, max int) []byte {
	return append([]byte("zmina-crew-lines-v1\x00"), capabilityMessage(side, nonce, max, true)...)
}

// crewLinesSig is this node's signature of crew_lines for a hello or an auth: none while it takes no typed bodies.
func (n *Node) crewLinesSig(side string, nonce []byte) []byte {
	if n.CrewLines == nil {
		return nil
	}

	return ed25519.Sign(n.Key, crewLinesCapabilityMessage(side, nonce, BodyMax))
}

// orgLinesCapabilityMessage is what a node signs to say it takes typed bodies between the crews of an organization
// (org_lines, version 1): its own word, so neither crew_lines nor an older signature stands for it.
func orgLinesCapabilityMessage(side string, nonce []byte, max int) []byte {
	return append([]byte("zmina-org-lines-v1\x00"), capabilityMessage(side, nonce, max, true)...)
}

// saysOrgLines reports whether this node says org_lines: it takes typed bodies (CrewLines) and lines between crews.
func (n *Node) saysOrgLines() bool { return n.CrewLines != nil && n.OrgLines }

// orgLinesSig is this node's signature of org_lines for a hello or an auth: none while it does not say it.
func (n *Node) orgLinesSig(side string, nonce []byte) []byte {
	if !n.saysOrgLines() {
		return nil
	}

	return ed25519.Sign(n.Key, orgLinesCapabilityMessage(side, nonce, BodyMax))
}

// metPeer records a peer met in a session: what it authenticated on it (caps) replaces what the book held.
func (n *Node) metPeer(cert Cert, told []Peer, caps Peer, now time.Time) error {
	revoked, _ := n.Revocations()

	return n.UpdatePeers(func(ps []Peer) []Peer {
		ps = upsert(ps, cert, "called", func(p *Peer) {
			p.OK, p.Err, p.BodyMax = now, "", caps.BodyMax
			p.ReportsV1 = caps.ReportsV1
			p.ReportsV2 = caps.ReportsV1 && caps.ReportsV2
			p.TellReceipts = caps.TellReceipts
			p.TerminalV2 = caps.TerminalV2
			p.CrewSync = caps.CrewSync
			p.CrewLines = caps.CrewLines
			p.OrgLines = caps.CrewLines && caps.OrgLines
			p.Crews, p.CrewsAt = caps.Crews, now
			p.OrgV1, p.Orgs = caps.OrgV1, caps.Orgs
			p.OrgSpace = caps.OrgSpace
			p.OrgDispatch = caps.OrgDispatch
			p.CallBack = caps.CallBack
			p.WorkAct = caps.WorkAct
		})
		// Only a relay the owner named may carry: a peer's own claim that it reaches a node is not enough.
		relay := isRelay(ps, cert.Name)

		for i, t := range told {
			if i >= toldMax {
				break
			}

			if t.Cert == nil || t.Cert.Name != t.Name || t.Name == n.Name || t.Cert.Verify(n.Owner) != nil {
				continue
			}

			// A key that no longer counts, or a certificate that ran out, is not a node to meet.
			if revoked.Has(t.Cert.Key) || t.Cert.Expired(now) != nil {
				continue
			}

			ps = upsert(ps, *t.Cert, "told", func(p *Peer) {
				p.Through = slices.DeleteFunc(p.Through, func(s string) bool { return s == cert.Name })
				p.CrewLinesVia = slices.DeleteFunc(p.CrewLinesVia, func(s string) bool { return s == cert.Name })
				p.OrgLinesVia = slices.DeleteFunc(p.OrgLinesVia, func(s string) bool { return s == cert.Name })
				if t.Direct && relay {
					p.Through = append(p.Through, cert.Name)
					if t.CrewLines {
						p.CrewLinesVia = append(p.CrewLinesVia, cert.Name)
					}
					if t.CrewLines && t.OrgLines {
						p.OrgLinesVia = append(p.OrgLinesVia, cert.Name)
					}
				}

				if p.Source != "told" {
					return // the owner's own entry keeps the owner's addresses
				}

				for _, a := range t.Addrs {
					if a.SSH != "" && a.Check() == nil && !slices.Contains(p.Addrs, Addr{SSH: a.SSH}) {
						p.Addrs = append(p.Addrs, Addr{SSH: a.SSH})
					}
				}
			})
		}

		return ps
	})
}

// toldMax is how many told nodes one peer may add per session.
const toldMax = 256

// upsert finds the entry for cert's node (adding it with source when new), takes the newer certificate, and
// runs fn on the entry.
func upsert(ps []Peer, cert Cert, source string, fn func(p *Peer)) []Peer {
	i := slices.IndexFunc(ps, func(p Peer) bool { return p.Name == cert.Name })
	if i < 0 {
		ps = append(ps, Peer{Name: cert.Name, Source: source})
		i = len(ps) - 1
	}

	p := &ps[i]
	if p.Cert == nil || cert.Newer(*p.Cert) {
		c := cert
		p.Cert = &c
	}

	fn(p)

	return ps
}

// handFor is what this node hands peer: the envelopes for it, and those for a node this node cannot reach itself
// (no address, or its last try failed) when peer said it reaches that node, the owner marked peer a relay in book,
// and peer has not held the envelope yet.
func (n *Node) handFor(peer Peer, book []Peer) ([]Envelope, []string) {
	all, err := n.Outbox()
	if err != nil {
		return nil, []string{err.Error()}
	}
	byName := map[string]Peer{}
	for _, p := range book {
		byName[p.Name] = p
	}
	var out []Envelope
	var problems []string
	for _, e := range all {
		d := byName[e.dest()]
		if e.dest() != peer.Name && (d.direct() || !slices.Contains(d.relays(book), peer.Name) || e.held(peer.Name) || len(e.Via) >= maxHops) {
			continue
		}
		if IsCrewBody(e.Body) {
			problem, hold := "", ""
			if e.betweenCrews() && n.OrgHold != nil {
				hold = n.OrgHold(e)
			}
			switch {
			case n.CrewLines == nil:
				problem = fmt.Sprintf("crew line %s pending: this node takes no typed crew bodies, so it does not say crew_lines to %s", e.ID, peer.Name)
			case !peer.CrewLines:
				problem = fmt.Sprintf("crew line %s pending: %s has no authenticated crew_lines on this connection; update zmina there and sync (it waits here, unchanged)", e.ID, peer.Name)
			case e.dest() != peer.Name && !slices.Contains(d.CrewLinesVia, peer.Name):
				problem = fmt.Sprintf("crew line %s pending: relay %s has not told that %s says crew_lines; update zmina on %s and sync (it waits here, unchanged)", e.ID, peer.Name, e.dest(), e.dest())
			case e.betweenCrews() && !n.saysOrgLines():
				problem = fmt.Sprintf("org line %s pending: this node does not say org_lines to %s, so it hands no line between crews", e.ID, peer.Name)
			case e.betweenCrews() && !peer.OrgLines:
				problem = fmt.Sprintf("org line %s pending: %s has no authenticated org_lines on this connection, a zmina from before lines between an organization's crews; update zmina there and sync (it waits here, unchanged)", e.ID, peer.Name)
			case e.betweenCrews() && e.dest() != peer.Name && !slices.Contains(d.OrgLinesVia, peer.Name):
				problem = fmt.Sprintf("org line %s pending: relay %s has not told that %s says org_lines; update zmina on %s and sync (it waits here, unchanged)", e.ID, peer.Name, e.dest(), e.dest())
			case hold != "":
				problem = fmt.Sprintf("org line %s pending: %s", e.ID, hold)
			case len(e.Body) > peer.Takes():
				problem = fmt.Sprintf("crew line %s pending: %d bytes exceeds %s negotiated cap %d; shorten it or update the peer", e.ID, len(e.Body), peer.Name, peer.Takes())
			}
			if err := n.setPendingError(e.ID, problem); err != nil {
				problems = append(problems, err.Error())
			}
			if problem != "" {
				problems = append(problems, problem)
				continue
			}
			out = append(out, e)
			continue
		}
		if IsTellReceipt(e.Body) && !peer.TellReceipts {
			problem := fmt.Sprintf("tell receipt %s pending: %s has no authenticated tell_receipts on this connection; update the peer and sync (plain notes remain compatible)", e.ID, peer.Name)
			if err := n.setPendingError(e.ID, problem); err != nil {
				problems = append(problems, err.Error())
			}
			problems = append(problems, problem)
			continue
		}
		if version := ReportWireVersion(e.Body); version > 0 {
			problem := ""
			switch {
			case version > 2:
				problem = fmt.Sprintf("report %s pending: unsupported reports_v%d format; update this node and the peer", e.ID, version)
			case version == 2 && !peer.ReportsV2:
				problem = fmt.Sprintf("report %s pending: %s has no authenticated reports_v2 on this connection; update the peer for publication reports (plain notes remain compatible)", e.ID, peer.Name)
			case !peer.ReportsV1:
				problem = fmt.Sprintf("report %s pending: %s has no authenticated reports_v1 on this connection; update the peer and sync (plain notes remain compatible)", e.ID, peer.Name)
			case len(e.Body) > peer.Takes():
				problem = fmt.Sprintf("report %s pending: %d bytes exceeds %s negotiated cap %d; shorten the report or update the peer", e.ID, len(e.Body), peer.Name, peer.Takes())
			}
			if err := n.setPendingError(e.ID, problem); err != nil {
				problems = append(problems, err.Error())
			}
			if problem != "" {
				problems = append(problems, problem)
				continue
			}
		}
		out = append(out, e)
	}
	return out, problems
}

// receive takes envelopes handed to this node: delivered to a crew when they are for it, kept to carry on when
// they are for another node. It returns the ids this node now holds (taken, carried, or seen before — the giver
// drops those) and why the others were not taken.
func (n *Node) receive(envs []Envelope, deliver Deliver, now time.Time) ([]string, error) {
	return n.receiveFrom(nil, envs, deliver, now)
}

// receiveFrom is receive of what giver handed on a live connection (nil: no connection, a local envelope): a typed
// body is taken only from a giver that authenticated crew_lines on it, and one between two crews only from a giver that
// authenticated org_lines too. A typed body for another node is kept here
// to carry on but not acked: the giver keeps its original, with the reason this node has not passed it on yet,
// until a later hand finds it gone from the outbox here — taken further on.
func (n *Node) receiveFrom(giver *Peer, envs []Envelope, deliver Deliver, now time.Time) ([]string, error) {
	var (
		ids  []string
		errs []error
	)

	err := n.locked(func() error {
		seen, err := n.seen()
		if err != nil {
			return err
		}

		book, err := n.Peers()
		if err != nil {
			return err
		}

		revoked, err := n.Revocations()
		if err != nil {
			return err
		}

		for _, e := range envs {
			if !ValidID(e.ID) {
				continue
			}

			to, _ := ParseAddress(e.To)

			if IsCrewBody(e.Body) && to.Node != n.Name {
				if why := n.carrying(e, to); why != nil {
					errs = append(errs, why)

					continue
				}
			}

			if _, ok := seen[e.ID]; ok {
				ids = append(ids, e.ID)

				continue
			}

			if err := n.admit(e, book, revoked, now); err != nil {
				// It will not pass on a second try either: take it off the giver and say why.
				ids = append(ids, e.ID)
				errs = append(errs, err)

				continue
			}

			if IsCrewBody(e.Body) {
				took, err := n.takeCrewBody(giver, book, e, to, now)
				if err != nil {
					errs = append(errs, err)
				}

				switch took {
				case crewKept:
				case crewRefused:
					seen[e.ID] = now
					ids = append(ids, e.ID)

					continue
				case crewLeft:
					continue
				}
			}

			switch {
			case to.Node == n.Name && IsCrewBody(e.Body):
				// Taken by takeCrewBody.
			case to.Node == n.Name:
				err := deliver(to.Crew, e.From, e.ID, e.Body, e.SentAt())
				if errors.Is(err, ErrRefused) {
					// Refused for good: the giver drops it, nobody retries.
					seen[e.ID] = now
					ids = append(ids, e.ID)
					errs = append(errs, fmt.Errorf("%s from %s: %w", e.ID, e.From, err))

					continue
				}

				if err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", e.ID, err))

					continue
				}
			case len(e.Via) >= maxHops:
				errs = append(errs, fmt.Errorf("%s to %s: dropped after %d hops", e.ID, e.To, maxHops))
			default:
				e.Via = append(e.Via, n.Name)
				if err := n.Queue(e); err != nil {
					errs = append(errs, err)

					continue
				}

				if IsCrewBody(e.Body) {
					// Carried, not yet taken: the giver keeps its original until the next node takes this copy.
					seen[e.ID] = now
					errs = append(errs, n.carrying(e, to))

					continue
				}
			}

			seen[e.ID] = now
			ids = append(ids, e.ID)
		}

		return n.markSeen(seen, now)
	})

	return ids, errors.Join(append(errs, err)...)
}

// ErrRefused is a delivery this node will never take (no such crew here): the giver drops the envelope instead of
// trying again.
var ErrRefused = errors.New("refused")

// admit checks an envelope before it is taken: the writer's signature, its size, its age, that its certificate counts
// (not run out) and is the newest this node knows for that node (a replaced key no longer writes), and that its key
// is not revoked.
func (n *Node) admit(e Envelope, book []Peer, revoked Revocations, now time.Time) error {
	if err := e.Verify(n.Owner); err != nil {
		return err
	}

	if err := e.Cert.Expired(now); err != nil {
		return fmt.Errorf("%s: %w", e.ID, err)
	}

	if revoked.Has(e.Cert.Key) {
		return fmt.Errorf("%s: signed with a revoked key of %s", e.ID, e.Cert.Name)
	}

	if len(e.Body) > BodyMax {
		return fmt.Errorf("%s: %d bytes, over %d", e.ID, len(e.Body), BodyMax)
	}

	at, err := time.Parse(time.RFC3339Nano, e.At)
	if err != nil || now.Sub(at) > seenKeep || at.Sub(now) > time.Hour {
		return fmt.Errorf("%s: written %s, too old or from the future", e.ID, e.At)
	}

	if replaced(book, e.Cert) {
		return fmt.Errorf("%s: signed with a replaced key of %s", e.ID, e.Cert.Name)
	}

	return nil
}

// replaced reports whether book holds a newer certificate for c's node with another key: the owner re-certified
// that node, and c's key no longer speaks for it.
func replaced(book []Peer, c Cert) bool {
	return slices.ContainsFunc(book, func(p Peer) bool {
		return p.Name == c.Name && p.Cert != nil && p.Cert.Newer(c) && !p.Cert.Key.Equal(c.Key)
	})
}

// admitCert decides whether a session may go on with the certificate a peer showed, after the owner's signature on it
// was checked: it must not have run out, the revocation list the peer carried is kept when it is higher than this
// node's, and the key must not be revoked or replaced. A retired or stolen key of a node the owner re-certified opens no
// session, so it neither pulls that node's envelopes nor reaches its terminals; nor does a revoked one.
func (n *Node) admitCert(c Cert, theirs *Revocations, now time.Time) error {
	if err := c.Expired(now); err != nil {
		return err
	}

	if theirs != nil {
		if _, err := n.AcceptRevocations(*theirs); err != nil {
			return fmt.Errorf("%s sent a revocation list this owner did not sign: %w", c.Name, err)
		}
	}

	revoked, err := n.Revocations()
	if err != nil {
		return err
	}

	if revoked.Has(c.Key) {
		return fmt.Errorf("the key of %s was revoked by its owner", c.Name)
	}

	book, err := n.Peers()
	if err != nil {
		return err
	}

	if replaced(book, c) {
		return fmt.Errorf("the key of %s was replaced: its owner certified a newer one", c.Name)
	}

	return nil
}

// revocationsIfAny is the list to tell in a hello: none while this node holds none.
func revocationsIfAny(r Revocations) *Revocations {
	if r.Version == 0 {
		return nil
	}

	return &r
}

// Book is the node's address book as a Discovery.
type Book struct{ Node *Node }

// Peers lists the book.
func (b Book) Peers(context.Context) ([]Peer, error) { return b.Node.Peers() }

// Sync runs one session with every peer the discoveries name that has an address, side by side, each within
// timeout (plus hold), and records how each went in the book. only, when set, limits it to that peer. hold keeps
// each session open that long (Hold), so what comes on either side meanwhile moves within seconds.
func (n *Node) Sync(ctx context.Context, t Transport, ds []Discovery, deliver Deliver, only string,
	timeout, hold time.Duration, now func() time.Time,
) []Session {
	var peers []Peer

	for _, d := range ds {
		ps, err := d.Peers(ctx)
		if err != nil {
			return []Session{{Err: err}}
		}

		for _, p := range ps {
			if p.Name == n.Name || len(p.Addrs) == 0 || (only != "" && p.Name != only) {
				continue
			}

			if i := slices.IndexFunc(peers, func(q Peer) bool { return q.Name == p.Name }); i >= 0 {
				peers[i].Addrs = append(peers[i].Addrs, p.Addrs...)
			} else {
				peers = append(peers, p)
			}
		}
	}

	out := make([]Session, len(peers))

	var wg sync.WaitGroup

	for i, p := range peers {
		wg.Add(1)

		go func() {
			defer wg.Done()

			out[i] = n.session(ctx, t, p, deliver, timeout, hold, now)
		}()
	}

	wg.Wait()

	return out
}

// session tries the peer's addresses in turn until one holds a whole session.
func (n *Node) session(ctx context.Context, t Transport, p Peer, deliver Deliver, timeout, hold time.Duration,
	now func() time.Time,
) Session {
	s := Session{Peer: p.Name}

	for _, a := range p.Addrs {
		s.Addr = a.String()

		s.Out, s.In, s.Problems, s.Err = n.callAt(ctx, t, a, p.Name, deliver, timeout, hold, now)
		if s.Err == nil {
			break
		}
	}

	at := now()
	_ = n.UpdatePeers(func(ps []Peer) []Peer {
		for i := range ps {
			if ps[i].Name == p.Name {
				ps[i].Tried = at
				ps[i].Err = ""

				if s.Err != nil {
					ps[i].Err = s.Err.Error()
				}
			}
		}

		return ps
	})

	return s
}

func (n *Node) callAt(ctx context.Context, t Transport, a Addr, want string, deliver Deliver,
	timeout, hold time.Duration, now func() time.Time,
) (int, int, []string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout+hold)
	defer cancel()

	rw, err := t.Dial(ctx, a)
	if err != nil {
		return 0, 0, nil, err
	}

	until := time.Time{}
	if hold > 0 {
		until = now().Add(hold)
	}

	out, in, problems, err := n.Hold(rw, want, deliver, now, until)
	// The command's own last word (ssh's, the peer's zmina's) says more than a broken stream.
	if cerr := rw.Close(); err != nil && cerr != nil {
		err = cerr
	}

	return out, in, problems, err
}

// DeliverLocal applies the same signature, replay and acknowledgement rules to self-addressed envelopes.
func (n *Node) DeliverLocal(e Envelope, deliver Deliver, now time.Time) ([]string, error) {
	to, err := ParseAddress(e.To)
	if err != nil || to.Node != n.Name {
		return nil, fmt.Errorf("not a local envelope")
	}
	// A line between crews on this node is held by its writer here as one handed to a peer is (handFor).
	if IsCrewBody(e.Body) && e.betweenCrews() && n.OrgHold != nil {
		if hold := n.OrgHold(e); hold != "" {
			return nil, fmt.Errorf("org line %s pending: %s", e.ID, hold)
		}
	}
	return n.receive([]Envelope{e}, deliver, now)
}
