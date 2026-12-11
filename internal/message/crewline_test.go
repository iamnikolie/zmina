package message

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/mesh"
)

func crewLineFixture(t *testing.T) (CrewLineStore, CrewLineOut) {
	t.Helper()

	s := CrewLineStore{Dir: t.TempDir()}
	rec := CrewLineOut{RequestID: "alpha-1", Envelope: "alpha-e1", From: "alpha/acme", FromRole: "dev", To: "beta/acme",
		ToRole: "analyst", Head: "q", Sent: time.Now().UTC()}
	require.NoError(t, s.SaveOut(rec))

	return s, rec
}

func receiptFor(rec CrewLineOut, track, stage, reason string, at time.Time) (mesh.CrewBody, mesh.Receipt) {
	r := mesh.Receipt{Envelope: rec.Envelope, Track: track, Stage: stage, Reason: reason, At: at.UTC()}

	return mesh.CrewBody{Kind: mesh.KindReceipt, RequestID: "beta-r1", FromRole: rec.ToRole, ToRole: rec.FromRole,
		Correlation: rec.RequestID}, r
}

// TestCrewLineReceiptsOnlyAdd: each delivery stage keeps its first time, Stage only rises, and a rejection is kept once.
func TestCrewLineReceiptsOnlyAdd(t *testing.T) {
	s, rec := crewLineFixture(t)
	t0 := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)

	for i, stage := range []string{"submitted", "queued", "submitted"} {
		b, r := receiptFor(rec, mesh.TrackDelivery, stage, "", t0.Add(time.Duration(i)*time.Minute))
		require.NoError(t, s.ApplyReceipt(rec.To, b, r, t0.Add(time.Hour)))
	}

	got, err := s.LoadOut(rec.RequestID)
	require.NoError(t, err)
	assert.Equal(t, "submitted", got.Stage, "a later lower stage does not lower it")
	assert.Equal(t, t0, got.Stages["submitted"], "the first time is kept")
	assert.Equal(t, t0.Add(time.Minute), got.Stages["queued"])
	assert.Nil(t, got.Rejected)

	b, r := receiptFor(rec, mesh.TrackOutcome, "rejected", "refused: first", t0)
	require.NoError(t, s.ApplyReceipt(rec.To, b, r, t0.Add(time.Hour)))

	b, r = receiptFor(rec, mesh.TrackOutcome, "rejected", "refused: second", t0.Add(time.Minute))
	require.NoError(t, s.ApplyReceipt(rec.To, b, r, t0.Add(2*time.Hour)))

	got, err = s.LoadOut(rec.RequestID)
	require.NoError(t, err)
	require.NotNil(t, got.Rejected)
	assert.Equal(t, "refused: first", got.Rejected.Reason)
}

// TestCrewLineReceiptMustMatchItsLine: a receipt from another node or crew, for other roles, with another correlation,
// or saying a line made a task is refused; one for a line not on record is unknown. None changes the record.
func TestCrewLineReceiptMustMatchItsLine(t *testing.T) {
	s, rec := crewLineFixture(t)
	now := time.Now()

	for name, c := range map[string]struct {
		from   string
		change func(*mesh.CrewBody, *mesh.Receipt)
		want   error
	}{
		"another node":        {"gamma/acme", nil, ErrBadCrewReceipt},
		"another crew":        {"beta/other", nil, ErrBadCrewReceipt},
		"other roles":         {rec.To, func(b *mesh.CrewBody, _ *mesh.Receipt) { b.FromRole = "ops" }, ErrBadCrewReceipt},
		"another correlation": {rec.To, func(b *mesh.CrewBody, _ *mesh.Receipt) { b.Correlation = "alpha-2" }, ErrBadCrewReceipt},
		"a task made":         {rec.To, func(_ *mesh.CrewBody, r *mesh.Receipt) { r.Track, r.Stage = mesh.TrackOutcome, "created" }, ErrBadCrewReceipt},
		"an unknown line": {rec.To, func(b *mesh.CrewBody, r *mesh.Receipt) {
			b.Correlation, r.Envelope = "alpha-9", "alpha-e9"
		}, ErrUnknownCrewLine},
	} {
		t.Run(name, func(t *testing.T) {
			b, r := receiptFor(rec, mesh.TrackDelivery, "read", "", now)
			if c.change != nil {
				c.change(&b, &r)
			}

			if r.Track == mesh.TrackOutcome && r.Stage == "created" {
				r.TaskID = "T-1"
			}

			assert.ErrorIs(t, s.ApplyReceipt(c.from, b, r, now), c.want)

			got, err := s.LoadOut(rec.RequestID)
			require.NoError(t, err)
			assert.Empty(t, got.Stage)
			assert.Nil(t, got.Rejected)
		})
	}
}

// TestCrewLineRecordsAge: records sent past the keep are pruned, newer ones stay; a record is found by its envelope
// when the request id does not name it.
func TestCrewLineRecordsAge(t *testing.T) {
	s, rec := crewLineFixture(t)

	old := rec
	old.RequestID, old.Envelope, old.Sent = "alpha-0", "alpha-e0", rec.Sent.Add(-CrewLineKeep-time.Hour)
	require.NoError(t, s.SaveOut(old))

	got, err := s.Find("", rec.Envelope)
	require.NoError(t, err)
	assert.Equal(t, rec.RequestID, got.RequestID)

	require.NoError(t, s.PruneOut(rec.Sent, CrewLineKeep))

	all, err := s.AllOut()
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, rec.RequestID, all[0].RequestID)
}

// TestTaskRequestReceipts: a task request's record takes created with its task's id once, and a rejection only before it; it
// takes no delivery stage, and a line takes no created.
func TestTaskRequestReceipts(t *testing.T) {
	s, line := crewLineFixture(t)
	t0 := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)

	b, r := receiptFor(line, mesh.TrackOutcome, "created", "", t0)
	r.TaskID = "T-4"
	require.ErrorIs(t, s.ApplyReceipt(line.To, b, r, t0), ErrBadCrewReceipt, "a line makes no task")

	rec := CrewLineOut{RequestID: "alpha-2", Kind: mesh.KindTaskRequest, Envelope: "alpha-e2", From: "alpha/acme", FromRole: "dev",
		To: "beta/acme", ToRole: "analyst", Head: "x", Sent: t0}
	require.NoError(t, s.SaveOut(rec))

	b, r = receiptFor(rec, mesh.TrackDelivery, "queued", "", t0)
	require.ErrorIs(t, s.ApplyReceipt(rec.To, b, r, t0), ErrBadCrewReceipt, "a task request has no delivery stage")

	b, r = receiptFor(rec, mesh.TrackOutcome, "created", "", t0)
	r.TaskID = "T-4"
	require.NoError(t, s.ApplyReceipt(rec.To, b, r, t0.Add(time.Minute)))
	require.NoError(t, s.ApplyReceipt(rec.To, b, r, t0.Add(time.Hour)), "the same receipt again")

	r.TaskID = "T-5"
	require.ErrorIs(t, s.ApplyReceipt(rec.To, b, r, t0), ErrBadCrewReceipt, "another task for the same request")

	b, r = receiptFor(rec, mesh.TrackOutcome, "rejected", "refused: late", t0)
	require.ErrorIs(t, s.ApplyReceipt(rec.To, b, r, t0), ErrBadCrewReceipt, "rejected after its task was made")

	got, err := s.LoadOut(rec.RequestID)
	require.NoError(t, err)
	require.NotNil(t, got.Created)
	assert.Equal(t, "T-4", got.Created.TaskID)
	assert.Equal(t, t0.Add(time.Minute), got.Created.Seen, "the first receipt is kept")
	assert.Nil(t, got.Rejected)
	assert.True(t, got.IsTask())
}

// outcomeOf is an outcome body of the task made for rec, from the role it asked to the role that asked.
func outcomeOf(rec CrewLineOut, fromRole, toRole string) mesh.CrewBody {
	return mesh.CrewBody{Kind: mesh.KindTaskOutcome, RequestID: "beta-o1", FromRole: fromRole, ToRole: toRole, Correlation: rec.RequestID}
}

// TestTaskRequestKeptPastItsKeep: a task request's record that leaves out/ is kept in kept/ without its gists, and a line's is
// not; an outcome that comes after is checked against the kept record: one for a request never sent is unknown, one from
// another node, between other roles, of another task or for a rejected request is refused, a replay or a stale revision
// changes nothing, and a newer one brings the record back to out/.
func TestTaskRequestKeptPastItsKeep(t *testing.T) {
	s, line := crewLineFixture(t)
	t0 := line.Sent

	rec := CrewLineOut{RequestID: "alpha-2", Kind: mesh.KindTaskRequest, Envelope: "alpha-e2", From: "alpha/acme", FromRole: "dev",
		To: "beta/acme", ToRole: "analyst", Head: "x", Sent: t0, Created: &Creation{At: t0, Seen: t0, TaskID: "T-4"}}
	rec.SetOutcome(mesh.OutcomeClosure, OutcomeSeen{TaskID: "T-4", Event: "done", Revision: 2, Gist: "the table", At: t0, Seen: t0})
	require.NoError(t, s.SaveOut(rec))

	rejected := CrewLineOut{RequestID: "alpha-3", Kind: mesh.KindTaskRequest, Envelope: "alpha-e3", From: "alpha/acme",
		FromRole: "dev", To: "beta/acme", ToRole: "analyst", Head: "y", Sent: t0, Rejected: &Rejection{At: t0, Seen: t0, Reason: "no"}}
	require.NoError(t, s.SaveOut(rejected))

	later := t0.Add(CrewTaskKeep + 24*time.Hour)
	require.NoError(t, s.PruneOut(later, CrewLineKeep))

	all, err := s.AllOut()
	require.NoError(t, err)
	assert.Empty(t, all)

	_, err = s.LoadKept(line.RequestID)
	require.ErrorIs(t, err, os.ErrNotExist, "a line is not kept")

	kept, err := s.LoadKept(rec.RequestID)
	require.NoError(t, err)
	assert.Equal(t, "T-4", kept.Created.TaskID)
	assert.Equal(t, 2, kept.Closure.Revision)
	assert.Empty(t, kept.Closure.Gist)

	// A prune cut short after the keep and before the remove keeps it again, as it was.
	require.NoError(t, s.SaveOut(rec))
	require.NoError(t, s.PruneOut(later, CrewLineKeep))
	again, err := s.LoadKept(rec.RequestID)
	require.NoError(t, err)
	assert.Equal(t, kept, again)

	never := rec
	never.RequestID = "alpha-9"
	_, _, err = s.ApplyOutcome("beta/acme", outcomeOf(never, "analyst", "dev"), mesh.TaskOutcome{TaskID: "T-9", Event: "done",
		Revision: 1}, later, later)
	require.ErrorIs(t, err, ErrUnknownCrewLine, "a request never sent is not made from its outcome")
	_, err = s.LoadOut(never.RequestID)
	require.ErrorIs(t, err, os.ErrNotExist)

	done := mesh.TaskOutcome{TaskID: "T-4", Event: "done", Revision: 3, Gist: "again"}

	for name, c := range map[string]struct {
		from, fromRole, toRole string
		p                      mesh.TaskOutcome
	}{
		"another node": {"gamma/acme", "analyst", "dev", done},
		"other roles":  {"beta/acme", "dev", "analyst", done},
		"another role": {"beta/acme", "analyst", "ops", done},
		"another task": {"beta/acme", "analyst", "dev", mesh.TaskOutcome{TaskID: "T-9", Event: "done", Revision: 3}},
	} {
		_, _, err := s.ApplyOutcome(c.from, outcomeOf(rec, c.fromRole, c.toRole), c.p, later, later)
		require.ErrorIs(t, err, ErrBadCrewOutcome, name)
	}

	_, _, err = s.ApplyOutcome("beta/acme", outcomeOf(rejected, "analyst", "dev"), done, later, later)
	require.ErrorIs(t, err, ErrBadCrewOutcome, "the request was rejected")

	for _, rev := range []int{1, 2} {
		_, newer, err := s.ApplyOutcome("beta/acme", outcomeOf(rec, "analyst", "dev"), mesh.TaskOutcome{TaskID: "T-4", Event: "parked",
			Revision: rev}, later, later)
		require.NoError(t, err)
		assert.False(t, newer, "revision %d", rev)
	}

	all, err = s.AllOut()
	require.NoError(t, err)
	assert.Empty(t, all, "nothing newer, nothing back")

	got, newer, err := s.ApplyOutcome("beta/acme", outcomeOf(rec, "analyst", "dev"), done, later, later)
	require.NoError(t, err)
	assert.True(t, newer)
	assert.Equal(t, 3, got.Closure.Revision)

	back, err := s.LoadOut(rec.RequestID)
	require.NoError(t, err)
	assert.Equal(t, "again", back.Closure.Gist)
	assert.Equal(t, "T-4", back.Created.TaskID)

	_, newer, err = s.ApplyOutcome("beta/acme", outcomeOf(rec, "analyst", "dev"), done, later, later)
	require.NoError(t, err)
	assert.False(t, newer, "a replay of the newer one")
}

// TestOutcomeAnswerIsKeptWithTheRequestAndNotPastItsKeep: the answer of a waited task's closure is kept in the request's record as it
// came, and the short record kept for good has neither it nor the gist.
func TestOutcomeAnswerIsKeptWithTheRequestAndNotPastItsKeep(t *testing.T) {
	s, line := crewLineFixture(t)
	t0 := line.Sent

	rec := CrewLineOut{RequestID: "alpha-2", Kind: mesh.KindTaskRequest, Envelope: "alpha-e2", From: "alpha/acme", FromRole: "dev",
		To: "beta/acme", ToRole: "analyst", Head: "x", Sent: t0}
	require.NoError(t, s.SaveOut(rec))

	got, newer, err := s.ApplyOutcome("beta/acme", outcomeOf(rec, "analyst", "dev"), mesh.TaskOutcome{TaskID: "T-4", Event: "done",
		Revision: 1, Gist: "the table", Answer: "summary:\nthe table is in sheet 4"}, t0, t0)
	require.NoError(t, err)
	assert.True(t, newer)
	assert.Equal(t, "summary:\nthe table is in sheet 4", got.Closure.Answer)

	back, err := s.LoadOut(rec.RequestID)
	require.NoError(t, err)
	assert.Equal(t, "summary:\nthe table is in sheet 4", back.Closure.Answer)

	require.NoError(t, s.PruneOut(t0.Add(CrewTaskKeep+24*time.Hour), CrewLineKeep))

	kept, err := s.LoadKept(rec.RequestID)
	require.NoError(t, err)
	assert.Empty(t, kept.Closure.Answer)
	assert.Empty(t, kept.Closure.Gist)
	assert.Equal(t, 1, kept.Closure.Revision)
}
