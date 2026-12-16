package meshing_test

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// While a failed turn holds a role's queue, Waiting leaves the role out and the courier's look at the queue (queueGated) says
// it is gated, so the courier looks again every few seconds and finds the role when the hold ends: not spinning on it
// meanwhile, not forgetting it after.
func TestCourierLooksAgainWhenAFailedTurnsHoldEnds(t *testing.T) {
	s, now, layout, failedAt, _ := courierHold(t)

	f, err := shift.RecordFailure(layout, "dev", []byte(`{"session_id":"s-1","error":"server_error","last_assistant_message":"API Error: 529 Overloaded"}`), failedAt)
	require.NoError(t, err)
	require.NotNil(t, f)

	assert.Empty(t, s.Waiting(), "held: Waiting leaves the role out")
	assert.True(t, meshing.QueueGated(s, s.Waiting()), "and the queue reads as gated, so the courier looks again")

	*now = failedAt.Add(shift.FailHold - time.Second)
	assert.True(t, meshing.QueueGated(s, s.Waiting()), "still held a second before the end")

	*now = failedAt.Add(shift.FailHold + time.Second)
	assert.Equal(t, []string{"dev"}, s.Waiting(), "the hold is over: the role is waiting again")
	assert.False(t, meshing.QueueGated(s, s.Waiting()))
}

// courierHold is a role that is up with a line queued and a session idle since failedAt, found by its session name, and the
// clock a test moves: what the courier's look at a held queue needs.
func courierHold(t *testing.T) (s *shift.Shift, now *time.Time, layout crew.Layout, failedAt time.Time, session string) {
	t.Helper()

	crewFile := testCrew(t, "  dev:\n")
	dir := filepath.Dir(crewFile)
	ns := filepath.Join(dir, "ns")

	failedAt = time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)

	a := over(&cli.App{Out: io.Discard, Err: io.Discard, CrewFile: crewFile})
	s, err := a.NewShift()
	require.NoError(t, err)

	s.Reg = &registry.Registry{Namespace: ns}
	s.State = shift.NewState()

	rs := s.State.Role("dev")
	rs.Up, rs.Inbox = true, []string{"[dispatcher] next"}

	// dev's session, alive (this process stands for it), idle since the failure, found by its session name.
	require.NoError(t, os.MkdirAll(filepath.Join(ns, "sessions"), 0o700))

	session = filepath.Join(ns, "sessions", strconv.Itoa(os.Getpid())+".json")
	idleSince := func(at time.Time) []byte {
		return []byte(`{"pid": ` + strconv.Itoa(os.Getpid()) + `, "sessionId": "s-1", "name": "` + s.Crew.Roles["dev"].Session +
			`", "status": "idle", "statusUpdatedAt": ` + strconv.FormatInt(at.UnixMilli(), 10) + `}`)
	}
	require.NoError(t, os.WriteFile(session, idleSince(failedAt), 0o600))

	clock := failedAt.Add(time.Minute)
	s.Now = func() time.Time { return clock }

	assert.Equal(t, []string{"dev"}, s.Waiting(), "no failure: the role is waiting")

	return s, &clock, crew.Layout{Dir: dir}, failedAt, session
}

// An account hold is a timed one like the rest: Waiting leaves the role out for AccountHold, the courier's look at the queue says
// it is gated all that time, so that it looks again every few seconds and finds the role when the probe is due, and the
// role's next turn frees it sooner. The courier's gate reads no record for a role with nothing queued.
func TestCourierLooksAgainWhenAnAccountHoldEnds(t *testing.T) {
	s, now, layout, failedAt, session := courierHold(t)

	_, err := shift.RecordFailure(layout, "dev", []byte(stopFailure), failedAt)
	require.NoError(t, err)

	for _, after := range []time.Duration{time.Minute, shift.FailHold + time.Second, shift.AccountHold - time.Second} {
		*now = failedAt.Add(after)

		assert.Empty(t, s.Waiting(), "%v on: held", after)
		assert.True(t, meshing.QueueGated(s, s.Waiting()), "%v on: gated, so the courier looks again", after)
	}

	*now = failedAt.Add(shift.AccountHold + time.Second)
	assert.Equal(t, []string{"dev"}, s.Waiting(), "the probe: one line may go")
	assert.False(t, meshing.QueueGated(s, s.Waiting()))

	// The role goes through a turn since, well before the hold is over: the record is not how it stands, and it is waiting.
	*now = failedAt.Add(10 * time.Minute)
	require.Empty(t, s.Waiting())
	require.NoError(t, os.WriteFile(session, []byte(`{"pid": `+strconv.Itoa(os.Getpid())+`, "sessionId": "s-1", "name": "`+
		s.Crew.Roles["dev"].Session+`", "status": "idle", "statusUpdatedAt": `+strconv.FormatInt(failedAt.Add(9*time.Minute).UnixMilli(), 10)+
		`}`), 0o600))

	assert.Equal(t, []string{"dev"}, s.Waiting())
}

// A role with nothing queued has no record read for the courier's gate, whatever the record says.
func TestCourierGateReadsNoRecordForAnEmptyQueue(t *testing.T) {
	s, now, layout, failedAt, _ := courierHold(t)

	_, err := shift.RecordFailure(layout, "dev", []byte(stopFailure), failedAt)
	require.NoError(t, err)

	s.State.Role("dev").Inbox = nil

	// The record is unreadable now: a gate that read it would be the only thing that could notice.
	require.NoError(t, os.WriteFile(layout.HookFailure("dev"), []byte(`{`), 0o600))

	assert.Empty(t, s.Waiting())
	assert.False(t, meshing.QueueGated(s, s.Waiting()))

	// And a record past the longest hold is not sorted: stale, it holds nothing.
	*now = failedAt.Add(shift.LimitHoldMax + time.Minute)
	s.State.Role("dev").Inbox = []string{"[dispatcher] next"}
	_, err = shift.RecordFailure(layout, "dev", []byte(stopFailure), failedAt)
	require.NoError(t, err)

	assert.Equal(t, []string{"dev"}, s.Waiting())
}
