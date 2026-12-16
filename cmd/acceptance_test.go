package cmd

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/clitest"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

func TestLegacyTaskAcceptNeedsAnActualHandoff(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	_, _, err := zm(t, file, "task", "new", "dev", "Review")
	require.NoError(t, err)
	_, _, err = zm(t, file, "task", "accept", "1", "--handoff", "missing")
	require.ErrorContains(t, err, "handoff missing")
}

func TestExplicitAcceptanceRoleCannotOverrideDifferentCallerRole(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	_, _, err := zm(t, file, "task", "new", "dev", "Review")
	require.NoError(t, err)
	t.Setenv("ZMINA_ROLE", "reviewer")
	_, _, err = zm(t, file, "task", "accept", "1", "--role", "dev", "--handoff", "x")
	require.ErrorContains(t, err, "cannot claim")
}

// acceptRace is a crew with dev up and idle on fakes, and a task handed to it that its beat has not yet seen typed: the packet is
// out, the submission is not recorded. record writes the submission as the beat does (SentAt and session on the delivery).
type acceptRace struct {
	t      *testing.T
	n      *nowRoles
	file   string
	handed string

	now    time.Time
	sleeps int
	// onSleep is what happens in the pause before try number sleeps+1 (the beat, in another process, taking its turn).
	onSleep func(sleeps int)
}

func newAcceptRace(t *testing.T) *acceptRace {
	t.Helper()

	r := &acceptRace{t: t, n: &nowRoles{Status: "idle"}, file: testCrew(t, "  dev:\n"), now: time.Now()}
	r.n.Up(t, r.file, time.Now().Add(-30*time.Second).UTC().Truncate(time.Second))

	raw, err := r.n.Zm(t, r.file, "task", "new", "dev", "Review the change", "--json")
	require.NoError(t, err)

	var got task.Task
	require.NoError(t, json.Unmarshal([]byte(raw), &got))
	require.NotNil(t, got.Delivery)
	r.handed = got.Delivery.ID

	// The line went out with the command that handed the task, and the fakes' beat never saw it typed: the delivery as the beat
	// leaves it before it records the submission.
	r.setDelivery(func(d *task.Delivery) { d.SentAt, d.Session = time.Time{}, "" })

	return r
}

func (r *acceptRace) setDelivery(fn func(d *task.Delivery)) {
	r.t.Helper()

	var out, errb bytes.Buffer

	a := r.n.App(&out, &errb)
	a.CrewFile = r.file

	require.NoError(r.t, a.WithState(func(s *shift.Shift) error {
		tk, err := s.Tasks.Get("T-1")
		require.NoError(r.t, err)
		fn(tk.Delivery)

		return s.Tasks.Put(tk)
	}))
}

// record is the beat seeing the line typed: the delivery's time and session, as Shift.submittedTask sets them.
func (r *acceptRace) record() {
	r.t.Helper()
	r.setDelivery(func(d *task.Delivery) { d.SentAt, d.Session = time.Now().UTC(), r.n.Session() })
}

// accept runs zmina task accept as dev, on a clock that spends no time.
func (r *acceptRace) accept() (string, string, error) {
	r.t.Helper()
	r.t.Setenv("ZMINA_ROLE", "dev")

	var out, errb bytes.Buffer

	a := r.n.App(&out, &errb)
	a.Clock = &cli.PollClock{
		NowFunc: func() time.Time { return r.now },
		SleepFunc: func(d time.Duration) {
			r.now = r.now.Add(d)
			r.sleeps++

			if r.onSleep != nil {
				r.onSleep(r.sleeps)
			}
		},
	}

	root := clitest.TreeOver(a)
	root.SetArgs([]string{"--crew", r.file, "task", "accept", "T-1", "--handoff", r.handed})
	err := root.Execute()

	return out.String(), errb.String(), err
}

func TestAcceptWaitsForTheSubmissionToBeRecorded(t *testing.T) {
	r := newAcceptRace(t)
	r.onSleep = func(sleeps int) {
		if sleeps == 3 {
			r.record()
		}
	}

	out, _, err := r.accept()
	require.NoError(t, err)
	assert.Equal(t, "T-1 accepted\n", out)
	assert.Equal(t, 3, r.sleeps, "asked again each second, without the lock, until the beat had recorded it")
}

func TestAcceptGivesUpWhenTheSubmissionIsNeverRecorded(t *testing.T) {
	r := newAcceptRace(t)

	out, _, err := r.accept()
	require.Error(t, err)
	assert.Empty(t, out)
	assert.EqualError(t, err, "T-1: handoff is not confirmed for this live session; refresh with zmina task handoff T-1 --queue "+
		"(waited 30s for zmina to record that the packet was typed)")
	assert.Equal(t, 30, r.sleeps)
}

func TestAcceptRefusesAtOnceWhenTheRecordedSessionIsNotThisOne(t *testing.T) {
	r := newAcceptRace(t)
	r.record()
	r.n.Sid = "sid-2" // the role's conversation changed since the packet was typed into the old one

	_, _, err := r.accept()
	require.ErrorContains(t, err, "handoff is not confirmed for this live session")
	assert.NotContains(t, err.Error(), "waited")
	assert.Zero(t, r.sleeps, "a session that is not the packet's is the binding refusing, not an early accept")
}

func TestAcceptWaitLetsTheStateLockGoBetweenTries(t *testing.T) {
	r := newAcceptRace(t)
	r.onSleep = func(sleeps int) {
		// The pause holds no lock: a command that needs it (the beat records the submission under it) takes it at once.
		var out, errb bytes.Buffer

		a := r.n.App(&out, &errb)
		a.CrewFile = r.file
		require.NoError(t, a.WithState(func(*shift.Shift) error { return nil }))

		if sleeps == 2 {
			r.record()
		}
	}

	_, _, err := r.accept()
	require.NoError(t, err)
}
