// Package coord combines point-in-time crew ledgers into dependency, availability
// and delivery reports. A report never changes the crews it describes.
package coord

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

const (
	Format = 1
	// Older readers treat an assigned review as a completed delivery. They
	// cannot confirm a wait or agreement. Stored agreement entries stay v1.
	snapshotFormat = 2
	Fresh          = 2 * time.Minute
	ClockSkew      = 30 * time.Second
)

// Place is always node/crew, including for a local crew.
func Place(value, node string) (string, error) {
	if !strings.Contains(value, "/") {
		value = node + "/" + value
	}
	a, err := mesh.ParseAddress(value)
	if err != nil || a.Crew == "" {
		return "", fmt.Errorf("expected [node/]crew, got %q", value)
	}
	return a.String(), nil
}

// Ref uses strict task and work IDs. A role, person or plain number in --on
// is never inferred to mean a task.
func Ref(place, raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	p, id := place, raw
	if i := strings.LastIndexByte(raw, '/'); i >= 0 {
		node, _, _ := strings.Cut(place, "/")
		var err error
		p, err = Place(raw[:i], node)
		if err != nil {
			return "", false
		}
		id = raw[i+1:]
	} else if strings.HasPrefix(id, "t-") {
		// A lower-case unqualified name can be a role.
		return "", false
	}
	id = strings.ToUpper(id)
	if !task.ValidID(id) && !work.ValidID(id) {
		return "", false
	}
	return p + "/" + id, true
}

func last(ref string) string { _, id := split(ref); return id }

func split(ref string) (string, string) {
	i := strings.LastIndexByte(ref, '/')
	if i < 0 {
		return "", ref
	}
	return ref[:i], ref[i+1:]
}

func sum(v any) string {
	raw, _ := json.Marshal(v)
	d := sha256.Sum256(raw)
	return hex.EncodeToString(d[:])
}

// Item contains no task text, worktree paths, queue contents or result bodies.
type Item struct {
	ID            string   `json:"id"`
	State         string   `json:"state"`
	Role          string   `json:"role,omitempty"`
	Wait          string   `json:"wait,omitempty"`
	WaitRole      string   `json:"wait_role,omitempty"`
	Parents       []string `json:"parents,omitempty"`
	Revision      string   `json:"revision"`
	Identity      string   `json:"identity"`
	PendingReview bool     `json:"pending_review,omitempty"`
	ReviewIssue   string   `json:"review_issue,omitempty"`
}

const (
	reviewPending  = "review pending"
	reviewRejected = "review rejected"
	reviewMissing  = "review unavailable"
)

func (i Item) reviewBlock() string {
	if i.PendingReview {
		return reviewPending
	}
	return i.ReviewIssue
}

// Reviews indexes a single ledger snapshot. Do not mix tasks from different crews.
type Reviews struct {
	byID map[string]*task.Task
}

func ReviewsOf(tasks []task.Task) Reviews {
	index := make(map[string]*task.Task, len(tasks))
	for n := range tasks {
		id := tasks[n].ID
		if _, duplicate := index[id]; duplicate {
			index[id] = nil
			continue
		}
		index[id] = &tasks[n]
	}
	return Reviews{byID: index}
}

// Cleared requires a done task and a passing review whenever one was due.
// A pass alone does not establish that the task's work was delivered.
func (reviews Reviews) Cleared(t task.Task) bool {
	if t.State != task.Done {
		return false
	}
	if t.Closed == nil || t.Closed.Review == nil {
		return true
	}
	block, _ := reviews.status(t.ID, t.Closed.Review)
	return block == ""
}

// A work includes the review as another step. A cross-crew task wait
// names only the author, so follow that specific assignment here.
func (reviews Reviews) status(id string, due *task.ReviewDue) (block, wait string) {
	if due.Task == "" {
		return reviewPending, ""
	}
	r := reviews.byID[due.Task]
	if r == nil {
		return reviewMissing, ""
	}
	v := r.Review
	switch {
	case v == nil || v.Of != id || v.Round != due.Round || v.Head != due.Head || r.ID == id:
		return reviewMissing, ""
	case r.State.Active():
		return reviewPending, r.ID
	case r.State != task.Done || r.Closed == nil || r.Closed.State != task.Done:
		return reviewMissing, ""
	case v.Passes():
		return "", ""
	case v.Verdict != task.VerdictReject:
		return reviewMissing, ""
	case v.Verify != nil && v.Verify.Outcome == "":
		if check := reviews.byID[v.Verify.Task]; check != nil && check.State.Active() && check.Verify != nil && check.Verify.Of == r.ID {
			return reviewPending, check.ID
		}
		return reviewPending, ""
	default:
		return reviewRejected, ""
	}
}

func (i *Item) checkReview(place string, due *task.ReviewDue, reviews Reviews) {
	// Keep review text local. Its revision still invalidates stale receipts.
	if r := reviews.byID[due.Task]; r != nil {
		i.Revision = sum([]any{i.Revision, r.ID, r.Created, r.Role, r.State, r.StateAt, r.Review, r.Closed, r.Result})
	}
	block, wait := reviews.status(i.ID, due)
	if block == reviewPending {
		i.PendingReview = true
	} else {
		i.ReviewIssue = block
	}
	if wait != "" {
		i.Wait = place + "/" + wait
	}
}

func (i Item) active() bool {
	return i.State == "going" || i.State == "open" || i.State == "waiting" || i.PendingReview
}

type Snapshot struct {
	Dispatcher string          `json:"dispatcher,omitempty"`
	Format     int             `json:"format"`
	Place      string          `json:"place"`
	Probe      string          `json:"probe"`
	At         time.Time       `json:"at"`
	Tick       time.Time       `json:"tick,omitzero"`
	Items      map[string]Item `json:"items"`
	Seats      map[string]Seat `json:"seats"`
	Duties     []Duty          `json:"duties,omitempty"`
	Problems   []string        `json:"problems,omitempty"`
	Agreements []Entry         `json:"agreements,omitempty"`
}

func (s *Snapshot) parent(i *Item, raw string) {
	r, err := work.ParseRef(raw)
	if err == nil {
		if ref, ok := Ref(s.Place, r.String()); ok {
			i.Parents = append(i.Parents, ref)
			return
		}
	}
	s.Problems = append(s.Problems, i.ID+" has an invalid parent")
}

func (s *Snapshot) put(i Item) {
	_, dup := s.Items[i.ID]
	valid := task.ValidID(i.ID) && task.State(i.State).Known() || work.ValidID(i.ID) && slices.Contains(work.States, work.State(i.State))
	if dup || !valid {
		s.Problems = append(s.Problems, "invalid or duplicate ledger entry")
		return
	}
	s.Items[i.ID] = i
}

// Ledger records strict prerequisites and the opposite direction of membership
// links. A parent needs its children even when the child names it remotely.
func Ledger(place, probe string, now time.Time, tasks []task.Task, works []work.Work) Snapshot {
	s := Snapshot{Format: snapshotFormat, Place: place, Probe: probe, At: now, Items: map[string]Item{}, Seats: map[string]Seat{}}
	reviews := ReviewsOf(tasks)
	for _, t := range tasks {
		i := Item{ID: t.ID, Role: t.Role, State: string(t.State)}
		// The state transition, handout, closure and result identify the delivery.
		// Edits to display metadata alone do not retire an acceptance.
		var gen int
		if t.Delivery != nil {
			gen = t.Delivery.Gen
		}
		i.Identity = sum([]any{t.ID, t.Created, t.Role, t.Origin, t.RemoteRequest})
		i.Revision = sum([]any{i.Identity, t.State, t.StateAt, gen, t.On, t.Closed, t.Result, t.Reached, t.Criteria})
		if t.State == task.Done && t.Closed != nil && t.Closed.Review != nil {
			i.checkReview(place, t.Closed.Review, reviews)
		}
		if t.State == task.Waiting && t.On != "" {
			if ref, ok := Ref(place, t.On); ok && task.ValidID(last(ref)) {
				i.Wait = ref
			} else {
				i.WaitRole = t.On
			}
		}
		for _, w := range t.Works {
			s.parent(&i, w)
		}
		s.put(i)
	}
	for _, w := range works {
		i := Item{ID: w.ID, State: string(w.State)}
		if w.State.Open() && w.Wait != nil && w.Wait.On == work.OnWork {
			r, err := work.ParseRef(w.Wait.What)
			ref, ok := Ref(place, r.String())
			if err != nil || !ok {
				s.Problems = append(s.Problems, w.ID+" has an invalid wait")
			} else {
				i.Wait = ref
			}
		}
		for _, p := range w.Parents {
			s.parent(&i, p)
		}
		var closeProof any
		if c := w.Closed; c != nil {
			closeProof = []any{c.By, c.At, c.State, c.Receipt, c.Proof, c.Note, c.Yes}
		}
		i.Identity = sum([]any{w.ID, w.Created})
		i.Revision = sum([]any{i.Identity, w.State, w.Wait, w.DoneWhen, w.Delivery, closeProof})
		s.put(i)
	}
	return s
}

// Validate checks an endpoint's response against this read. Never use a peer
// cache or a previous probe to close a cycle or authorize an acceptance.
func (s Snapshot) Validate(place, probe string, now time.Time) error {
	switch {
	case s.Format != snapshotFormat || s.Items == nil || s.Seats == nil:
		return fmt.Errorf("incomplete or unsupported snapshot")
	case s.Place != place || s.Probe != probe || probe == "":
		return fmt.Errorf("snapshot belongs to another crew or request")
	case s.At.Before(now.Add(-Fresh)) || s.At.After(now.Add(ClockSkew)):
		return fmt.Errorf("snapshot stale or clock differs")
	}
	seen := map[string]bool{}
	for name, seat := range s.Seats {
		if seat.Ref != place+"/"+name || seat.Queued < 0 || seat.Unacked < 0 || seat.InFlight < 0 || seat.Failed < 0 {
			return fmt.Errorf("invalid seat in snapshot")
		}
	}
	for _, duty := range s.Duties {
		if duty.Place != place {
			return fmt.Errorf("unrelated duty in snapshot")
		}
	}
	for _, e := range s.Agreements {
		if seen[e.file()] {
			return fmt.Errorf("duplicate agreement in snapshot")
		}
		seen[e.file()] = true
		if err := e.validate(place); err != nil {
			return err
		}
	}
	for id, i := range s.Items {
		valid := task.ValidID(id) && slices.Contains(task.States, task.State(i.State)) || work.ValidID(id) && slices.Contains(work.States, work.State(i.State))
		if !valid || i.ID != id || len(i.Revision) != 64 || len(i.Identity) != 64 {
			return fmt.Errorf("invalid item in snapshot")
		}
		if i.ReviewIssue != "" && (i.PendingReview || i.ReviewIssue != reviewMissing && i.ReviewIssue != reviewRejected) ||
			i.reviewBlock() != "" && (!task.ValidID(id) || i.State != string(task.Done)) {
			return fmt.Errorf("invalid review state in snapshot")
		}
		for _, ref := range append(slices.Clone(i.Parents), i.Wait) {
			if ref == "" {
				continue
			}
			normalized, ok := Ref(place, ref)
			if !ok || normalized != ref || ref == i.Wait && task.ValidID(i.ID) != task.ValidID(last(ref)) || slices.Contains(i.Parents, ref) && !work.ValidID(last(ref)) {
				return fmt.Errorf("invalid reference in snapshot")
			}
		}
	}
	return nil
}
