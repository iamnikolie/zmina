// Package remotereq keeps the requests for tasks that came from another node of the crew (zmina task new to a role placed
// here): one record a request, under remote-requests/ next to the crew file, written before anything is done for it.
//
// The record is what makes a request safe to receive twice and to take up again after a crash. A retry of the same request
// (the same id from the same node, the same payload) finds the record and gets the same answer; the same id with another
// payload is refused. The receive only keeps the record (Enqueue); the task, its worktree and the receipt are made after, by the
// ticker, from the record, one step at a time, each written to the record once it is done, so a step cut short is made again
// and a step done is not.
//
// Enqueue only ever makes a new file and never replaces one, so it runs under the mesh lock while the ticker changes records
// under the state lock; every other write is the ticker's, under the state lock.
package remotereq

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/task"
)

// Version is the record's format; a record of another version is not read (an older zmina never guesses at a newer record).
const Version = 1

// Keep is how long an answered record is kept after its last change: a day past the 30 days a sender retries an envelope and a
// receiver remembers its id, so a retry never finds the record gone and makes the task a second time. A record not yet answered
// is kept until it is.
const Keep = 31 * 24 * time.Hour

// idMax bounds a request id, as a tell's id is bounded.
const idMax = 200

// Step is how far the work for a request has gone. The steps go one way:
//
//	received → reserved → created → worktree → answered
//	received, reserved → rejected → answered
//
// reserved may be written again with another task id, when the id it held was taken by another task.
type Step string

const (
	// Received: the request is kept, nothing is done for it yet.
	Received Step = "received"
	// Reserved: a task id is chosen for it (Record.Task); the task may be written or not.
	Reserved Step = "reserved"
	// Created: the task is in the ledger under Record.Task.
	Created Step = "created"
	// Worktree: the task's worktree is made, or it needs none.
	Worktree Step = "worktree"
	// Rejected: the request is refused for good (Record.Reason); no task is made for it.
	Rejected Step = "rejected"
	// Answered: the receipt went to the sender's outbox (created with the task id, or rejected with the reason). Final.
	Answered Step = "answered"
)

// Steps are every step, in the order the work goes.
var Steps = []Step{Received, Reserved, Created, Worktree, Rejected, Answered}

// Known reports whether s is a step this zmina knows.
func (s Step) Known() bool { return slices.Contains(Steps, s) }

// next are the steps each step may go to.
var next = map[Step][]Step{
	Received: {Reserved, Rejected},
	Reserved: {Reserved, Created, Rejected},
	Created:  {Worktree},
	Worktree: {Answered},
	Rejected: {Answered},
}

// May reports whether a record at s may go to to.
func (s Step) May(to Step) bool { return slices.Contains(next[s], to) }

var (
	// ErrConflict is a request whose id from that node is kept already with another payload or other roles: it is refused, and
	// the record is left as it is.
	ErrConflict = errors.New("remote request: the same id was asked before with another payload")
	// ErrNotFound is no record of that request.
	ErrNotFound = errors.New("remote request: no record")
	// ErrStale is a change made from a record that is not the one on disk any more.
	ErrStale = errors.New("remote request: the record changed since it was read")
)

// Request is what the receive keeps of a request for a task: its id, who asked (the node and crew of the signed envelope, the
// role of the body), the role here it is for, and the payload as it came, byte for byte.
type Request struct {
	ID   string
	From task.RemoteFrom
	To   string
	// Envelope is the id of the signed envelope the request came in: the receipt names it. Optional: a retry of the same
	// request comes in the same envelope.
	Envelope string
	Payload  []byte
}

// Record is the file kept of one request.
type Record struct {
	V    int             `json:"v"`
	ID   string          `json:"id"`
	From task.RemoteFrom `json:"from"`
	To   string          `json:"to"`
	// Envelope is the id of the envelope the request came in (Request.Envelope), the one its receipt answers.
	Envelope string `json:"envelope,omitempty"`
	// Payload is the request's payload as it came (base64 in the file: kept byte for byte, never re-encoded), PayloadSHA256
	// its SHA-256, hex.
	Payload       []byte `json:"payload"`
	PayloadSHA256 string `json:"payload_sha256"`
	Step          Step   `json:"step"`
	// Task is the id reserved for the request's task, from Reserved on; empty for a request rejected before one was.
	Task string `json:"task,omitempty"`
	// Reason is why the request was refused, set with Rejected.
	Reason string `json:"reason,omitempty"`
	// Result and Closure are the last outcome of each track told back to the sender, once the request is answered: the
	// revision, what it reports and whether it is in the outbox yet. Absent until the task has one; optional, so a record
	// written before outcomes went back reads as one with none sent.
	Result   *Outcome  `json:"result,omitempty"`
	Closure  *Outcome  `json:"closure,omitempty"`
	Received time.Time `json:"received"`
	Updated  time.Time `json:"updated"`
}

// Outcome is one revision of a track of what became of the request's task, fixed before it is queued so a copy queued
// again after a crash says the same: its event (result-ready; done, parked or dropped), its revision on the track, what
// it reports (Of: the result's revision, or the closure's state and time), its gist, its answer (a closure of a request that
// waits on it: the task's result, or the note it was closed with) and whether it is in the outbox.
type Outcome struct {
	Event    string    `json:"event"`
	Revision int       `json:"revision"`
	Of       string    `json:"of"`
	Gist     string    `json:"gist,omitempty"`
	Answer   string    `json:"answer,omitempty"`
	At       time.Time `json:"at"`
	Queued   bool      `json:"queued,omitempty"`
}

// Track is the record's last outcome on track (mesh.OutcomeResult or mesh.OutcomeClosure), nil when none.
func (r Record) Track(track string) *Outcome {
	if track == "result" {
		return r.Result
	}

	return r.Closure
}

// Ref is what the request's task keeps of it (task.Task.RemoteRequest).
func (r Record) Ref() *task.RemoteRequest {
	return &task.RemoteRequest{ID: r.ID, From: r.From, PayloadSHA256: r.PayloadSHA256}
}

// Final reports whether nothing more is done for the record.
func (r Record) Final() bool { return r.Step == Answered }

// Sum is the SHA-256 of a payload, hex: what a record and its task keep, and what a retry is compared by.
func Sum(payload []byte) string {
	h := sha256.Sum256(payload)

	return hex.EncodeToString(h[:])
}

// key names the record of a request: the sender's node and crew and the request's id, hashed, so no id is ever a path.
func key(from task.RemoteFrom, id string) string {
	h := sha256.Sum256([]byte(from.Node + "\x00" + from.Crew + "\x00" + id))

	return hex.EncodeToString(h[:20])
}

var fileRe = regexp.MustCompile(`^[0-9a-f]{40}\.json$`)

// check is what every request and every record read must be: an id, a sender and a role here, each a plain word, and a payload.
func (q Request) check() error {
	switch {
	case q.ID == "" || len(q.ID) > idMax || !plain(q.ID):
		return fmt.Errorf("remote request: bad id %q", q.ID)
	case !word(q.From.Node) || !word(q.From.Crew) || !word(q.From.Role):
		return fmt.Errorf("remote request %s: bad sender %q", q.ID, q.From.String())
	case !word(q.To):
		return fmt.Errorf("remote request %s: bad role %q", q.ID, q.To)
	case len(q.Envelope) > idMax || !plain(q.Envelope) || strings.ContainsAny(q.Envelope, `/\ `):
		return fmt.Errorf("remote request %s: bad envelope %q", q.ID, q.Envelope)
	case len(q.Payload) == 0:
		return fmt.Errorf("remote request %s: no payload", q.ID)
	}

	return nil
}

// plain is a string with no control character and no space at its ends.
func plain(s string) bool {
	return !strings.ContainsFunc(s, unicode.IsControl) && strings.TrimSpace(s) == s
}

// word is a node, crew or role name: plain, not empty, no slash.
func word(s string) bool {
	return s != "" && len(s) <= idMax && plain(s) && !strings.ContainsAny(s, `/\ `)
}

// Store keeps the records of one crew.
type Store struct {
	Dir string
}

func (s *Store) path(from task.RemoteFrom, id string) string {
	return filepath.Join(s.Dir, key(from, id)+".json")
}

// Enqueue keeps a request that came: a new one is written whole as Received before anything is done for it, and is true; one
// kept already is returned as it is (the same request again: the caller takes it up where it is, or answers what it answered),
// and is false. The same id from the same node with another payload, or for other roles, is ErrConflict, with the record kept
// returned. It never replaces a file.
func (s *Store) Enqueue(q Request, now time.Time) (Record, bool, error) {
	if err := q.check(); err != nil {
		return Record{}, false, err
	}

	r := Record{V: Version, ID: q.ID, From: q.From, To: q.To, Envelope: q.Envelope, Payload: q.Payload, PayloadSHA256: Sum(q.Payload), Step: Received,
		Received: now, Updated: now}

	for range 2 {
		had, err := s.Get(q.From, q.ID)

		switch {
		case err == nil:
			if had.PayloadSHA256 != r.PayloadSHA256 || had.From.Role != q.From.Role || had.To != q.To {
				return had, false, fmt.Errorf("%w (%s from %s)", ErrConflict, q.ID, q.From.String())
			}

			return had, false, nil
		case !errors.Is(err, ErrNotFound):
			return Record{}, false, err
		}

		err = s.write(r, true)
		if err == nil {
			return r, true, nil
		}

		// Another receive of the same request wrote it first: it is read as kept.
		if !errors.Is(err, os.ErrExist) {
			return Record{}, false, err
		}
	}

	return Record{}, false, fmt.Errorf("remote request %s: the record is written and gone again", q.ID)
}

// Get reads the record of a request; ErrNotFound when there is none.
func (s *Store) Get(from task.RemoteFrom, id string) (Record, error) {
	r, err := read(s.path(from, id))
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, fmt.Errorf("%w: %s from %s", ErrNotFound, id, from.String())
	}

	return r, err
}

// read reads one record and checks it is one: its version, its name, its step, the sum of its payload.
func read(path string) (Record, error) {
	var r Record

	raw, err := os.ReadFile(path)
	if err != nil {
		return r, err
	}

	name := filepath.Base(path)

	if err := json.Unmarshal(raw, &r); err != nil {
		return r, fmt.Errorf("remote request %s: %w", name, err)
	}

	q := Request{ID: r.ID, From: r.From, To: r.To, Envelope: r.Envelope, Payload: r.Payload}

	switch {
	case r.V != Version:
		return r, fmt.Errorf("remote request %s: version %d, this zmina reads %d", name, r.V, Version)
	case q.check() != nil:
		return r, fmt.Errorf("remote request %s: %w", name, q.check())
	case key(r.From, r.ID)+".json" != name:
		return r, fmt.Errorf("remote request %s: the file says it is %s from %s", name, r.ID, r.From.String())
	case !r.Step.Known():
		return r, fmt.Errorf("remote request %s: step %q is not one this zmina knows", name, r.Step)
	case Sum(r.Payload) != r.PayloadSHA256:
		return r, fmt.Errorf("remote request %s: the payload does not match its sum", name)
	}

	return r, nil
}

func (s *Store) write(r Record, fresh bool) error {
	if err := fsx.MkdirAll(s.Dir, 0o700); err != nil {
		return fmt.Errorf("remote request: %w", err)
	}

	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}

	path := s.path(r.From, r.ID)

	if fresh {
		return fsx.CreateFile(path, raw, 0o600)
	}

	return fsx.WriteFile(path, raw, 0o600)
}

// current reads the record on disk and checks it is still r as the caller read it: the same step, reservation, reason and request.
// A record that moved on since is ErrStale, returned with the record as it is now; nothing is done from a stale copy.
func (s *Store) current(r Record) (Record, error) {
	had, err := s.Get(r.From, r.ID)
	if err != nil {
		return r, err
	}

	if had.Step != r.Step || had.Task != r.Task || had.Reason != r.Reason || had.PayloadSHA256 != r.PayloadSHA256 || had.To != r.To ||
		had.From != r.From || !sameOutcome(had.Result, r.Result) || !sameOutcome(had.Closure, r.Closure) {
		return had, fmt.Errorf("%w: %s is at %s %s, not %s %s", ErrStale, r.ID, had.Step, had.Task, r.Step, r.Task)
	}

	return had, nil
}

// sameOutcome reports two outcomes that are one: both none, or the same revision in the same place.
func sameOutcome(a, b *Outcome) bool {
	if a == nil || b == nil {
		return a == b
	}

	return *a == *b
}

// Report writes o as the next outcome on track (result or closure) of an answered record, before it is queued: its revision
// is one past the last on that track, and the last is in the outbox already. The record on disk must still be r, or it is
// ErrStale and nothing is written.
func (s *Store) Report(r Record, track string, o Outcome, now time.Time) (Record, error) {
	last := r.Track(track)

	switch {
	case !r.Final() || r.Task == "" || r.Reason != "":
		return r, fmt.Errorf("remote request %s: %s, no task to report on", r.ID, r.Step)
	case track != "result" && track != "closure":
		return r, fmt.Errorf("remote request %s: no outcome track %q", r.ID, track)
	case last != nil && !last.Queued:
		return r, fmt.Errorf("remote request %s: its %s revision %d is not queued yet", r.ID, track, last.Revision)
	case last == nil && o.Revision != 1, last != nil && o.Revision != last.Revision+1:
		return r, fmt.Errorf("remote request %s: %s revision %d does not follow the last", r.ID, track, o.Revision)
	}

	o.Queued = false

	return s.change(r, now, func(out *Record) {
		if track == "result" {
			out.Result = &o
		} else {
			out.Closure = &o
		}
	})
}

// Queued marks the last outcome on track as in the outbox.
func (s *Store) Queued(r Record, track string, now time.Time) (Record, error) {
	if r.Track(track) == nil {
		return r, fmt.Errorf("remote request %s: no %s outcome to mark", r.ID, track)
	}

	return s.change(r, now, func(out *Record) {
		o := *out.Track(track)
		o.Queued = true

		if track == "result" {
			out.Result = &o
		} else {
			out.Closure = &o
		}
	})
}

// change writes r changed by fill at its step, from the record it was read as (current).
func (s *Store) change(r Record, now time.Time, fill func(*Record)) (Record, error) {
	had, err := s.current(r)
	if err != nil {
		return had, err
	}

	out := had
	out.Updated = now
	fill(&out)

	if err := s.write(out, false); err != nil {
		return had, err
	}

	return out, nil
}

// advance writes r at the step to, from the record it was read as: the one on disk must still be at r's step with r's task, or
// it is ErrStale and nothing is written. fill changes the record before it is written.
func (s *Store) advance(r Record, to Step, now time.Time, fill func(*Record)) (Record, error) {
	if !r.Step.May(to) {
		return r, fmt.Errorf("remote request %s: %s does not go to %s", r.ID, r.Step, to)
	}

	had, err := s.current(r)
	if err != nil {
		return had, err
	}

	out := had
	out.Step, out.Updated = to, now

	if fill != nil {
		fill(&out)
	}

	if err := s.write(out, false); err != nil {
		return had, err
	}

	return out, nil
}

// Advance moves the record one step on: Worktree after Created, Answered after Worktree or Rejected. Reserved and Created are
// Reserve's and Make's, Rejected Reject's.
func (s *Store) Advance(r Record, to Step, now time.Time) (Record, error) {
	switch to {
	case Worktree, Answered:
		return s.advance(r, to, now, nil)
	default:
		return r, fmt.Errorf("remote request %s: %s is not reached by Advance", r.ID, to)
	}
}

// Reject refuses the request for good with a reason, before its task is made.
func (s *Store) Reject(r Record, reason string, now time.Time) (Record, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return r, fmt.Errorf("remote request %s: a rejection says why", r.ID)
	}

	return s.advance(r, Rejected, now, func(out *Record) { out.Reason = reason })
}

// Reserve chooses the request's task id, above every task file in the ledger, and writes it to the record before the task is
// made. The caller holds the state lock, so no other task takes the id before Make writes it; one that does after a crash
// makes Make reserve again.
func (s *Store) Reserve(r Record, tasks *task.Store, now time.Time) (Record, error) {
	n, err := tasks.Highest()
	if err != nil {
		return r, err
	}

	id := fmt.Sprintf("T-%d", n+1)

	return s.advance(r, Reserved, now, func(out *Record) { out.Task = id })
}

// ours reports whether t is the task made for r.
func ours(t task.Task, r Record) bool {
	return t.RemoteRequest != nil && t.RemoteRequest.ID == r.ID && t.RemoteRequest.From == r.From
}

// Make writes the request's task under the id the record reserved, with the request's reference on it, and moves the record to
// Created: t is the task as the caller builds it from the payload (its id and reference are set here). A record that is at
// Created or later gives the task as it is in the ledger. When the reserved id holds the task already (a Make cut short after
// the task was written), it is taken as made; when it holds another task (one made in between after a crash), a new id is
// reserved and the task is made there. The caller holds the state lock.
func (s *Store) Make(r Record, tasks *task.Store, t task.Task, now time.Time) (Record, task.Task, error) {
	// The record on disk decides, before anything is written: a copy read before a rejection or a new reservation makes no task.
	if _, err := s.current(r); err != nil {
		return r, task.Task{}, err
	}

	switch r.Step {
	case Received:
		var err error
		if r, err = s.Reserve(r, tasks, now); err != nil {
			return r, task.Task{}, err
		}
	case Reserved:
	case Created, Worktree, Answered:
		if r.Task == "" {
			return r, task.Task{}, fmt.Errorf("remote request %s: %s and no task", r.ID, r.Step)
		}

		got, err := tasks.Get(r.Task)
		if err != nil {
			return r, got, err
		}

		if !ours(got, r) {
			return r, got, fmt.Errorf("remote request %s: %s is not its task", r.ID, r.Task)
		}

		return r, got, nil
	default:
		return r, task.Task{}, fmt.Errorf("remote request %s: %s makes no task", r.ID, r.Step)
	}

	// Each turn either makes the task or finds the id taken by another task and reserves the next: a ledger that grows under it
	// without end is not one this runs in, so the turns are bounded.
	for range 8 {
		t.ID, t.RemoteRequest = r.Task, r.Ref()

		made, err := tasks.AddAt(t, now)

		switch {
		case err == nil:
		case errors.Is(err, task.ErrExists):
			got, gerr := tasks.Get(r.Task)
			if gerr != nil {
				// A file that does not read may be this task, damaged: making another would make it twice.
				return r, task.Task{}, fmt.Errorf("remote request %s: %s is taken and does not read: %w", r.ID, r.Task, gerr)
			}

			if !ours(got, r) {
				if r, err = s.Reserve(r, tasks, now); err != nil {
					return r, task.Task{}, err
				}

				continue
			}

			made = got
		default:
			return r, task.Task{}, err
		}

		r, err = s.advance(r, Created, now, nil)

		return r, made, err
	}

	return r, task.Task{}, fmt.Errorf("remote request %s: every id it reserved was taken", r.ID)
}

// Scan reads every record, oldest received first, and names (by file name, with why) each file that does not read.
func (s *Store) Scan() (records []Record, unreadable map[string]string, err error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}

	if err != nil {
		return nil, nil, fmt.Errorf("remote request: %w", err)
	}

	for _, e := range entries {
		if !fileRe.MatchString(e.Name()) {
			continue
		}

		r, err := read(filepath.Join(s.Dir, e.Name()))
		if err != nil {
			if unreadable == nil {
				unreadable = map[string]string{}
			}

			unreadable[e.Name()] = err.Error()

			continue
		}

		records = append(records, r)
	}

	sort.SliceStable(records, func(i, j int) bool {
		if !records[i].Received.Equal(records[j].Received) {
			return records[i].Received.Before(records[j].Received)
		}

		return key(records[i].From, records[i].ID) < key(records[j].From, records[j].ID)
	})

	return records, unreadable, nil
}

// Pending are the records not yet answered, oldest received first: the ticker's work.
func (s *Store) Pending() (pending []Record, unreadable map[string]string, err error) {
	all, unreadable, err := s.Scan()

	for _, r := range all {
		if !r.Final() {
			pending = append(pending, r)
		}
	}

	return pending, unreadable, err
}

// Prune removes the answered records last changed more than Keep before now, and says how many. A record not answered, a
// file that does not read, and a record held (a task still to report on; nil holds none) stay.
func (s *Store) Prune(now time.Time, held func(Record) bool) (int, error) {
	all, _, err := s.Scan()
	if err != nil {
		return 0, err
	}

	n := 0

	for _, r := range all {
		if !r.Final() || now.Sub(r.Updated) <= Keep || (held != nil && held(r)) {
			continue
		}

		if err := os.Remove(s.path(r.From, r.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return n, fmt.Errorf("remote request: %w", err)
		}

		n++
	}

	return n, nil
}
