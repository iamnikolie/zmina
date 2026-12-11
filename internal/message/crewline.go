package message

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/iamnikolie/zmina/internal/mesh"
)

// A line from a role of a crew to a role of the same crew on another node (zmina send to a role placed elsewhere) is a
// typed body (mesh.KindCrewLine). Its writer keeps what it sent (out/, by request id) and the receipts that came back;
// the node that took it keeps what it took (in/, by envelope id) to send the receipts of its delivery track back:
// queued for the role, in its conversation, read by its own ack.

// CrewLineKeep is how long a crew line's records are kept: the longest a retry of the same envelope can come.
const CrewLineKeep = 30 * 24 * time.Hour

// ErrUnknownCrewLine is a receipt for a crew line this crew holds no record of (pruned, or never sent from here).
var ErrUnknownCrewLine = errors.New("no record of this crew line")

// ErrBadCrewReceipt is a receipt that does not match the crew line it names.
var ErrBadCrewReceipt = errors.New("crew line receipt refused")

// CrewLineRank is a delivery stage's place in mesh.DeliveryStages, -1 for another word.
func CrewLineRank(stage string) int { return slices.Index(mesh.DeliveryStages, stage) }

// Rejection is a request refused for good at its destination: when it said so, when the receipt came here, and why.
type Rejection struct {
	At     time.Time `json:"at"`
	Seen   time.Time `json:"seen"`
	Reason string    `json:"reason"`
}

// Creation is a task request's task made at its destination: when it said so, when the receipt came here, and its id there.
type Creation struct {
	At     time.Time `json:"at"`
	Seen   time.Time `json:"seen"`
	TaskID string    `json:"task_id"`
}

// CrewLineOut is a line, or a request for a task (Kind mesh.KindTaskRequest), a role of this crew sent to a role of it on
// another node, and what the destination reported: for a line, Stages of the delivery track at the destination's times
// and Seen when each receipt came here; for a task request, Created with the task's id there; for either, Rejected when it
// was refused for good. From and To are node/crew addresses; the roles are apart.
type CrewLineOut struct {
	Version   int    `json:"version"`
	RequestID string `json:"request_id"`
	// Kind is mesh.KindTaskRequest for a request for a task, mesh.KindTaskClose or mesh.KindAskReply for a lead's close of a
	// task or reply to an ask kept on that node (Task names it there); empty for a line (the records before task requests had
	// none).
	Kind     string `json:"kind,omitempty"`
	Envelope string `json:"envelope"`
	From     string `json:"from"`
	FromRole string `json:"from_role"`
	To       string `json:"to"`
	ToRole   string `json:"to_role"`
	Task     string `json:"task,omitempty"`
	// Org and Rev are, for a line to another crew's role, the organization and rev it was written under (as its envelope
	// carries them); a record from before had none. Space are the files of the organization's shared space it names, as
	// CrewLineIn.Space.
	Org      string               `json:"org,omitempty"`
	Rev      int64                `json:"rev,omitempty"`
	Space    []string             `json:"space,omitempty"`
	Head     string               `json:"head"`
	Sent     time.Time            `json:"sent"`
	Stage    string               `json:"stage,omitempty"`
	Stages   map[string]time.Time `json:"stages,omitempty"`
	Seen     map[string]time.Time `json:"seen,omitempty"`
	Rejected *Rejection           `json:"rejected,omitempty"`
	Created  *Creation            `json:"created,omitempty"`
	// Result and Closure are the newest outcome of each track the task request's task reported (mesh.OutcomeTrack): a
	// revision lower than or equal to the one kept is a replay, or overtaken, and changes nothing.
	Result  *OutcomeSeen `json:"result,omitempty"`
	Closure *OutcomeSeen `json:"closure,omitempty"`
}

// OutcomeSeen is one outcome of a task request's task at its destination: its event, its revision on its track, its gist,
// when the destination sent it and when it came here; Undelivered says why the role that asked was not told (gone from the
// crew, or placed on another node now), empty when it was told or is still to be. Answer is the closure's answer of a task asked
// with a wait (the result, or the note it was closed with), as the destination sent it.
type OutcomeSeen struct {
	TaskID      string    `json:"task_id"`
	Event       string    `json:"event"`
	Revision    int       `json:"revision"`
	Gist        string    `json:"gist,omitempty"`
	Answer      string    `json:"answer,omitempty"`
	At          time.Time `json:"at"`
	Seen        time.Time `json:"seen"`
	Undelivered string    `json:"undelivered,omitempty"`
}

// Outcome is the record's newest outcome on track (mesh.OutcomeResult or mesh.OutcomeClosure), nil when none came.
func (t CrewLineOut) Outcome(track string) *OutcomeSeen {
	if track == mesh.OutcomeResult {
		return t.Result
	}

	return t.Closure
}

// SetOutcome keeps o as the record's newest outcome on track.
func (t *CrewLineOut) SetOutcome(track string, o OutcomeSeen) {
	if track == mesh.OutcomeResult {
		t.Result = &o
	} else {
		t.Closure = &o
	}
}

// IsTask reports whether the record is of a request for a task, not a line.
func (t CrewLineOut) IsTask() bool { return t.Kind == mesh.KindTaskRequest }

// IsFar reports whether the record is of a lead's close of a task or reply to an ask on that node: no role there reads it, it
// is taken (a read receipt) or refused.
func (t CrewLineOut) IsFar() bool { return t.Kind == mesh.KindTaskClose || t.Kind == mesh.KindAskReply }

// CrewLineIn is a crew line this crew took and queued for its role, kept to send the receipts of its delivery back to
// Origin: Ack is the id it waits under in the role's queue, Receipts when each stage's receipt was queued. Done is
// when the last receipt went; the record stays until CrewLineKeep, so a late copy of the envelope is not queued again.
// Refused is why a line from another crew was dropped before its role had it (its organization's admission, read again
// at delivery, no longer held), at RefusedAt: a rejected receipt says it to the writer, and the line never goes.
type CrewLineIn struct {
	Version   int                  `json:"version"`
	Envelope  string               `json:"envelope"`
	RequestID string               `json:"request_id"`
	Origin    string               `json:"origin"`
	Recipient string               `json:"recipient"`
	FromRole  string               `json:"from_role"`
	ToRole    string               `json:"to_role"`
	Sent      time.Time            `json:"sent,omitzero"`
	At        time.Time            `json:"at"`
	Ack       string               `json:"ack,omitempty"`
	Receipts  map[string]time.Time `json:"receipts,omitempty"`
	Done      time.Time            `json:"done,omitzero"`
	Refused   string               `json:"refused,omitempty"`
	RefusedAt time.Time            `json:"refused_at,omitzero"`
	// Org and Rev are, for a line from another crew's role, the organization and rev on its envelope: its admission at
	// delivery is read on them. A record from before has none, and its line is held. Held says why the line waits in its
	// role's queue now, since HeldAt; empty once it goes or is refused.
	Org    string    `json:"org,omitempty"`
	Rev    int64     `json:"rev,omitempty"`
	Held   string    `json:"held,omitempty"`
	HeldAt time.Time `json:"held_at,omitzero"`
	// Space are the files of the organization's shared space the line names, each as space:<org>@<rev>:<path> with its
	// revision whole: it goes to its role only once this node's copy has every one of those revisions.
	Space []string `json:"space,omitempty"`
}

// CrewLineStore keeps one crew's crew line records: in/ for lines taken, out/ for lines sent, kept/ for task requests sent
// whose record left out/ (PruneOut).
type CrewLineStore struct{ Dir string }

func (s CrewLineStore) path(side, id string) string { return filepath.Join(s.Dir, side, tellFile(id)) }

// LoadIn reads the record of a crew line taken, by its envelope id.
func (s CrewLineStore) LoadIn(envelope string) (CrewLineIn, error) {
	var t CrewLineIn
	if !mesh.ValidEnvelopeID(envelope) {
		return t, errors.New("invalid envelope id")
	}

	if err := readTell(s.path("in", envelope), &t); err != nil {
		return t, err
	}

	if t.Envelope != envelope {
		return t, errors.New("invalid crew line record")
	}

	if t.Receipts == nil {
		t.Receipts = map[string]time.Time{}
	}

	return t, nil
}

// SaveIn writes the record of a crew line taken.
func (s CrewLineStore) SaveIn(t CrewLineIn) error {
	if !mesh.ValidEnvelopeID(t.Envelope) {
		return errors.New("invalid envelope id")
	}

	t.Version = 1

	return writeAtomic(filepath.Join(s.Dir, "in"), tellFile(t.Envelope), t)
}

// LoadOut reads the record of a crew line sent, by its request id.
func (s CrewLineStore) LoadOut(requestID string) (CrewLineOut, error) {
	var t CrewLineOut
	if !validTellID(requestID) {
		return t, errors.New("invalid request id")
	}

	if err := readTell(s.path("out", requestID), &t); err != nil {
		return t, err
	}

	if t.RequestID != requestID {
		return t, errors.New("invalid crew line record")
	}

	return t, nil
}

// SaveOut writes the record of a crew line sent.
func (s CrewLineStore) SaveOut(t CrewLineOut) error {
	if !validTellID(t.RequestID) {
		return errors.New("invalid request id")
	}

	t.Version = 1

	return writeAtomic(filepath.Join(s.Dir, "out"), tellFile(t.RequestID), t)
}

// AllIn are the records of crew lines taken, oldest first; a record that does not read is skipped.
func (s CrewLineStore) AllIn() ([]CrewLineIn, error) {
	var out []CrewLineIn

	err := eachTell(filepath.Join(s.Dir, "in"), func(raw []byte) {
		var t CrewLineIn
		if json.Unmarshal(raw, &t) == nil && mesh.ValidEnvelopeID(t.Envelope) {
			if t.Receipts == nil {
				t.Receipts = map[string]time.Time{}
			}

			out = append(out, t)
		}
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })

	return out, err
}

// AllOut are the records of crew lines sent, oldest first; a record that does not read is skipped.
func (s CrewLineStore) AllOut() ([]CrewLineOut, error) {
	var out []CrewLineOut

	err := eachTell(filepath.Join(s.Dir, "out"), func(raw []byte) {
		var t CrewLineOut
		if json.Unmarshal(raw, &t) == nil && validTellID(t.RequestID) {
			out = append(out, t)
		}
	})
	sort.SliceStable(out, func(i, j int) bool { return out[i].Sent.Before(out[j].Sent) })

	return out, err
}

// RemoveIn drops the record of a crew line taken.
func (s CrewLineStore) RemoveIn(envelope string) error {
	err := os.Remove(s.path("in", envelope))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	return err
}

// CrewTaskKeep is how long the record of a task request whose task was made is kept after the last word from its
// destination, closed or not: its outcome may come long after the 30 days a line is kept, and a task closed there may be
// reopened and closed again with no word in between.
const CrewTaskKeep = 365 * 24 * time.Hour

// last is when the record last changed: sent, or the newest receipt or outcome that came.
func (t CrewLineOut) last() time.Time {
	at := t.Sent

	for _, seen := range t.Seen {
		if seen.After(at) {
			at = seen
		}
	}

	for _, seen := range []time.Time{created(t.Created), rejected(t.Rejected), seenOf(t.Result), seenOf(t.Closure)} {
		if seen.After(at) {
			at = seen
		}
	}

	return at
}

func created(c *Creation) time.Time {
	if c == nil {
		return time.Time{}
	}

	return c.Seen
}

func rejected(r *Rejection) time.Time {
	if r == nil {
		return time.Time{}
	}

	return r.Seen
}

func seenOf(o *OutcomeSeen) time.Time {
	if o == nil {
		return time.Time{}
	}

	return o.Seen
}

// PruneOut drops the records of crew lines sent before now-keep. A task request whose task was made is kept CrewTaskKeep
// past its last word from there, closed or not: its outcomes come to it. A task request's record that goes from out/ is
// kept for good in kept/ (KeepTask): what an outcome that comes later is checked against.
func (s CrewLineStore) PruneOut(now time.Time, keep time.Duration) error {
	all, err := s.AllOut()
	for _, t := range all {
		gone := now.Sub(t.Sent) > keep
		if t.IsTask() && t.Created != nil {
			gone = now.Sub(t.last()) > max(keep, CrewTaskKeep)
		}

		if !gone {
			continue
		}

		// Kept before it goes: a prune cut short between the two keeps it again the next time.
		if t.IsTask() {
			if kerr := s.KeepTask(t); kerr != nil {
				err = errors.Join(err, kerr)

				continue
			}
		}

		if rerr := os.Remove(s.path("out", t.RequestID)); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			err = errors.Join(err, rerr)
		}
	}

	return err
}

// KeepTask writes the record of a task request t as kept/ holds it, past its keep in out/: what it was, between which roles
// of which nodes, the task made for it or its rejection, and the newest revision of each track, without the gists and answers. It is
// never dropped: an outcome of a task reopened years on is checked against it, never against the outcome itself. One brought
// back to out/ by a newer outcome stays here as it was; out/ is read first, and the next prune writes it over.
func (s CrewLineStore) KeepTask(t CrewLineOut) error {
	if !validTellID(t.RequestID) {
		return errors.New("invalid request id")
	}

	t.Version = 1
	t.Stages, t.Seen = nil, nil

	for _, o := range []*OutcomeSeen{t.Result, t.Closure} {
		if o != nil {
			o.Gist, o.Answer = "", ""
		}
	}

	return writeAtomic(filepath.Join(s.Dir, "kept"), tellFile(t.RequestID), t)
}

// LoadKept reads the kept record of a task request, by its request id.
func (s CrewLineStore) LoadKept(requestID string) (CrewLineOut, error) {
	var t CrewLineOut
	if !validTellID(requestID) {
		return t, errors.New("invalid request id")
	}

	if err := readTell(s.path("kept", requestID), &t); err != nil {
		return t, err
	}

	if t.RequestID != requestID || !t.IsTask() {
		return t, errors.New("invalid crew line record")
	}

	return t, nil
}

// Find is the record of a crew line sent that a receipt answers: by the request id it correlates to, else by the
// envelope it names (a receipt for a body that did not read correlates by the envelope).
func (s CrewLineStore) Find(correlation, envelope string) (CrewLineOut, error) {
	if validTellID(correlation) {
		t, err := s.LoadOut(correlation)
		if err == nil && t.Envelope == envelope {
			return t, nil
		}

		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return t, err
		}
	}

	all, err := s.AllOut()
	if err != nil {
		return CrewLineOut{}, err
	}

	for _, t := range all {
		if t.Envelope == envelope {
			return t, nil
		}
	}

	return CrewLineOut{}, ErrUnknownCrewLine
}

// ApplyReceipt records a receipt b (its payload r) that came from the node and crew from: it must name a crew line
// this crew sent, come from the crew it went to, answer it as its roles (when it names them) and correlate to it. A
// delivery stage only adds (a stage seen once keeps its first time; Stage only rises); a rejection is kept once. A
// receipt that does not match is ErrBadCrewReceipt; one for a line not on record, ErrUnknownCrewLine.
func (s CrewLineStore) ApplyReceipt(from string, b mesh.CrewBody, r mesh.Receipt, now time.Time) error {
	if err := r.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrBadCrewReceipt, err)
	}

	t, err := s.Find(b.Correlation, r.Envelope)
	if err != nil {
		return err
	}

	switch {
	case t.To != from:
		return fmt.Errorf("%w: a receipt from %s for a line sent to %s", ErrBadCrewReceipt, from, t.To)
	case b.Correlation != t.RequestID && b.Correlation != t.Envelope:
		return fmt.Errorf("%w: correlation %s is not the line's request %s", ErrBadCrewReceipt, b.Correlation, t.RequestID)
	case (b.FromRole != "" || b.ToRole != "") && (b.FromRole != t.ToRole || b.ToRole != t.FromRole):
		return fmt.Errorf("%w: a receipt from %s to %s for a line from %s to %s", ErrBadCrewReceipt, b.FromRole, b.ToRole,
			t.FromRole, t.ToRole)
	}

	switch {
	case r.Track == mesh.TrackOutcome && r.Stage == "rejected":
		if t.Created != nil {
			return fmt.Errorf("%w: rejected, and its task %s was made already", ErrBadCrewReceipt, t.Created.TaskID)
		}

		if t.Rejected == nil {
			t.Rejected = &Rejection{At: r.At.UTC(), Seen: now.UTC(), Reason: r.Reason}
		}
	case r.Track == mesh.TrackOutcome && !t.IsTask():
		return fmt.Errorf("%w: a line makes no task (%s)", ErrBadCrewReceipt, r.Stage)
	case r.Track == mesh.TrackOutcome:
		switch {
		case t.Rejected != nil:
			return fmt.Errorf("%w: %s made, and the request was rejected already", ErrBadCrewReceipt, r.TaskID)
		case t.Created != nil && t.Created.TaskID != r.TaskID:
			return fmt.Errorf("%w: %s made, and %s was made for it already", ErrBadCrewReceipt, r.TaskID, t.Created.TaskID)
		case t.Created == nil:
			t.Created = &Creation{At: r.At.UTC(), Seen: now.UTC(), TaskID: r.TaskID}
		}
	case t.IsTask():
		return fmt.Errorf("%w: a task request has no delivery stage (%s)", ErrBadCrewReceipt, r.Stage)
	default:
		if t.Stages == nil {
			t.Stages = map[string]time.Time{}
		}

		if t.Seen == nil {
			t.Seen = map[string]time.Time{}
		}

		if _, ok := t.Stages[r.Stage]; !ok {
			t.Stages[r.Stage] = r.At.UTC()
			t.Seen[r.Stage] = now.UTC()
		}

		if CrewLineRank(r.Stage) > CrewLineRank(t.Stage) {
			t.Stage = r.Stage
		}
	}

	return s.SaveOut(t)
}

// ErrBadCrewOutcome is a task outcome that does not match the task request it names.
var ErrBadCrewOutcome = errors.New("task outcome refused")

// ApplyOutcome records the outcome p (body b, sent when its envelope says) of the task made for a task request of this crew,
// from the node and crew from: it must name a task request this crew sent, come from the crew it went to, answer it as its roles
// (from the role asked, to the role that asked) and name the task made for it. An outcome is kept by its track and revision,
// never by the clock: a revision lower than or equal to the one kept (a replay, or one overtaken on the way) changes nothing,
// and newer is false. One that does not match is ErrBadCrewOutcome; one for a request not on record, ErrUnknownCrewLine. An
// outcome for a request whose created receipt has not come yet says its task was made. A request whose record left out/ is
// checked against its kept record (KeepTask), and a newer revision brings it back to out/, where its role is told.
func (s CrewLineStore) ApplyOutcome(from string, b mesh.CrewBody, p mesh.TaskOutcome, sent, now time.Time) (CrewLineOut, bool, error) {
	t, err := s.LoadOut(b.Correlation)
	if errors.Is(err, os.ErrNotExist) {
		t, err = s.LoadKept(b.Correlation)
	}

	switch {
	case errors.Is(err, os.ErrNotExist):
		return t, false, ErrUnknownCrewLine
	case err != nil:
		return t, false, err
	case !t.IsTask():
		return t, false, fmt.Errorf("%w: %s is a line, and a line makes no task", ErrBadCrewOutcome, t.RequestID)
	case t.To != from:
		return t, false, fmt.Errorf("%w: an outcome from %s for a task asked of %s", ErrBadCrewOutcome, from, t.To)
	case b.FromRole != t.ToRole || b.ToRole != t.FromRole:
		return t, false, fmt.Errorf("%w: an outcome from %s to %s for a task asked by %s of %s", ErrBadCrewOutcome, b.FromRole,
			b.ToRole, t.FromRole, t.ToRole)
	case t.Rejected != nil:
		return t, false, fmt.Errorf("%w: %s reported, and the request was rejected", ErrBadCrewOutcome, p.TaskID)
	case t.Created != nil && t.Created.TaskID != p.TaskID:
		return t, false, fmt.Errorf("%w: %s reported, and %s was made for the request", ErrBadCrewOutcome, p.TaskID, t.Created.TaskID)
	}

	track := mesh.OutcomeTrack(p.Event)
	if last := t.Outcome(track); last != nil && p.Revision <= last.Revision {
		return t, false, nil
	}

	if t.Created == nil {
		t.Created = &Creation{At: sent.UTC(), Seen: now.UTC(), TaskID: p.TaskID}
	}

	t.SetOutcome(track, OutcomeSeen{TaskID: p.TaskID, Event: p.Event, Revision: p.Revision, Gist: p.Gist, Answer: p.Answer, At: sent.UTC(),
		Seen: now.UTC()})

	return t, true, s.SaveOut(t)
}
