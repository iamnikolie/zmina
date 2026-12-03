package message

import (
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
