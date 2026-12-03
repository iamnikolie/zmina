package remotereq

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/task"
)

var (
	t0   = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	dev  = task.RemoteFrom{Node: "alpha", Crew: "acme", Role: "dev"}
	body = []byte(`{"asked":"look at the form","title":"Form"}`)
)

func request() Request {
	return Request{ID: "alpha-20261203T100000-0123abcd", From: dev, To: "analyst", Payload: body}
}

// with is the request with one change.
func with(change func(*Request)) Request {
	q := request()
	change(&q)

	return q
}

func stores(t *testing.T) (*Store, *task.Store) {
	t.Helper()

	dir := t.TempDir()

	return &Store{Dir: filepath.Join(dir, "remote-requests")}, &task.Store{Dir: filepath.Join(dir, "tasks")}
}

// work is what the ticker does for a request, as far as this package goes: keep it, then make its task.
func work(rs *Store, ts *task.Store, q Request, now time.Time) (Record, task.Task, error) {
	r, _, err := rs.Enqueue(q, now)
	if err != nil {
		return r, task.Task{}, err
	}

	return rs.Make(r, ts, task.Task{Role: q.To, Asked: "look at the form"}, now)
}

func TestEnqueueKeepsANewRequestAndTheSameOneAgainIsTheSameRecord(t *testing.T) {
	rs, _ := stores(t)

	r, fresh, err := rs.Enqueue(request(), t0)
	require.NoError(t, err)
	assert.True(t, fresh)
	assert.Equal(t, Received, r.Step)
	assert.Equal(t, Sum(body), r.PayloadSHA256)
	assert.Equal(t, body, r.Payload)

	again, fresh, err := rs.Enqueue(request(), t0.Add(time.Hour))
	require.NoError(t, err)
	assert.False(t, fresh, "a retry is not a new request")
	assert.Equal(t, r, again, "the record as it was kept, its times included")
}

func TestTheSameIDWithAnotherPayloadOrOtherRolesIsRefusedAndTheRecordStays(t *testing.T) {
	rs, _ := stores(t)

	kept, _, err := rs.Enqueue(request(), t0)
	require.NoError(t, err)

	for name, q := range map[string]Request{
		"payload":   with(func(q *Request) { q.Payload = []byte(`{"asked":"drop the table"}`) }),
		"to":        with(func(q *Request) { q.To = "dev" }),
		"from role": with(func(q *Request) { q.From.Role = "ops" }),
	} {
		got, fresh, err := rs.Enqueue(q, t0.Add(time.Minute))
		require.ErrorIs(t, err, ErrConflict, name)
		assert.False(t, fresh, name)
		assert.Equal(t, kept, got, "%s: the kept record is what the refusal is told against", name)
	}

	still, err := rs.Get(dev, request().ID)
	require.NoError(t, err)
	assert.Equal(t, kept, still)
}

// The same id from another node, or another crew, is another request: the id is the sender's.
func TestTheSameIDFromAnotherSenderIsAnotherRecord(t *testing.T) {
	rs, _ := stores(t)

	_, _, err := rs.Enqueue(request(), t0)
	require.NoError(t, err)

	for _, from := range []task.RemoteFrom{{Node: "gamma", Crew: "acme", Role: "dev"}, {Node: "alpha", Crew: "other", Role: "dev"}} {
		q := request()
		q.From, q.Payload = from, []byte(`{"asked":"something else"}`)

		_, fresh, err := rs.Enqueue(q, t0)
		require.NoError(t, err)
		assert.True(t, fresh, from.String())
	}
}

func TestEnqueueRefusesWhatIsNoRequest(t *testing.T) {
	rs, _ := stores(t)

	for name, mod := range map[string]func(*Request){
		"no id":          func(q *Request) { q.ID = "" },
		"control in id":  func(q *Request) { q.ID = "a\x1bb" },
		"slash in node":  func(q *Request) { q.From.Node = "../x" },
		"no crew":        func(q *Request) { q.From.Crew = "" },
		"space in role":  func(q *Request) { q.To = "an alyst" },
		"no payload":     func(q *Request) { q.Payload = nil },
		"id over bounds": func(q *Request) { q.ID = strings.Repeat("a", idMax+1) },
	} {
		q := request()
		mod(&q)

		_, _, err := rs.Enqueue(q, t0)
		require.Error(t, err, name)
	}

	entries, _ := os.ReadDir(rs.Dir)
	assert.Empty(t, entries, "nothing is written for what is refused")
}

// The id is hashed into the file's name: an id that looks like a path names no file outside the store.
func TestAnIDIsNeverAPath(t *testing.T) {
	rs, _ := stores(t)

	q := request()
	q.ID = "..\\..\\tasks\\T-1"

	_, _, err := rs.Enqueue(q, t0)
	require.NoError(t, err)

	entries, err := os.ReadDir(rs.Dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Regexp(t, `^[0-9a-f]{40}\.json$`, entries[0].Name())
}

func TestMakeWritesTheTaskUnderTheReservedIDWithTheReference(t *testing.T) {
	rs, ts := stores(t)

	_, err := ts.Add(task.Task{Role: "dev", Asked: "a local one"}, t0)
	require.NoError(t, err)

	r, made, err := work(rs, ts, request(), t0)
	require.NoError(t, err)
	assert.Equal(t, Created, r.Step)
	assert.Equal(t, "T-2", r.Task)
	assert.Equal(t, "T-2", made.ID)
	assert.Equal(t, "analyst", made.Role)
	require.NotNil(t, made.RemoteRequest)
	assert.Equal(t, task.RemoteRequest{ID: request().ID, From: dev, PayloadSHA256: Sum(body)}, *made.RemoteRequest)
	assert.Empty(t, made.Origin, "origin is a move's, not a request's")

	got, err := ts.Get("T-2")
	require.NoError(t, err)
	assert.Equal(t, made, got)

	// The same request again: the same record, the same task, no second one.
	again, fresh, err := rs.Enqueue(request(), t0.Add(time.Hour))
	require.NoError(t, err)
	assert.False(t, fresh)
	assert.Equal(t, r, again)

	r2, made2, err := rs.Make(again, ts, task.Task{Role: "analyst", Asked: "other words"}, t0.Add(time.Hour))
	require.NoError(t, err)
	assert.Equal(t, r, r2)
	assert.Equal(t, made, made2)

	n, err := ts.Highest()
	require.NoError(t, err)
	assert.Equal(t, 2, n)
}

// A crash at each write of the work — the record kept, the id reserved, the task written, the record at created — and the work
// done again from what is on disk: one task, under one id, with the reference, and the record at created. A crash is a write
// that never took its name (the staged file is gone before it does), and the run stops there.
func TestACrashAtEachWriteIsTakenUpAndMakesTheTaskOnce(t *testing.T) {
	const writes = 4

	t.Cleanup(func() { fsx.BeforeCommit = nil })

	for crash := 1; crash <= writes; crash++ {
		rs, ts := stores(t)

		n := 0
		fsx.BeforeCommit = func(tmp, _ string) {
			n++
			if n == crash {
				_ = os.Remove(tmp)
			}
		}

		_, _, err := work(rs, ts, request(), t0)
		require.Error(t, err, "crash at write %d", crash)

		fsx.BeforeCommit = nil

		r, made, err := work(rs, ts, request(), t0.Add(time.Minute))
		require.NoError(t, err, "crash at write %d", crash)
		assert.Equal(t, Created, r.Step, "crash at write %d", crash)
		assert.Equal(t, "T-1", r.Task, "crash at write %d", crash)
		assert.Equal(t, "T-1", made.ID, "crash at write %d", crash)

		all, err := ts.All()
		require.NoError(t, err)
		require.Len(t, all, 1, "crash at write %d: one task", crash)
		require.NotNil(t, all[0].RemoteRequest)
		assert.Equal(t, request().ID, all[0].RemoteRequest.ID)

		left, _ := filepath.Glob(filepath.Join(rs.Dir, ".*.tmp"))
		assert.Empty(t, left, "crash at write %d: no staged file left", crash)
	}
}

// A crash after the id was reserved, and a local task made in between under that id: the request takes the next id, the local
// task is left as it is.
func TestATakenReservedIDIsReservedAgain(t *testing.T) {
	rs, ts := stores(t)

	r, _, err := rs.Enqueue(request(), t0)
	require.NoError(t, err)

	r, err = rs.Reserve(r, ts, t0)
	require.NoError(t, err)
	assert.Equal(t, "T-1", r.Task)

	local, err := ts.Add(task.Task{Role: "dev", Asked: "a local one"}, t0)
	require.NoError(t, err)
	assert.Equal(t, "T-1", local.ID)

	r, made, err := rs.Make(r, ts, task.Task{Role: "analyst", Asked: "look at the form"}, t0)
	require.NoError(t, err)
	assert.Equal(t, "T-2", r.Task)
	assert.Equal(t, "T-2", made.ID)

	kept, err := ts.Get("T-1")
	require.NoError(t, err)
	assert.Nil(t, kept.RemoteRequest)
	assert.Equal(t, "a local one", kept.Asked)
}

// A reserved id whose file does not read may be the request's own task, damaged: no second task is made, the error says why.
func TestADamagedFileAtTheReservedIDStopsTheWork(t *testing.T) {
	rs, ts := stores(t)

	r, _, err := rs.Enqueue(request(), t0)
	require.NoError(t, err)

	r, err = rs.Reserve(r, ts, t0)
	require.NoError(t, err)

	require.NoError(t, os.MkdirAll(ts.Dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(ts.Dir, "T-1.json"), []byte("{not json"), 0o600))

	_, _, err = rs.Make(r, ts, task.Task{Role: "analyst", Asked: "x"}, t0)
	require.ErrorContains(t, err, "does not read")

	n, err := ts.Highest()
	require.NoError(t, err)
	assert.Equal(t, 1, n, "no task was made past it")
}

func TestStepsGoOneWay(t *testing.T) {
	rs, ts := stores(t)

	r, _, err := rs.Enqueue(request(), t0)
	require.NoError(t, err)

	_, err = rs.Advance(r, Answered, t0)
	require.Error(t, err, "received does not go to answered")

	_, err = rs.Advance(r, Created, t0)
	require.Error(t, err, "created is Make's")

	r, _, err = rs.Make(r, ts, task.Task{Role: "analyst", Asked: "x"}, t0)
	require.NoError(t, err)

	_, err = rs.Reject(r, "too late", t0)
	require.Error(t, err, "a request whose task is made is not rejected")

	r, err = rs.Advance(r, Worktree, t0)
	require.NoError(t, err)

	r, err = rs.Advance(r, Answered, t0)
	require.NoError(t, err)
	assert.True(t, r.Final())

	_, err = rs.Advance(r, Worktree, t0)
	require.Error(t, err, "answered is final")
}

func TestRejectKeepsTheReasonForTheSameAnswer(t *testing.T) {
	rs, ts := stores(t)

	r, _, err := rs.Enqueue(request(), t0)
	require.NoError(t, err)

	_, err = rs.Reject(r, " ", t0)
	require.Error(t, err, "a rejection says why")

	r, err = rs.Reject(r, "analyst is not placed on beta", t0)
	require.NoError(t, err)

	r, err = rs.Advance(r, Answered, t0)
	require.NoError(t, err)

	again, fresh, err := rs.Enqueue(request(), t0.Add(time.Hour))
	require.NoError(t, err)
	assert.False(t, fresh)
	assert.Equal(t, r, again)
	assert.Equal(t, Answered, again.Step)
	assert.Equal(t, "analyst is not placed on beta", again.Reason, "the retry is answered with the same reason")
	assert.Empty(t, again.Task)

	_, _, err = rs.Make(again, ts, task.Task{Role: "analyst", Asked: "x"}, t0)
	require.Error(t, err, "a rejected request makes no task")
}

// A change made from a record that is not the one on disk any more writes nothing.
func TestAStaleRecordIsNotWrittenOver(t *testing.T) {
	rs, ts := stores(t)

	r, _, err := rs.Enqueue(request(), t0)
	require.NoError(t, err)

	_, err = rs.Reserve(r, ts, t0)
	require.NoError(t, err)

	_, err = rs.Reject(r, "late", t0)
	require.ErrorIs(t, err, ErrStale)

	got, err := rs.Get(dev, r.ID)
	require.NoError(t, err)
	assert.Equal(t, Reserved, got.Step)
	assert.Empty(t, got.Reason)
}

func TestPendingAndPrune(t *testing.T) {
	rs, ts := stores(t)

	a, _, err := work(rs, ts, request(), t0)
	require.NoError(t, err)

	a, err = rs.Advance(a, Worktree, t0)
	require.NoError(t, err)

	_, err = rs.Advance(a, Answered, t0)
	require.NoError(t, err)

	q := request()
	q.ID = "alpha-later"

	b, _, err := rs.Enqueue(q, t0.Add(time.Minute))
	require.NoError(t, err)

	pending, bad, err := rs.Pending()
	require.NoError(t, err)
	assert.Empty(t, bad)
	require.Len(t, pending, 1)
	assert.Equal(t, b.ID, pending[0].ID)

	// Within Keep the answered record stays; past it, it goes. The one not answered stays however old it is.
	n, err := rs.Prune(t0.Add(Keep), nil)
	require.NoError(t, err)
	assert.Zero(t, n)

	n, err = rs.Prune(t0.Add(Keep+2*time.Minute), nil)
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	_, err = rs.Get(dev, request().ID)
	require.ErrorIs(t, err, ErrNotFound)

	_, err = rs.Get(dev, q.ID)
	require.NoError(t, err)
}

// An answered record keeps the last outcome of each track told back: a revision is written before it is queued, follows the
// last, and the next waits until the last is in the outbox. A record still held is not pruned however old.
func TestOutcomesAreWrittenBeforeTheyAreQueued(t *testing.T) {
	rs, ts := stores(t)

	r, _, err := work(rs, ts, request(), t0)
	require.NoError(t, err)

	_, err = rs.Report(r, "closure", Outcome{Event: "done", Revision: 1, Of: "done@1"}, t0)
	require.Error(t, err, "no outcome before the request is answered")

	r, err = rs.Advance(r, Worktree, t0)
	require.NoError(t, err)
	r, err = rs.Advance(r, Answered, t0)
	require.NoError(t, err)

	_, err = rs.Report(r, "closure", Outcome{Event: "done", Revision: 2, Of: "done@1"}, t0)
	require.Error(t, err, "the first revision is 1")

	r, err = rs.Report(r, "closure", Outcome{Event: "parked", Revision: 1, Of: "parked@1", Gist: "later", Queued: true}, t0)
	require.NoError(t, err)
	assert.False(t, r.Closure.Queued, "written before it is queued, whatever the caller said")
	assert.Nil(t, r.Result)

	_, err = rs.Report(r, "closure", Outcome{Event: "done", Revision: 2, Of: "done@2"}, t0)
	require.Error(t, err, "the next waits until the last is queued")

	r, err = rs.Queued(r, "closure", t0)
	require.NoError(t, err)

	got, err := rs.Get(dev, r.ID)
	require.NoError(t, err)
	assert.Equal(t, Outcome{Event: "parked", Revision: 1, Of: "parked@1", Gist: "later", At: time.Time{}, Queued: true}, *got.Closure)

	// A copy read before the change is stale.
	_, err = rs.Report(got, "closure", Outcome{Event: "done", Revision: 2, Of: "done@2"}, t0)
	require.NoError(t, err)

	_, err = rs.Queued(got, "closure", t0)
	require.ErrorIs(t, err, ErrStale)

	// Held: kept past Keep; not held: pruned.
	n, err := rs.Prune(t0.Add(2*Keep), func(Record) bool { return true })
	require.NoError(t, err)
	assert.Zero(t, n)

	n, err = rs.Prune(t0.Add(2*Keep), func(Record) bool { return false })
	require.NoError(t, err)
	assert.Equal(t, 1, n)
}

// What is not a record this zmina reads is named, never guessed at: another version, a damaged file, a file whose name is not
// its request's, a step it does not know, a payload that is not its sum.
func TestScanNamesWhatDoesNotRead(t *testing.T) {
	rs, _ := stores(t)

	r, _, err := rs.Enqueue(request(), t0)
	require.NoError(t, err)

	path := rs.path(r.From, r.ID)
	good, err := os.ReadFile(path)
	require.NoError(t, err)

	for name, mod := range map[string]func(map[string]any){
		"version": func(m map[string]any) { m["v"] = 2 },
		"step":    func(m map[string]any) { m["step"] = "teleported" },
		"sum":     func(m map[string]any) { m["payload_sha256"] = Sum([]byte("x")) },
		"name":    func(m map[string]any) { m["id"] = "another" },
	} {
		var m map[string]any
		require.NoError(t, json.Unmarshal(good, &m))
		mod(m)

		raw, err := json.Marshal(m)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, raw, 0o600))

		all, bad, err := rs.Scan()
		require.NoError(t, err)
		assert.Empty(t, all, name)
		assert.Contains(t, bad, filepath.Base(path), name)

		_, _, err = rs.Enqueue(request(), t0)
		require.Error(t, err, "%s: a record that does not read is not written over", name)
		assert.False(t, errors.Is(err, ErrNotFound), name)
	}
}

// Make from a copy of a reserved record that is stale (the request was rejected since, or reserved anew) writes no task: the record
// on disk is checked before the ledger is touched.
func TestMakeFromAStaleRecordWritesNoTask(t *testing.T) {
	for name, change := range map[string]func(*Store, *task.Store, Record) error{
		"rejected since": func(rs *Store, _ *task.Store, r Record) error {
			_, err := rs.Reject(r, "no longer allowed", t0)

			return err
		},
		"reserved anew": func(rs *Store, ts *task.Store, r Record) error {
			_, err := ts.AddAt(task.Task{ID: r.Task, Role: "dev", Asked: "a local one"}, t0)
			if err != nil {
				return err
			}

			_, err = rs.Reserve(r, ts, t0)

			return err
		},
	} {
		rs, ts := stores(t)

		r, _, err := rs.Enqueue(request(), t0)
		require.NoError(t, err, name)

		r, err = rs.Reserve(r, ts, t0)
		require.NoError(t, err, name)

		require.NoError(t, change(rs, ts, r), name)

		before, err := ts.All()
		require.NoError(t, err, name)

		_, _, err = rs.Make(r, ts, task.Task{Role: "analyst", Asked: "x"}, t0)
		require.ErrorIs(t, err, ErrStale, name)

		after, err := ts.All()
		require.NoError(t, err, name)
		assert.Equal(t, before, after, "%s: no task was written", name)

		for _, tk := range after {
			assert.Nil(t, tk.RemoteRequest, "%s: no task carries the request", name)
		}
	}
}

// TestTheEnvelopeIsKeptForTheReceipt: the envelope a request came in is kept and read back, a record without one still reads,
// and one that could be a path is refused.
func TestTheEnvelopeIsKeptForTheReceipt(t *testing.T) {
	rs, _ := stores(t)

	r, _, err := rs.Enqueue(with(func(q *Request) { q.Envelope = "alpha-e1" }), t0)
	require.NoError(t, err)
	assert.Equal(t, "alpha-e1", r.Envelope)

	got, err := rs.Get(r.From, r.ID)
	require.NoError(t, err)
	assert.Equal(t, "alpha-e1", got.Envelope)

	_, _, err = rs.Enqueue(with(func(q *Request) { q.ID = "other" }), t0)
	require.NoError(t, err, "no envelope: the record reads, its receipt has nothing to name")

	_, _, err = rs.Enqueue(with(func(q *Request) { q.ID, q.Envelope = "third", "../x" }), t0)
	require.ErrorContains(t, err, "bad envelope")
}
