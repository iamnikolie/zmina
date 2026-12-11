package mesh

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// CrewBodyPrefix starts a typed body between roles of one crew on two nodes: a line, a task request, a task's
// outcome or a receipt. Every body that starts with crewBodyMark is read as typed, and refused when it does not read:
// never as prose, never handed on as a plain line. A later format keeps the prefix and moves V.
const CrewBodyPrefix = "[zmina-crew]"

// crewBodyMark is what makes a body typed: CrewBodyPrefix, and with crewBodyKin any look-alike of it ("[zmina-crew-v2]").
const (
	crewBodyMark = CrewBodyPrefix
	crewBodyKin  = "[zmina-crew-"
)

// CrewBodyVersion is the version of the typed body this zmina writes and reads.
const CrewBodyVersion = 1

// The kinds of a typed body.
const (
	KindCrewLine    = "crew-line"
	KindTaskRequest = "task-request"
	KindTaskOutcome = "task-outcome"
	KindReceipt     = "receipt"
	// KindTaskClose is a lead's close, drop or reopen of a task it filed for its worker on another node; KindAskReply is a
	// lead's answer to, or lift of, a question its worker on another node asked it. Each names only the task or the ask:
	// the node that holds it checks who may (the task's filer, the ask's addressee) and the role it is of.
	KindTaskClose = "task-close"
	KindAskReply  = "ask-reply"
)

// The two receipt tracks: what became of a line on its way to the role (delivery), and what became of a request
// (outcome). They are not one ranked list, and neither is TellStages (a plain line to a dispatcher).
const (
	TrackDelivery = "delivery"
	TrackOutcome  = "outcome"
)

// DeliveryStages are the stages of the delivery track, in order: queued for the role at the destination, in its
// conversation, acknowledged by the role itself (read is sent only on the target role's own ack).
var DeliveryStages = []string{"queued", "submitted", "read"}

// OutcomeStages are the outcomes of a request: created (a task request made a task there; TaskID names it) or
// rejected (refused for good; Reason says why). A line can only be rejected.
var OutcomeStages = []string{"created", "rejected"}

// TaskEvents are what a task outcome reports: a result ready (revisioned) apart from the task's closure.
var TaskEvents = []string{"result-ready", "done", "parked", "dropped"}

// The two tracks of a task's outcomes, each with revisions of its own: its result (result-ready), and its closure (done,
// parked, dropped; a task reopened and closed again is a later revision of it).
const (
	OutcomeResult  = "result"
	OutcomeClosure = "closure"
)

// OutcomeTrack is the track of a task event: result for result-ready, closure for the rest.
func OutcomeTrack(event string) string {
	if event == "result-ready" {
		return OutcomeResult
	}

	return OutcomeClosure
}

// GistMax is the longest gist an outcome carries, in bytes: the head of the report, never the report.
const GistMax = 500

// AnswerMax is the most bytes of an answer (a waited task's result, or the note it was closed with) one outcome carries, as the
// answer is written, before the JSON around it: a body is at most BodyMax, and what is left of it holds the outcome's own words.
const AnswerMax = 12000

// ReasonMax is the longest refusal reason a receipt carries, in bytes.
const ReasonMax = 500

// CrewBody is the typed body. The node and crew of either end come only from the signed envelope's addresses, never
// from here. RequestID is stable across retries of the same request; Correlation names the request a receipt or an
// outcome answers.
type CrewBody struct {
	V           int             `json:"v"`
	Kind        string          `json:"kind"`
	RequestID   string          `json:"request_id"`
	FromRole    string          `json:"from_role,omitempty"`
	ToRole      string          `json:"to_role,omitempty"`
	Correlation string          `json:"correlation,omitempty"`
	Payload     json.RawMessage `json:"payload"`
	// Roam is the writer's holder record of the role the body is for, set only when that role roams (roam: true): the
	// receiver adopts it when its epoch is above its own. A zmina from before it refuses a body that carries it, and a
	// crew with no roaming role never sends one.
	Roam *RoamHolder `json:"roam,omitempty"`
}

// CrewLine is the payload of a line from one role to another. Task is a task named on the sender's side, carried as
// text ("alpha T-14"): there is no card of it at the destination. Org and Rev, on a line between the crews of an
// organization only, are the organization and the rev of its declaration the line was written under: each hand and
// admission of it is read on them, never on what a crew file says then. Both or neither; a line within a crew has none.
type CrewLine struct {
	Text string `json:"text"`
	Task string `json:"task,omitempty"`
	Org  string `json:"org,omitempty"`
	Rev  int64  `json:"rev,omitempty"`
}

// TaskRequest is the payload of a request for a task on the destination's ledger: only these fields cross.
type TaskRequest struct {
	Asked    string   `json:"asked"`
	Title    string   `json:"title,omitempty"`
	Project  string   `json:"project,omitempty"`
	Repo     string   `json:"repo,omitempty"`
	Worktree bool     `json:"worktree,omitempty"`
	Criteria []string `json:"criteria,omitempty"`
	Note     string   `json:"note,omitempty"`
	// Wait says the role that asked waits on its command line for the answer (task new --wait): the closure's outcome carries
	// it (TaskOutcome.Answer). A node that does not know the field refuses the request, with why.
	Wait bool `json:"wait,omitempty"`
}

// TaskOutcome is the payload of what became of a requested task, keyed by the request (Correlation) and Revision:
// ordered by revision, never by clock. Answer is, on the closure of a task asked with Wait, the task's result or the note it was
// closed with, at most AnswerMax bytes.
type TaskOutcome struct {
	TaskID   string `json:"task_id"`
	Event    string `json:"event"`
	Revision int    `json:"revision"`
	Gist     string `json:"gist,omitempty"`
	Answer   string `json:"answer,omitempty"`
}

// Receipt is the payload of a receipt: the envelope it answers, its track and stage, when, and for an outcome the
// task made or the reason it was refused. The node and crew that answered are the receipt envelope's sender.
type Receipt struct {
	Envelope string    `json:"envelope"`
	Track    string    `json:"track"`
	Stage    string    `json:"stage"`
	At       time.Time `json:"at"`
	TaskID   string    `json:"task_id,omitempty"`
	Reason   string    `json:"reason,omitempty"`
}

// CloseStates are what a task close may set: closed as done or dropped, or open again (sent back).
var CloseStates = []string{"done", "dropped", "open"}

// TaskClose is the payload of a task close: the task on the destination's ledger, the state it is set to and its note.
type TaskClose struct {
	TaskID string `json:"task_id"`
	State  string `json:"state"`
	Note   string `json:"note,omitempty"`
}

// ReplyActions are what a reply to an ask does: the todo answers an addressee gives, or lift (to the owner's list).
var ReplyActions = []string{"yes", "done", "answer", "ignore", "lift"}

// AskReply is the payload of a reply to an ask on the destination: its id there, what is done with it, and the words of an
// answer (answer only).
type AskReply struct {
	AskID  string `json:"ask_id"`
	Action string `json:"action"`
	Answer string `json:"answer,omitempty"`
}

// askIDRe is an ask's id on its node.
var askIDRe = regexp.MustCompile(`^A-[0-9]{1,9}$`)

// requestIDRe is what a request id may be: a word that names a file and reads in a log line.
var requestIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

// taskIDRe is a task's id on its ledger.
var taskIDRe = regexp.MustCompile(`^T-[0-9]{1,9}$`)

// roleRe is a role key of a crew: a role's name and, for one of its copies, its number (dev#2), as the crew file
// makes them (crew.Role.Instance). The mesh keeps no crew; the destination checks the role is one of its own.
var roleRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}(#[1-9][0-9]?)?$`)

// IsCrewBody reports a body that is typed, or claims to be: it is read only as such.
func IsCrewBody(body string) bool {
	return strings.HasPrefix(body, crewBodyMark) || strings.HasPrefix(body, crewBodyKin)
}

// NewRequestID is a fresh request id written on node: kept with the request so every retry carries the same one.
func NewRequestID(node string, now time.Time) (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}

	return node + "-" + now.UTC().Format("20060102T150405") + "-" + hex.EncodeToString(b[:]), nil
}

// NewCrewBody is a typed body of kind with payload, ready to encode.
func NewCrewBody(kind, requestID, fromRole, toRole, correlation string, payload any) (CrewBody, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return CrewBody{}, err
	}

	b := CrewBody{V: CrewBodyVersion, Kind: kind, RequestID: requestID, FromRole: fromRole, ToRole: toRole,
		Correlation: correlation, Payload: raw}

	return b, b.Validate()
}

// EncodeCrewBody is the envelope body of b: CrewBodyPrefix and its JSON, after the same checks a receiver makes.
func EncodeCrewBody(b CrewBody) (string, error) {
	if err := b.Validate(); err != nil {
		return "", err
	}

	raw, err := json.Marshal(b)
	if err != nil {
		return "", err
	}

	return CrewBodyPrefix + string(raw), nil
}

// DecodeCrewBody reads a typed body strictly: the exact prefix, one JSON object with no field this version does not
// know (in it or its payload), v of this version, a known kind and a payload that holds for it. Anything else is an
// error that says why; the body is then refused, never read as prose.
func DecodeCrewBody(body string) (CrewBody, error) {
	var b CrewBody

	if !strings.HasPrefix(body, CrewBodyPrefix) {
		return b, fmt.Errorf("typed crew body: does not start with %s", CrewBodyPrefix)
	}

	raw := []byte(strings.TrimPrefix(body, CrewBodyPrefix))

	// The version first, so a newer format is named as such and not as a malformed one.
	var head struct {
		V    int    `json:"v"`
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return b, fmt.Errorf("typed crew body does not read: %w", err)
	}

	if head.V != CrewBodyVersion {
		return b, fmt.Errorf("typed crew body v%d: this zmina reads v%d; update it", head.V, CrewBodyVersion)
	}

	if err := strictJSON(raw, &b); err != nil {
		return CrewBody{}, fmt.Errorf("typed crew body does not read: %w", err)
	}

	if err := b.Validate(); err != nil {
		return CrewBody{}, err
	}

	return b, nil
}

// Validate checks a body as a receiver does: version, kind, ids, roles and its payload.
func (b CrewBody) Validate() error {
	if b.V != CrewBodyVersion {
		return fmt.Errorf("typed crew body v%d: this zmina reads v%d; update it", b.V, CrewBodyVersion)
	}

	if !requestIDRe.MatchString(b.RequestID) {
		return fmt.Errorf("%s: invalid request id %q", b.Kind, b.RequestID)
	}

	if b.Correlation != "" && !requestIDRe.MatchString(b.Correlation) && !ValidEnvelopeID(b.Correlation) {
		return fmt.Errorf("%s: invalid correlation %q", b.Kind, b.Correlation)
	}

	for _, r := range []string{b.FromRole, b.ToRole} {
		if r != "" && !roleRe.MatchString(r) {
			return fmt.Errorf("%s: invalid role %q", b.Kind, r)
		}
	}

	if len(b.Payload) == 0 || bytes.Equal(b.Payload, []byte("null")) {
		return fmt.Errorf("%s: no payload", b.Kind)
	}

	if b.Roam != nil && (!b.Roam.Plain() || b.Roam.Role != b.ToRole) {
		return fmt.Errorf("%s: a holder record that is not plain, or not of the role it is for", b.Kind)
	}

	switch b.Kind {
	case KindCrewLine:
		var p CrewLine
		if err := b.roles(); err != nil {
			return err
		}

		if err := strictJSON(b.Payload, &p); err != nil {
			return fmt.Errorf("crew-line payload: %w", err)
		}

		if strings.TrimSpace(p.Text) == "" {
			return errors.New("crew-line: no text")
		}

		if p.Rev < 0 || (p.Org == "") != (p.Rev == 0) {
			return fmt.Errorf("crew-line: organization %q rev %d: both or neither, a rev from 1", p.Org, p.Rev)
		}
	case KindTaskRequest:
		var p TaskRequest
		if err := b.roles(); err != nil {
			return err
		}

		if err := strictJSON(b.Payload, &p); err != nil {
			return fmt.Errorf("task-request payload: %w", err)
		}

		if strings.TrimSpace(p.Asked) == "" {
			return errors.New("task-request: nothing asked")
		}
	case KindTaskOutcome:
		var p TaskOutcome
		if err := b.roles(); err != nil {
			return err
		}

		if b.Correlation == "" {
			return errors.New("task-outcome: no correlation to the request")
		}

		if err := strictJSON(b.Payload, &p); err != nil {
			return fmt.Errorf("task-outcome payload: %w", err)
		}

		if !taskIDRe.MatchString(p.TaskID) {
			return fmt.Errorf("task-outcome: invalid task id %q", p.TaskID)
		}

		if !slices.Contains(TaskEvents, p.Event) {
			return fmt.Errorf("task-outcome: unknown event %q", p.Event)
		}

		if p.Revision < 1 {
			return fmt.Errorf("task-outcome: revision %d, want 1 or more", p.Revision)
		}

		if len(p.Gist) > GistMax {
			return fmt.Errorf("task-outcome: a gist of %d bytes, at most %d", len(p.Gist), GistMax)
		}

		if len(p.Answer) > AnswerMax {
			return fmt.Errorf("task-outcome: an answer of %d bytes, at most %d", len(p.Answer), AnswerMax)
		}

		if p.Answer != "" && OutcomeTrack(p.Event) != OutcomeClosure {
			return fmt.Errorf("task-outcome: %s carries no answer: only a closure does", p.Event)
		}
	case KindTaskClose:
		var p TaskClose
		if b.FromRole == "" {
			return errors.New("task-close: needs from_role")
		}

		if err := strictJSON(b.Payload, &p); err != nil {
			return fmt.Errorf("task-close payload: %w", err)
		}

		if !taskIDRe.MatchString(p.TaskID) {
			return fmt.Errorf("task-close: invalid task id %q", p.TaskID)
		}

		if !slices.Contains(CloseStates, p.State) {
			return fmt.Errorf("task-close: state %q, want one of %s", p.State, strings.Join(CloseStates, ", "))
		}
	case KindAskReply:
		var p AskReply
		if b.FromRole == "" {
			return errors.New("ask-reply: needs from_role")
		}

		if err := strictJSON(b.Payload, &p); err != nil {
			return fmt.Errorf("ask-reply payload: %w", err)
		}

		if !askIDRe.MatchString(p.AskID) {
			return fmt.Errorf("ask-reply: invalid ask id %q", p.AskID)
		}

		if !slices.Contains(ReplyActions, p.Action) {
			return fmt.Errorf("ask-reply: action %q, want one of %s", p.Action, strings.Join(ReplyActions, ", "))
		}

		if (p.Action == "answer") != (strings.TrimSpace(p.Answer) != "") {
			return errors.New("ask-reply: an answer carries words, and only an answer does")
		}
	case KindDispatch:
		var p Dispatch
		if err := b.roles(); err != nil {
			return err
		}

		if err := strictJSON(b.Payload, &p); err != nil {
			return fmt.Errorf("dispatch payload: %w", err)
		}

		return p.Validate()
	case KindReceipt:
		var p Receipt
		if b.Correlation == "" {
			return errors.New("receipt: no correlation to what it answers")
		}

		if err := strictJSON(b.Payload, &p); err != nil {
			return fmt.Errorf("receipt payload: %w", err)
		}

		return p.Validate()
	default:
		return fmt.Errorf("typed crew body: unknown kind %q", b.Kind)
	}

	return nil
}

// roles checks a body that a role writes to a role: both named.
func (b CrewBody) roles() error {
	if b.FromRole == "" || b.ToRole == "" {
		return fmt.Errorf("%s: needs from_role and to_role", b.Kind)
	}

	return nil
}

// Validate checks a receipt's own fields: the envelope it answers, a stage of its track, a time, and the task id of
// created or the reason of rejected.
func (r Receipt) Validate() error {
	if !ValidEnvelopeID(r.Envelope) {
		return fmt.Errorf("receipt: invalid envelope id %q", r.Envelope)
	}

	switch r.Track {
	case TrackDelivery:
		if !slices.Contains(DeliveryStages, r.Stage) {
			return fmt.Errorf("receipt: %q is no stage of the delivery track", r.Stage)
		}
	case TrackOutcome:
		if !slices.Contains(OutcomeStages, r.Stage) {
			return fmt.Errorf("receipt: %q is no stage of the outcome track", r.Stage)
		}
	default:
		return fmt.Errorf("receipt: unknown track %q", r.Track)
	}

	if r.At.IsZero() {
		return errors.New("receipt without a time")
	}

	if r.Stage == "created" && !taskIDRe.MatchString(r.TaskID) {
		return fmt.Errorf("receipt created: invalid task id %q", r.TaskID)
	}

	if r.Stage != "created" && r.TaskID != "" {
		return fmt.Errorf("receipt %s: carries a task id", r.Stage)
	}

	if r.Stage == "rejected" && strings.TrimSpace(r.Reason) == "" {
		return errors.New("receipt rejected: no reason")
	}

	if r.Stage != "rejected" && r.Reason != "" {
		return fmt.Errorf("receipt %s: carries a reason", r.Stage)
	}

	if len(r.Reason) > ReasonMax {
		return fmt.Errorf("receipt: reason of %d bytes, over %d", len(r.Reason), ReasonMax)
	}

	return nil
}

// ReceiptOf is the receipt in a body of kind receipt.
func (b CrewBody) ReceiptOf() (Receipt, error) {
	var r Receipt
	if b.Kind != KindReceipt {
		return r, fmt.Errorf("a %s is not a receipt", b.Kind)
	}

	return r, strictJSON(b.Payload, &r)
}

// strictJSON reads exactly one JSON object into v: no field v does not have, nothing after it.
func strictJSON(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()

	if err := dec.Decode(v); err != nil {
		return err
	}

	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("more after the object")
	}

	return nil
}

// ValidEnvelopeID is an envelope id a receipt may name: one that names an outbox file and reads in a line.
func ValidEnvelopeID(id string) bool {
	return len(id) <= 200 && ValidID(id) && !strings.ContainsFunc(id, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// NewCrewEnvelope writes and signs a typed body from crew on node n to a crew at to. Both ends name a crew: the
// receiver reads the sender's node and crew from the envelope alone.
func (n *Node) NewCrewEnvelope(crew string, to Address, b CrewBody, now time.Time) (Envelope, error) {
	if crew == "" || to.Crew == "" {
		return Envelope{}, errors.New("a typed crew body names the crew at both ends")
	}

	body, err := EncodeCrewBody(b)
	if err != nil {
		return Envelope{}, err
	}

	return n.newEnvelope("", crew, to, body, now)
}

// shortReason is a refusal reason as a receipt carries it: one plain line of at most ReasonMax bytes, cut between
// characters.
func shortReason(s string) string { return clipPlain(s, ReasonMax) }

// AnswerFits reports whether the outcome p, with its answer, is a typed body that fits BodyMax at its longest ids and roles: the
// text of an answer grows when it is written as JSON (a quote, a line break, a control character), so its length alone says
// nothing.
func AnswerFits(p TaskOutcome) bool {
	raw, err := json.Marshal(p)
	if err != nil {
		return false
	}

	body, err := json.Marshal(CrewBody{V: CrewBodyVersion, Kind: KindTaskOutcome, RequestID: strings.Repeat("r", 128),
		FromRole: strings.Repeat("a", 34), ToRole: strings.Repeat("b", 34), Correlation: strings.Repeat("c", 128), Payload: raw})

	return err == nil && len(CrewBodyPrefix)+len(body) <= BodyMax
}

// ShortGist is a gist as an outcome carries it: one plain line of at most GistMax bytes, cut between characters.
func ShortGist(s string) string { return clipPlain(strings.Join(strings.Fields(s), " "), GistMax) }

// clipPlain is s as one plain line of at most limit bytes, cut between characters with an ellipsis.
func clipPlain(s string, limit int) string {
	s = strings.TrimSpace(Plain(s))
	if len(s) <= limit {
		return s
	}

	cut := limit - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}

	return s[:cut] + "…"
}

// receiptEnvelopeID is the id of the receipt for envelope at stage of track: the same for every try, so a receipt
// written again after a crash replaces the first in the outbox, and the far side's seen list takes only one.
func receiptEnvelopeID(node, envelope, track, stage string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{envelope, track, stage}, "\x00")))

	return node + "-rcpt-" + hex.EncodeToString(sum[:12])
}

// QueueReceipt writes, signs and queues the receipt r from crew on this node for the envelope it names, back to
// origin (the answered envelope's sender). of is the answered body; nil when it did not read, the receipt then
// correlates by the envelope id. The envelope id is fixed by envelope, track and stage: queueing it again replaces
// it. It is in the outbox, synced to disk, when this returns.
func (n *Node) QueueReceipt(crew string, origin Address, of *CrewBody, r Receipt, now time.Time) (Envelope, error) {
	r.Reason = shortReason(r.Reason)

	if err := r.Validate(); err != nil {
		return Envelope{}, err
	}

	id := receiptEnvelopeID(n.Name, r.Envelope, r.Track, r.Stage)

	b := CrewBody{V: CrewBodyVersion, Kind: KindReceipt, RequestID: strings.TrimPrefix(id, n.Name+"-"), Correlation: r.Envelope}
	if of != nil {
		b.FromRole, b.ToRole, b.Correlation = of.ToRole, of.FromRole, of.RequestID
	}

	raw, err := json.Marshal(r)
	if err != nil {
		return Envelope{}, err
	}
	b.Payload = raw

	body, err := EncodeCrewBody(b)
	if err != nil {
		return Envelope{}, err
	}

	e, err := n.newEnvelope(id, crew, origin, body, now)
	if err != nil {
		return Envelope{}, err
	}

	return e, n.Queue(e)
}

// outcomeEnvelopeID is the id of the outcome of revision rev on track of the request requestID: the same for every try, as a
// receipt's is. The caller fixes what a revision says before it queues it, so a copy written again says the same.
func outcomeEnvelopeID(node, requestID, track string, rev int) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{requestID, track, strconv.Itoa(rev)}, "\x00")))

	return node + "-outc-" + hex.EncodeToString(sum[:12])
}

// QueueOutcome writes, signs and queues the outcome p of the task made for request requestID, from crew on this node back to
// origin (the request's sender): from fromRole (the task's role here) to toRole (the role that asked). The envelope id is
// fixed by the request, the track and the revision: queueing it again replaces it. It is in the outbox, synced to disk, when
// this returns.
func (n *Node) QueueOutcome(crew string, origin Address, requestID, fromRole, toRole string, p TaskOutcome, now time.Time) (Envelope, error) {
	id := outcomeEnvelopeID(n.Name, requestID, OutcomeTrack(p.Event), p.Revision)

	b, err := NewCrewBody(KindTaskOutcome, strings.TrimPrefix(id, n.Name+"-"), fromRole, toRole, requestID, p)
	if err != nil {
		return Envelope{}, err
	}

	body, err := EncodeCrewBody(b)
	if err != nil {
		return Envelope{}, err
	}

	e, err := n.newEnvelope(id, crew, origin, body, now)
	if err != nil {
		return Envelope{}, err
	}

	return e, n.Queue(e)
}

// CrewDeliver takes a typed body addressed to crew on this node: from is the writing node and crew (the signed
// envelope's, never the body's), id the envelope's id, sent when its writer sent it. An error that wraps ErrRefused
// refuses it for good: a rejected receipt with the error as its reason goes back to the writer before the envelope
// is acked. Any other error leaves it with the giver, to be handed again. It runs under the node's lock, inside a
// session: it records what it was handed durably and returns; a task, a worktree or a receipt is made after, by the
// ticker, from that record.
type CrewDeliver func(crew string, from Address, id string, b CrewBody, sent time.Time) error

// crewTake is what receive does with a typed body: go on (taken here, or to carry on), drop it for good, or leave
// it with the giver.
type crewTake int

const (
	crewKept crewTake = iota
	crewRefused
	crewLeft
)

// takeCrewBody checks a typed body handed to this node by giver (nil: a local envelope) and, when it is for this
// node, reads it strictly and hands it to CrewLines.
func (n *Node) takeCrewBody(giver *Peer, book []Peer, e Envelope, to Address, now time.Time) (crewTake, error) {
	if giver != nil && !giver.CrewLines {
		// Not taken, not seen: it stays with the giver, whole, and goes once both ends say the word.
		return crewLeft, fmt.Errorf("%s from %s: a typed crew body handed by %s, which has no authenticated crew_lines on this connection; left with it until it says the word (update zmina there)",
			e.ID, e.From, giver.Name)
	}

	if n.CrewLines == nil {
		return crewLeft, fmt.Errorf("%s from %s: this node takes no typed crew bodies; left with the giver", e.ID, e.From)
	}

	// One between two crews is checked on every hop under its own word, never taken on crew_lines alone. A local one
	// (no giver) is a line between crews on this very node.
	between := e.betweenCrews()

	if between && giver != nil && !giver.OrgLines {
		return crewLeft, fmt.Errorf("%s from %s: a line between crews handed by %s, which has no authenticated org_lines on this connection; left with it until it says the word (update zmina there)",
			e.ID, e.From, giver.Name)
	}

	if between && giver != nil && !n.saysOrgLines() {
		return crewLeft, fmt.Errorf("%s from %s: this node does not say org_lines, so it takes no line between crews; left with the giver", e.ID, e.From)
	}

	if to.Node != n.Name {
		// Carried on only toward a destination known to say the word: else the writer keeps it, and its reason.
		why := crewPathMissing(n.Name, book, to.Node)
		if why == "" && between {
			why = orgPathMissing(n.Name, book, to.Node)
		}

		if why != "" {
			return crewLeft, fmt.Errorf("%s from %s: %s; left with the giver", e.ID, e.From, why)
		}

		return crewKept, nil
	}

	from, _ := ParseAddress(e.From)

	b, err := DecodeCrewBody(e.Body)
	if err == nil && (from.Crew == "" || to.Crew == "") {
		err = errors.New("a typed crew body names the crew at both ends")
	}

	if err != nil {
		return n.refuseCrewBody(e, from, to, nil, err, now)
	}

	err = n.CrewLines(to.Crew, from, e.ID, b, e.SentAt())

	switch {
	case err == nil:
		return crewKept, nil
	case errors.Is(err, ErrRefused):
		return n.refuseCrewBody(e, from, to, &b, err, now)
	default:
		return crewLeft, fmt.Errorf("%s: %w", e.ID, err)
	}
}

// crewPathMissing says why node, holding book, cannot carry a typed body on toward dest: dest said crew_lines to it
// in their last session, or a relay told it does; "" when one of them holds.
func crewPathMissing(node string, book []Peer, dest string) string {
	for _, p := range book {
		if p.Name != dest {
			continue
		}

		if p.direct() && p.CrewLines {
			return ""
		}

		for _, r := range p.relays(book) {
			if slices.Contains(p.CrewLinesVia, r) {
				return ""
			}
		}
	}

	return fmt.Sprintf("%s has not said crew_lines to %s, nor has a relay told it does", dest, node)
}

// orgPathMissing is crewPathMissing for a line between crews: dest said org_lines to node, or a relay told it does.
func orgPathMissing(node string, book []Peer, dest string) string {
	for _, p := range book {
		if p.Name != dest {
			continue
		}

		if p.direct() && p.OrgLines {
			return ""
		}

		for _, r := range p.relays(book) {
			if slices.Contains(p.OrgLinesVia, r) {
				return ""
			}
		}
	}

	return fmt.Sprintf("%s has not said org_lines to %s, nor has a relay told it does", dest, node)
}

// carrying reports a typed body for another node that this node holds in its outbox to carry on (nil: it holds none)
// as why the giver keeps its original meanwhile: this node's own reason for not passing it on yet when it has one (the next hop
// lacks crew_lines, the cap), so the writer sees what holds it downstream. The giver drops its original only once a
// later hand finds the copy gone from here: taken further on, or refused there with a receipt to the writer.
func (n *Node) carrying(e Envelope, to Address) error {
	if _, err := os.Stat(n.outboxPath(e.ID)); err != nil {
		return nil
	}

	why := fmt.Sprintf("%s from %s: carried by %s toward %s, not yet taken there; the giver keeps it too until it is", e.ID, e.From, n.Name, to.Node)
	if problem, _ := n.PendingError(e.ID); problem != "" {
		why += ": " + problem
	}

	return errors.New(why)
}

// refuseCrewBody refuses e for good, saying why: the rejected receipt is in the outbox, on disk, before the
// envelope counts as taken, so a lost ack cannot lose the reason. A receipt is never answered with one. When the
// receipt cannot be written, the envelope is left with the giver.
func (n *Node) refuseCrewBody(e Envelope, from, to Address, b *CrewBody, why error, now time.Time) (crewTake, error) {
	refused := fmt.Errorf("%s from %s: %w", e.ID, e.From, why)
	if !errors.Is(why, ErrRefused) {
		refused = fmt.Errorf("%s from %s: %w: %w", e.ID, e.From, ErrRefused, why)
	}

	if (b != nil && b.Kind == KindReceipt) || (b == nil && claimsReceipt(e.Body)) || !ValidEnvelopeID(e.ID) {
		return crewRefused, refused
	}

	r := Receipt{Envelope: e.ID, Track: TrackOutcome, Stage: "rejected", At: now.UTC(), Reason: why.Error()}
	if _, err := n.QueueReceipt(to.Crew, from, b, r, now); err != nil {
		return crewLeft, fmt.Errorf("%s from %s: refused (%v), but its receipt was not written: %w; left with the giver", e.ID, e.From, why, err)
	}

	return crewRefused, refused
}

// claimsReceipt reports a typed body that does not read but says it is a receipt: it gets no receipt back.
func claimsReceipt(body string) bool {
	_, rest, ok := strings.Cut(body, "]")
	if !ok {
		return false
	}

	var head struct {
		Kind string `json:"kind"`
	}

	return json.Unmarshal([]byte(rest), &head) == nil && head.Kind == KindReceipt
}
