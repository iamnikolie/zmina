package mesh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/chat"
)

// TerminalTarget names a configured role, never an arbitrary command or tmux target.
type TerminalTarget struct {
	Crew    string `json:"crew"`
	Role    string `json:"role"`
	State   string `json:"state"`
	Runtime string `json:"runtime,omitempty"`
}

// Terminal is an attached client. Closing it detaches; the role keeps running.
type Terminal interface {
	io.ReadWriteCloser
	Resize(cols, rows uint16) error
}

// TerminalServices resolve roles on the node that owns them.
type TerminalServices struct {
	List          func() ([]TerminalTarget, error)
	Open          func(context.Context, string, string, uint16, uint16) (Terminal, error)
	History       func(string, string, int) (string, error)
	ChatRead      func(string, string) (chat.Snapshot, error)
	ChatReadSince func(string, string, string) (chat.Snapshot, error)
	ChatSend      func(string, string, string, string) (chat.Snapshot, error)
	ChatUpload    func(string, string, chat.Upload) (chat.Attachment, error)
	ChatFile      func(string, string, string) (chat.Upload, error)
	ChatSendFiles func(string, string, string, string, []string) (chat.Snapshot, error)
	ChatAction    func(string, string, string) (chat.Snapshot, error)
	// ChatPaths says which paths a role named (newline-separated) are files Chat shows; ChatRoleFile reads one.
	ChatPaths    func(crew, role, paths string) (chat.Snapshot, error)
	ChatRoleFile func(crew, role, path string) (chat.Upload, error)
	// ChatLooked reads an image a role opened for itself, by its key, as the role saw it (thumb: a thumbnail of it).
	ChatLooked func(crew, role, key string, thumb bool) (chat.Upload, error)
	// Status is what the node's crews show on the cockpit, as JSON: kind "" their state, tasks, asks and alarms;
	// "cost" their spend. Read-only.
	Status func(kind string) ([]byte, error)
	// TodoAct is the cockpit's answer to an item of one of the node's crews (crew, action, id, text): what the
	// owner does on the item's own node, there, as the page there would. It returns the line that says what was done.
	TodoAct func(crew, action, id, text string) (string, error)
	// AlarmAct sets, moves or takes off an alarm of one of the node's crews (crew, action, id, when, text, role).
	AlarmAct func(crew, action, id, when, text, role string) (string, error)
	// Items resolves the ids a conversation names (crew, comma-separated ids) as the node's JSON: tasks, parked items
	// and asks, each with its chain. Read-only.
	Items func(crew, ids string) ([]byte, error)
	// CrewPut puts the owner's crew file in place of this node's (crew/put): the crew's key as nodes address it, the file's
	// bytes, the sum of the file the owner meant to replace ("" for none), whether the crew may be made, and who pushed
	// it for the history. The mesh has checked the request's form, its size and the names; the node checks that the file
	// loads, that the file there is the one the owner meant to replace, and writes it.
	CrewPut func(crew string, payload []byte, base string, create bool, by string) (CrewPutResult, error)
	// RoleMove is a step of a move of a role off this node (role/move: check, begin, poll, commit, abort) and RoleTake the take of
	// the work of a move on the node the role goes to (role/take). The mesh has checked the request's form, its size and its names;
	// the node does the rest and answers in JSON the mesh does not read.
	RoleMove func(MoveCall) ([]byte, error)
	RoleTake func(MoveCall) ([]byte, error)
	// OrgPut keeps the owner's declaration of an organization (org/put): its name, the declaration's bytes, and who pushed it. The
	// mesh has checked the request's form, its size and the name; the node reads the declaration, checks that the owner signed it,
	// that it names this organization and that its rev is above the one held, and keeps it.
	OrgPut func(org string, payload []byte, by string) (OrgPutResult, error)
	// Space is the home of the shared spaces whose declarations name this node their home (space/...): nil when none is served.
	Space SpaceHome
	// WorkAct is the owner's write to a work of one of the node's crews (work/act: done, drop, reopen). The mesh has checked the
	// request's form, that the node that sent it is the one the owner signed it for, its time, and its fields; the node checks the
	// crew, the work and the move of its state, writes it with its event, and returns the receipt. A refusal writes nothing.
	WorkAct func(WorkCall) (WorkActResult, error)
	// Transcript takes a chunk of a conversation another node of a crew sends (transcript/stage). The mesh has checked that the node
	// of the session signed it for this node, its sequence, its names and its sizes; the node checks that the sender and this node are
	// both places of the role, stages the chunk, and once the whole conversation came and matches its sum, places it.
	Transcript func(TranscriptCall) (TranscriptResult, error)
	// RoleHop takes a step of the hop of a roaming role that the node the role leaves sends (role/hop: take, poll, cancel). The mesh
	// has checked that the node of the session signed it for this node, its sequence, its names, its id and its sizes; the node
	// checks that the sender is a place of the role, does the step, and answers in JSON the mesh does not read.
	RoleHop func(HopCall) ([]byte, error)
	// Twin takes entries of a twin role's stream that another node of the role's place sends (twin/entries). The mesh has checked
	// that the node of the session signed them for this node, its sequence, its names and its size; the node checks that the sender
	// and this node are both places of the role, that the role is a twin here too and that each entry is the sender's own, and
	// keeps each it does not hold yet.
	Twin func(TwinCall) (TwinResult, error)
	// CallsFor is the live work this node keeps for a peer it cannot reach (no address, no relay), asked when that peer calls in and
	// asks for it (call/back): nil when nothing waits for it. The work is run with a Transport that reaches the peer over its call,
	// and its context ends when that call does.
	CallsFor func(peer string) func(context.Context, Transport)
}

// TerminalRequest is signed against a fresh server challenge, so a certified peer cannot turn a
// dispatcher's data message into terminal access or replay a captured owner request.
type TerminalRequest struct {
	Cursor string       `json:"cursor,omitempty"`
	Crew   string       `json:"crew,omitempty"`
	Role   string       `json:"role,omitempty"`
	Cols   uint16       `json:"cols,omitempty"`
	Rows   uint16       `json:"rows,omitempty"`
	Lines  int          `json:"lines,omitempty"`
	Sig    []byte       `json:"sig,omitempty"`
	ID     string       `json:"id,omitempty"`
	Text   string       `json:"text,omitempty"`
	Action string       `json:"action,omitempty"`
	Files  []string     `json:"files,omitempty"`
	Upload *chat.Upload `json:"upload,omitempty"`
	FileID string       `json:"file_id,omitempty"`
	// When is an alarm's time, as the owner wrote it (alarm/act).
	When string `json:"when,omitempty"`
	// To is the node the owner meant the request for, inside what the owner signs. A request in the bound form
	// (terminalMessageV2) always names it and any operation is done only by that node; in the old form only a write
	// (todo/act, alarm/act) names it. So a peer that got a request cannot pass it on to another node's session.
	To string `json:"to,omitempty"`
	// Payload is the crew file a push carries (crew/put), Base the sum of the file it replaces on the target ("" when it
	// has none: a crew that is made), Create says the crew may be made there. All inside what the owner signs.
	Payload []byte `json:"payload,omitempty"`
	Base    string `json:"base,omitempty"`
	Create  bool   `json:"create,omitempty"`
	// Move is the id of the move a role/move or role/take request is of, Force that the owner chose to drop what a move does not
	// carry (its queue, the dirty directory). Both inside what the owner signs.
	Move  string `json:"move,omitempty"`
	Force bool   `json:"force,omitempty"`
	// Org is the organization whose declaration an org/put carries in Payload, inside what the owner signs.
	Org string `json:"org,omitempty"`
	// From is the key of the node that sends the request and NotAfter the last second (Unix time) it may be done, both inside what
	// the owner signs, for the ops that change what a node runs (crew/put, role/move, role/take; see boundCaller). The target
	// refuses a request whose From is not the key its session proved in the hello, and one past its NotAfter. Ops that were on the
	// wire before carry neither, so what they sign is what it was.
	From     []byte `json:"from,omitempty"`
	NotAfter int64  `json:"not_after,omitempty"`
	// Session is who asked on the owner's node for a write to a work (work/act): "terminal", "seat ui", "cockpit", "role dispatcher
	// of crew default". Yes is the ask of the owner's node whose yes a role's write goes on, Answer the owner's words on it. All
	// inside what the owner signs.
	Session string `json:"session,omitempty"`
	Yes     string `json:"yes,omitempty"`
	Answer  string `json:"answer,omitempty"`
}

// How long a request that changes what a node runs stays good: the owner signs it for requestLife, and the target takes it until
// that time and requestSkew more (a target whose clock is ahead of the owner's by less than that), and refuses a NotAfter further
// ahead than requestAheadMax, which no honest owner's node sends.
const (
	requestLife     = 2 * time.Minute
	requestSkew     = time.Minute
	requestAheadMax = 10 * time.Minute
)

// boundCaller reports an op whose request names the node that sends it and the time it is good until: a push of a crew file or of an
// organization's declaration, the steps of a move, and a write to a work. They change what the target runs or holds, so a request for
// one is useless to anyone who got hold of it on the way: a relay that kept it and sends it on a session of its own (where the key
// proved is the relay's) is refused, and so is one it sends late.
func boundCaller(op string) bool {
	return op == "crew/put" || op == "org/put" || op == "work/act" || roleOp(op)
}

// terminalMessage is what an owner request in the old form signs: the operation, the challenge the serving node chose
// and the request. It names no node, so it is accepted only while strict_requests is off.
func terminalMessage(op string, challenge []byte, req TerminalRequest) []byte {
	req.Sig = nil
	raw, _ := json.Marshal(req)
	return append(append([]byte("zmina-terminal\x00"+op+"\x00"), challenge...), raw...)
}

// terminalMessageV2 is what an owner request in the bound form signs: the operation, the key of the node it is for
// (the key that node proved in its hello), the challenge it chose, and the request, whose To names that node. Every
// part but the request is fixed text or hex, so no part can be read as another.
func terminalMessageV2(op string, server ed25519.PublicKey, challenge []byte, req TerminalRequest) []byte {
	req.Sig = nil
	raw, _ := json.Marshal(req)
	return []byte(fmt.Sprintf("zmina-terminal-v2\x00%s\x00%x\x00%x\x00%s", op, []byte(server), challenge, raw))
}

// terminalRequest signs an owner request for the node on the other end of c and sends it: in the bound form when that
// node authenticated terminal_v2, else in the old one.
func (n *Node) terminalRequest(c *conn, op string, req TerminalRequest) error {
	key, err := readKey(filepath.Join(n.Dir, "owner.key"))
	if err != nil || !key.Public().(ed25519.PublicKey).Equal(n.Owner) {
		return errors.New("mesh terminals need the owner node: run zmina ui there; keep owner.key there only")
	}
	if c.peer.TerminalV2 && len(c.serverKey) == ed25519.PublicKeySize {
		if req.To == "" {
			req.To = c.peer.Name
		}

		if boundCaller(op) {
			req.From, req.NotAfter = n.Cert.Key, time.Now().Add(requestLife).Unix()
		}
		req.Sig = ed25519.Sign(key, terminalMessageV2(op, c.serverKey, c.challenge, req))
	} else {
		req.Sig = ed25519.Sign(key, terminalMessage(op, c.challenge, req))
	}
	return c.send(wire{Op: op, Terminal: &req})
}

// requestForm is how an owner request was signed, if it was.
type requestForm int

const (
	formNone   requestForm = iota // not signed by the owner for this connection
	formBound                     // terminalMessageV2: for this node's key and challenge
	formLegacy                    // terminalMessage: for this challenge only
)

// requestForm checks the owner's signature on a request against this node's own key and the challenge it gave.
func (n *Node) requestForm(c *conn, op string, req TerminalRequest) requestForm {
	switch {
	case ed25519.Verify(n.Owner, terminalMessageV2(op, n.Cert.Key, c.challenge, req), req.Sig):
		return formBound
	case ed25519.Verify(n.Owner, terminalMessage(op, c.challenge, req), req.Sig):
		return formLegacy
	}
	return formNone
}

// clock is the serving side's time.
func (c *conn) clock() time.Time {
	if c.now != nil {
		return c.now()
	}

	return time.Now()
}

// checkCaller is what the target asks of a request of an op of boundCaller once the owner's signature is checked: it was signed
// by the owner's node for the session of the node that sent it (the key the hello proved), and it is not out of date. The
// challenge of the target is no part of any signature of the hello, so a relay can show the owner another session's challenge and
// have the owner sign a request over it; it is the caller's key inside the request that is not the relay's to change.
func (c *conn) checkCaller(req *TerminalRequest) error {
	if len(req.From) != ed25519.PublicKeySize || !ed25519.PublicKey(req.From).Equal(c.callerKey) {
		return errors.New("this request was signed for a session of another node than the one that sent it: it is refused " +
			"(a node that kept the owner's request cannot send it on its own session)")
	}

	if req.NotAfter == 0 {
		return errors.New("this request names no time it is good until: update zmina on the owner's node")
	}

	now, until := c.clock(), time.Unix(req.NotAfter, 0)

	switch {
	case now.After(until.Add(requestSkew)):
		return fmt.Errorf("this request is out of date: it was good until %s and it is %s here; it is signed for %s, so run the "+
			"command again (and check that the two nodes' clocks are within a minute of each other)", until.UTC().Format(time.RFC3339),
			now.UTC().Format(time.RFC3339), requestLife)
	case until.After(now.Add(requestAheadMax)):
		return fmt.Errorf("this request is good until %s, further ahead than the %s an owner's node signs for: the two nodes' clocks "+
			"differ by more than that, or the request is not the owner's own", until.UTC().Format(time.RFC3339), requestLife)
	}

	return nil
}

// legacyNoticeEvery is how often a node says it took an old-form request from the same caller: the cockpit asks every
// peer every 20 s, so one line a day is enough to show that old requests still arrive.
const legacyNoticeEvery = 24 * time.Hour

// legacyRequest says, at most once a day per caller, that an owner request in the old form was taken.
func (n *Node) legacyRequest(c *conn, op string) {
	if n.Notice == nil {
		return
	}
	now := time.Now
	if c.now != nil {
		now = c.now
	}
	if !n.NoticeDue("terminal-unbound:"+c.peer.Name, now(), legacyNoticeEvery) {
		return
	}
	n.Notice("terminal-unbound", fmt.Sprintf("took %s from %s signed in the old form, bound to no node (the caller says terminal_v2: %t); "+
		"zmina node strict on, once every node runs a zmina that binds its requests, refuses it", op, c.peer.Name, c.peer.TerminalV2))
}

func terminalSize(cols, rows uint16) bool {
	return cols >= 2 && cols <= 500 && rows >= 2 && rows <= 300
}

func (n *Node) serveTerminal(ctx context.Context, c *conn, w wire, s *TerminalServices) error {
	fail := func(err error) error { _ = c.send(wire{Op: "err", Err: err.Error()}); return err }
	if w.Terminal == nil {
		return fail(errors.New("terminal access requires the owner's signature"))
	}
	req := w.Terminal

	// The size of what a move carries is checked before the request's signature is, which reads all of it.
	if roleOp(w.Op) && len(req.Payload) > rolePayloadMax(w.Op) {
		return fail(fmt.Errorf("%s carries at most %d bytes: this one has %d", w.Op, rolePayloadMax(w.Op), len(req.Payload)))
	}

	if w.Op == "org/put" && len(req.Payload) > OrgDeclMax {
		return fail(fmt.Errorf("the declaration is %d bytes: a node takes at most %d", len(req.Payload), OrgDeclMax))
	}

	form := n.requestForm(c, w.Op, *req)
	switch {
	case form == formNone:
		return fail(errors.New("terminal access requires the owner's signature"))
	case boundCaller(w.Op) && form != formBound:
		// Whatever strict_requests says: a push, a move or a write to a work changes what the node runs or holds, and only a request
		// bound to this node, to the key it proved and to this session's challenge may.
		if w.Op == "work/act" {
			return fail(errors.New("a write to a work takes only a request bound to this node: update zmina on the owner's node"))
		}

		return fail(fmt.Errorf("%s takes only an owner request bound to this node: update zmina on the owner's node", w.Op))
	case form == formLegacy && n.StrictRequests:
		return fail(errors.New("this node takes only owner requests addressed to it (strict_requests is on): update zmina on the owner's node"))
	case form == formLegacy:
		n.legacyRequest(c, w.Op)
	}
	// A bound request names this node whatever it asks; an old one only when it writes (todo/act, alarm/act), and
	// when it names a node at all it names this one.
	if (form == formBound || req.To != "" || w.Op == "todo/act" || w.Op == "alarm/act") && req.To != n.Name {
		return fail(fmt.Errorf("this request is for node %q, not %s", req.To, n.Name))
	}
	if s == nil {
		return fail(errors.New("this node has no terminal service; update zmina"))
	}
	if boundCaller(w.Op) {
		if err := c.checkCaller(req); err != nil {
			return fail(err)
		}
	}
	if w.Op == "crew/put" {
		return n.serveCrewPut(c, req, s)
	}

	if w.Op == "org/put" {
		return n.serveOrgPut(c, req, s)
	}

	if w.Op == "work/act" {
		return n.serveWorkAct(c, req, s)
	}

	if roleOp(w.Op) {
		return n.serveRoleOp(c, w.Op, req, s)
	}
	if w.Op == "terminal/list" {
		targets, err := s.List()
		if err != nil {
			return fail(err)
		}
		return c.send(wire{Op: "terminal/targets", Targets: targets})
	}
	if w.Op == "crew/status" {
		if s.Status == nil {
			return fail(errors.New("crew status unavailable; update zmina on this node"))
		}
		data, err := s.Status(req.Action)
		if err != nil {
			return fail(err)
		}
		return c.send(wire{Op: "crew/status-result", Data: data})
	}
	if w.Op == "item/read" {
		if s.Items == nil {
			return fail(errors.New("item cards unavailable; update zmina on this node"))
		}
		data, err := s.Items(req.Crew, req.Text)
		if err != nil {
			return fail(err)
		}
		return c.send(wire{Op: "item/result", Data: data})
	}
	if w.Op == "todo/act" || w.Op == "alarm/act" {
		var line string
		var err error
		switch {
		case w.Op == "todo/act" && s.TodoAct != nil:
			line, err = s.TodoAct(req.Crew, req.Action, req.ID, req.Text)
		case w.Op == "alarm/act" && s.AlarmAct != nil:
			line, err = s.AlarmAct(req.Crew, req.Action, req.ID, req.When, req.Text, req.Role)
		default:
			err = errors.New("answering from another node's cockpit is unavailable; update zmina on this node")
		}
		if err != nil {
			return fail(err)
		}
		return c.send(wire{Op: "act/result", Text: line})
	}
	if strings.HasPrefix(w.Op, "chat/") {
		var snapshot chat.Snapshot
		var err error
		switch {
		case w.Op == "chat/read" && s.ChatReadSince != nil:
			snapshot, err = s.ChatReadSince(req.Crew, req.Role, req.Cursor)
		case w.Op == "chat/read" && s.ChatRead != nil:
			snapshot, err = s.ChatRead(req.Crew, req.Role)
		case w.Op == "chat/upload" && s.ChatUpload != nil && req.Upload != nil:
			var meta chat.Attachment
			meta, err = s.ChatUpload(req.Crew, req.Role, *req.Upload)
			snapshot.Uploaded = &meta
		case w.Op == "chat/file" && s.ChatFile != nil:
			var file chat.Upload
			file, err = s.ChatFile(req.Crew, req.Role, req.FileID)
			snapshot.File = &file
		case w.Op == "chat/send" && s.ChatSendFiles != nil:
			snapshot, err = s.ChatSendFiles(req.Crew, req.Role, req.ID, req.Text, req.Files)
		case w.Op == "chat/send" && s.ChatSend != nil && len(req.Files) == 0:
			snapshot, err = s.ChatSend(req.Crew, req.Role, req.ID, req.Text)
		case w.Op == "chat/action" && s.ChatAction != nil:
			snapshot, err = s.ChatAction(req.Crew, req.Role, req.Action)
		case w.Op == "chat/paths" && s.ChatPaths != nil:
			snapshot, err = s.ChatPaths(req.Crew, req.Role, req.Text)
		case w.Op == "chat/rolefile" && s.ChatRoleFile != nil:
			var file chat.Upload
			file, err = s.ChatRoleFile(req.Crew, req.Role, req.Text)
			snapshot.File = &file
		case w.Op == "chat/looked" && s.ChatLooked != nil:
			var file chat.Upload
			file, err = s.ChatLooked(req.Crew, req.Role, req.Text, req.Action == "thumb")
			snapshot.File = &file
		default:
			err = errors.New("chat unavailable; update zmina on this node")
		}
		if err != nil {
			return fail(err)
		}
		return c.send(wire{Op: "chat/result", Chat: &snapshot})
	}
	if w.Op == "terminal/history" {
		if req.Lines < 1 || req.Lines > 10000 {
			return fail(errors.New("history lines: 1–10000"))
		}
		if s.History == nil {
			return fail(errors.New("terminal history unavailable; update zmina on this node"))
		}
		text, err := s.History(req.Crew, req.Role, req.Lines)
		if err != nil {
			return fail(err)
		}
		return c.send(wire{Op: "terminal/history-result", Text: HistoryText(text)})
	}
	if !terminalSize(req.Cols, req.Rows) {
		return fail(errors.New("terminal size: 2–500 columns, 2–300 rows"))
	}
	tty, err := s.Open(ctx, req.Crew, req.Role, req.Cols, req.Rows)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = tty.Close() }()
	if err = c.send(wire{Op: "terminal/ready"}); err != nil {
		return err
	}
	// One encoder per direction. A terminal's output ending also interrupts the blocking request read.
	done := make(chan error, 1)
	go func() {
		var result error
		for {
			var frame wire
			if result = c.dec.Decode(&frame); result != nil {
				break
			}
			switch frame.Op {
			case "terminal/input":
				if len(frame.Data) > 64<<10 {
					result = errors.New("terminal input too large")
				} else {
					_, result = tty.Write(frame.Data)
				}
			case "terminal/resize":
				if !terminalSize(frame.Cols, frame.Rows) {
					result = errors.New("invalid terminal size")
				} else {
					result = tty.Resize(frame.Cols, frame.Rows)
				}
			case "terminal/close":
				result = io.EOF
			default:
				result = fmt.Errorf("unknown terminal frame %q", frame.Op)
			}
			if result != nil {
				break
			}
		}
		_ = tty.Close()
		done <- result
	}()
	buf := make([]byte, 16<<10)
	for {
		count, rerr := tty.Read(buf)
		if count > 0 {
			if err = c.send(wire{Op: "terminal/output", Data: buf[:count]}); err != nil {
				return err
			}
		}
		if rerr != nil {
			break
		}
	}
	_ = c.send(wire{Op: "terminal/closed"})
	// Serve's caller owns the connection and closes it on return, releasing the input reader.
	select {
	case err := <-done:
		if !errors.Is(err, io.EOF) {
			return err
		}
	default:
	}
	return nil
}

// TerminalList discovers roles through the same authenticated, routed mesh transport as attachments.
func (n *Node) TerminalList(ctx context.Context, t Transport, node string) ([]TerminalTarget, error) {
	rw, c, err := n.terminalConnect(ctx, t, node)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rw.Close() }()
	if err = n.terminalRequest(c, "terminal/list", TerminalRequest{}); err != nil {
		return nil, err
	}
	w, err := c.expect("terminal/targets")
	return w.Targets, err
}

// CrewStatus reads what a node's crews show on the cockpit (kind "" or "cost"), as the node's JSON. Owner only.
func (n *Node) CrewStatus(ctx context.Context, t Transport, node, kind string) ([]byte, error) {
	rw, c, err := n.terminalConnect(ctx, t, node)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rw.Close() }()
	if err = n.terminalRequest(c, "crew/status", TerminalRequest{Action: kind}); err != nil {
		return nil, err
	}
	w, err := c.expect("crew/status-result")
	return w.Data, err
}

// ItemRead resolves ids of one of a node's crews (comma-separated) as that node's JSON. Owner only.
func (n *Node) ItemRead(ctx context.Context, t Transport, node, crew, ids string) ([]byte, error) {
	rw, c, err := n.terminalConnect(ctx, t, node)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rw.Close() }()
	if err = n.terminalRequest(c, "item/read", TerminalRequest{Crew: crew, Text: ids}); err != nil {
		return nil, err
	}
	w, err := c.expect("item/result")
	return w.Data, err
}

// HistoryText bounds history snapshots by bytes as well as lines. Keep a valid UTF-8 suffix.
func HistoryText(text string) string {
	const maxBytes = 2 << 20
	if len(text) > maxBytes {
		text = text[len(text)-maxBytes:]
		for len(text) > 0 && !utf8.RuneStart(text[0]) {
			text = text[1:]
		}
	}
	return text
}

// TerminalHistory reads retained role history without entering copy mode or sending input to the role.
func (n *Node) TerminalHistory(ctx context.Context, t Transport, node, crew, role string, lines int) (string, error) {
	rw, c, err := n.terminalConnect(ctx, t, node)
	if err != nil {
		return "", err
	}
	defer func() { _ = rw.Close() }()
	if err = n.terminalRequest(c, "terminal/history", TerminalRequest{Crew: crew, Role: role, Lines: lines}); err != nil {
		return "", err
	}
	w, err := c.expect("terminal/history-result")
	return w.Text, err
}

// OpenTerminal attaches to an existing remote role. The connection lasts until Close or ctx cancellation.
func (n *Node) OpenTerminal(ctx context.Context, t Transport, node, crew, role string, cols, rows uint16) (Terminal, error) {
	rw, c, err := n.terminalConnect(ctx, t, node)
	if err != nil {
		return nil, err
	}
	if err = n.terminalRequest(c, "terminal/open", TerminalRequest{Crew: crew, Role: role, Cols: cols, Rows: rows}); err == nil {
		_, err = c.expect("terminal/ready")
	}
	if err != nil {
		_ = rw.Close()
		return nil, err
	}
	return &remoteTerminal{rw: rw, c: c}, nil
}

func (n *Node) terminalConnect(ctx context.Context, t Transport, node string) (io.ReadWriteCloser, *conn, error) {
	child, cancel := context.WithCancel(ctx)
	timer := time.AfterFunc(30*time.Second, cancel)
	rw, err := n.route(child, t, node, nil)
	if err != nil {
		timer.Stop()
		cancel()
		return nil, nil, err
	}
	rw = &cancelStream{ReadWriteCloser: rw, cancel: cancel}
	c := newConn(rw)
	if _, err = n.open(c, node, time.Now); err != nil {
		timer.Stop()
		_ = rw.Close()
		return nil, nil, err
	}
	timer.Stop()
	return rw, c, nil
}

// route creates a byte tunnel; the destination still authenticates the original caller end to end.
// Unlike queued notes, live terminals need every hop online, and never wait in an outbox. A node with no address
// and no relay is reached only while it calls in (callback.go): the work that needs it waits for that, not the route.
func (n *Node) route(ctx context.Context, t Transport, target string, via []string) (io.ReadWriteCloser, error) {
	if !ValidName(target) || target == n.Name || len(via) >= maxHops || slices.Contains(via, n.Name) {
		return nil, errors.New("invalid or looping terminal route")
	}
	return n.routeVia(ctx, t, target, via, nil)
}

func (n *Node) routeVia(ctx context.Context, t Transport, target string, via, visiting []string) (io.ReadWriteCloser, error) {
	if slices.Contains(visiting, target) || len(visiting) >= maxHops {
		return nil, errors.New("looping terminal relay discovery")
	}
	visiting = append(slices.Clone(visiting), target)
	if cb, ok := t.(*callBack); ok && cb.node == target {
		return cb.mux.open(ctx)
	}
	book, err := n.Peers()
	if err != nil {
		return nil, err
	}
	var dest *Peer
	for i := range book {
		if book[i].Name == target {
			dest = &book[i]
			break
		}
	}
	if dest == nil {
		return nil, fmt.Errorf("unknown mesh node %q", target)
	}
	var errs []error
	for _, addr := range dest.Addrs {
		rw, err := t.Dial(ctx, addr)
		if err == nil {
			return rw, nil
		}
		errs = append(errs, err)
	}
	via = append(slices.Clone(via), n.Name)
	for _, relay := range dest.relays(book) {
		if relay == target || slices.Contains(via, relay) {
			continue
		}
		rw, err := n.routeVia(ctx, t, relay, via[:len(via)-1], visiting)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		c := newConn(rw)
		if _, err = n.open(c, relay, time.Now); err == nil {
			err = c.send(wire{Op: "terminal/tunnel", Node: target, Via: via})
			if err == nil {
				_, err = c.expect("terminal/tunnel-ready")
			}
		}
		if err == nil {
			return &bufferedTunnel{ReadWriteCloser: rw, reader: io.MultiReader(c.dec.Buffered(), rw)}, nil
		}
		_ = rw.Close()
		errs = append(errs, err)
	}
	if len(errs) == 0 {
		return nil, fmt.Errorf("no live route to %s: %w", target, ErrNoRoute)
	}
	return nil, fmt.Errorf("no live route to %s: %w", target, errors.Join(errs...))
}

type bufferedTunnel struct {
	io.ReadWriteCloser
	reader io.Reader
}

func (t *bufferedTunnel) Read(p []byte) (int, error) { return t.reader.Read(p) }

func (n *Node) serveTunnel(ctx context.Context, rw io.ReadWriter, c *conn, w wire, t Transport) error {
	fail := func(err error) error { _ = c.send(wire{Op: "err", Err: err.Error()}); return err }
	if t == nil {
		return fail(errors.New("terminal routing unavailable; update zmina"))
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	dst, err := n.route(child, t, w.Node, w.Via)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = dst.Close() }()
	if err = c.send(wire{Op: "terminal/tunnel-ready"}); err != nil {
		return err
	}
	go func() { _, _ = io.Copy(dst, io.MultiReader(c.dec.Buffered(), rw)); cancel(); _ = dst.Close() }()
	_, err = io.Copy(rw, dst)
	// Closing the outer transport releases the other copy on return.
	return err
}

type remoteTerminal struct {
	rw  io.ReadWriteCloser
	c   *conn
	buf bytes.Buffer
	mu  sync.Mutex
}

func (t *remoteTerminal) Read(p []byte) (int, error) {
	for t.buf.Len() == 0 {
		var w wire
		if err := t.c.dec.Decode(&w); err != nil {
			return 0, err
		}
		switch w.Op {
		case "terminal/output":
			if len(w.Data) > 64<<10 {
				return 0, errors.New("terminal output too large")
			}
			t.buf.Write(w.Data)
		case "terminal/closed":
			return 0, io.EOF
		case "err":
			return 0, errors.New(w.Err)
		default:
			return 0, fmt.Errorf("unknown terminal frame %q", w.Op)
		}
	}
	return t.buf.Read(p)
}
func (t *remoteTerminal) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	count := 0
	for len(p) > 0 {
		size := min(len(p), 16<<10)
		if err := t.c.send(wire{Op: "terminal/input", Data: p[:size]}); err != nil {
			return count, err
		}
		p = p[size:]
		count += size
	}
	return count, nil
}
func (t *remoteTerminal) Resize(cols, rows uint16) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.c.send(wire{Op: "terminal/resize", Cols: cols, Rows: rows})
}
func (t *remoteTerminal) Close() error { return t.rw.Close() }

// cancelStream ends the SSH process before waiting for it, including on a browser disconnect.
type cancelStream struct {
	io.ReadWriteCloser
	cancel context.CancelFunc
}

func (s *cancelStream) Close() error { s.cancel(); return s.ReadWriteCloser.Close() }

// Chat transports structured owner operations through the same authenticated mesh routes as terminals.
func (n *Node) Chat(ctx context.Context, t Transport, node, op string, request TerminalRequest) (chat.Snapshot, error) {
	rw, c, err := n.terminalConnect(ctx, t, node)
	if err != nil {
		return chat.Snapshot{}, err
	}
	defer func() { _ = rw.Close() }()
	if err = n.terminalRequest(c, op, request); err != nil {
		return chat.Snapshot{}, err
	}
	w, err := c.expect("chat/result")
	if err != nil {
		return chat.Snapshot{}, err
	}
	if w.Chat == nil {
		return chat.Snapshot{}, errors.New("peer returned no chat snapshot")
	}
	return *w.Chat, nil
}

// Act is an owner-signed write to one of a peer's crews from this node's cockpit: todo/act or alarm/act. It returns
// what the peer says was done.
func (n *Node) Act(ctx context.Context, t Transport, node, op string, request TerminalRequest) (string, error) {
	rw, c, err := n.terminalConnect(ctx, t, node)
	if err != nil {
		return "", err
	}
	defer func() { _ = rw.Close() }()
	request.To = node
	if err = n.terminalRequest(c, op, request); err != nil {
		return "", err
	}
	w, err := c.expect("act/result")
	if err != nil {
		return "", err
	}
	return w.Text, nil
}

// HoldsOwnerKey is true on the owner's node: the one that may read and open other nodes' crews.
func (n *Node) HoldsOwnerKey() bool {
	key, err := readKey(filepath.Join(n.Dir, "owner.key"))
	return err == nil && key.Public().(ed25519.PublicKey).Equal(n.Owner)
}
