package cmd

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/shift"
)

func TestSendWhenIdleDeliversWithinTheCommand(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{Status: "idle"}
	beat := time.Now().Add(-30 * time.Second).UTC().Truncate(time.Second)
	n.Up(t, file, beat)

	out, err := n.Zm(t, file, "send", "--when-idle", "dev", "[dispatcher] look at T-1")
	require.NoError(t, err)
	assert.Regexp(t, `^delivered to dev as S-1: said again until it acks\n$`, out)
	require.Len(t, n.Posts, 1)
	assert.Contains(t, n.Posts[0], "[dispatcher] look at T-1 (zmina S-1)")

	st := stateOf(t, file)
	assert.Empty(t, st.Role("dev").Inbox)
	assert.Len(t, st.Role("dev").Posted, 1)
	assert.True(t, st.Role("dev").Up, "the pass does not write Up")
	assert.Equal(t, beat, st.LastTick.UTC(), "the pass is no beat")

	// The first line has not shown in the conversation yet: the second waits for the beat, and the command says so.
	out, err = n.Zm(t, file, "send", "--when-idle", "dev", "second line")
	require.NoError(t, err)
	assert.Equal(t, "queued for dev as S-2: delivered once it is up and between turns; said again until it acks\n", out)
	assert.Len(t, n.Posts, 1)
	assert.Len(t, stateOf(t, file).Role("dev").Inbox, 1)
}

// An idle Claude role whose session-start hook has not told its session its start's tag gets nothing from the command: the
// line waits, and goes with the next command once the hook has told it.
func TestSendWhenIdleHoldsALineUntilTheHookToldTheTag(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{Status: "idle", Unhooked: true}
	n.Up(t, file, time.Time{})

	out, err := n.Zm(t, file, "send", "--when-idle", "dev", "[dispatcher] look at T-1")
	require.NoError(t, err)
	assert.Equal(t, "queued for dev as S-1: delivered once it is up and between turns; said again until it acks\n", out)
	assert.Empty(t, n.Posts, "nothing goes to a session not told its tag")
	assert.Len(t, stateOf(t, file).Role("dev").Inbox, 1)

	n.Hook(t, file, "dev", "startup")

	out, err = n.Zm(t, file, "send", "--when-idle", "dev", "[dispatcher] and T-2")
	require.NoError(t, err)
	assert.Regexp(t, `^delivered to dev as S-2`, out)
	require.Len(t, n.Posts, 1)
	assert.Contains(t, n.Posts[0], "look at T-1")
	assert.Contains(t, n.Posts[0], "and T-2")
}

func TestSendWhenIdleLeavesABusyRoleToTheBeat(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{Status: "busy"}
	n.Up(t, file, time.Time{})

	out, err := n.Zm(t, file, "send", "--when-idle", "dev", "[dispatcher] look at T-1")
	require.NoError(t, err)
	assert.Equal(t, "queued for dev as S-1: delivered once it is up and between turns; said again until it acks\n", out)
	assert.Empty(t, n.Posts)
	assert.Len(t, stateOf(t, file).Role("dev").Inbox, 1, "queued for the beat")

	// The role is a down one: nothing is started, the line waits.
	n2 := &nowRoles{Status: "idle"}
	file2 := testCrew(t, "  dev:\n")
	out, err = n2.Zm(t, file2, "send", "--when-idle", "dev", "hi")
	require.NoError(t, err)
	assert.Contains(t, out, "queued for dev")
	assert.Empty(t, n2.Posts)
}

func TestTaskHandoffGoesOutWithTheCommandAndOnlyOnce(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{Status: "idle"}
	beat := time.Now().Add(-30 * time.Second).UTC().Truncate(time.Second)
	n.Up(t, file, beat)

	_, err := n.Zm(t, file, "task", "new", "dev", "Review the change")
	require.NoError(t, err)
	require.Len(t, n.Posts, 1, "posted as the command ends")
	assert.Contains(t, n.Posts[0], "[zmina T-1] Read handoff packet ")
	assert.Empty(t, stateOf(t, file).Role("dev").Inbox)

	_, err = n.Zm(t, file, "task", "handoff", "1", "--queue")
	require.NoError(t, err)
	assert.Len(t, n.Posts, 1, "the same packet is not posted again while the first is on its way")
	assert.Empty(t, stateOf(t, file).Role("dev").Inbox)
	assert.Equal(t, beat, stateOf(t, file).LastTick.UTC())
	assert.True(t, stateOf(t, file).Role("dev").Up)
}

func TestTaskSetRoleHandoffGoesOutWithTheCommand(t *testing.T) {
	file := testCrew(t, "  dev:\n  qa:\n")
	n := &nowRoles{Status: "idle"}
	n.Up(t, file, time.Time{})

	var out, errb bytes.Buffer

	a := n.App(&out, &errb)
	a.CrewFile = file

	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		rs := s.State.Role("qa")
		rs.Up, rs.Inbound, rs.Tag, rs.Started = true, true, "mnopqrstuvwx", time.Now().Add(-time.Hour)

		return nil
	}))
	n.Hook(t, file, "qa", "startup")

	_, err := n.Zm(t, file, "task", "new", "dev", "Review the change")
	require.NoError(t, err)
	n.Posts = nil

	_, err = n.Zm(t, file, "task", "set", "T-1", "--role", "qa")
	require.NoError(t, err)
	require.Len(t, n.Posts, 1)
	assert.Contains(t, n.Posts[0], "--role 'qa'")
}

func TestReportAndTodoAnswerReachTheDispatcherWithTheCommand(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{Status: "idle"}
	beat := time.Now().Add(-30 * time.Second).UTC().Truncate(time.Second)
	n.Up(t, file, beat)

	out, err := n.Zm(t, file, "report", "Ready", "--key", "T-1/review")
	require.NoError(t, err)
	assert.Equal(t, "report T-1/review · queued: true\n", out)
	require.Len(t, n.Posts, 1)
	assert.Contains(t, n.Posts[0], "report T-1/review: Ready")
	assert.Empty(t, stateOf(t, file).Signals, "told: nothing waits")

	// The same report again is a count, not news.
	_, err = n.Zm(t, file, "report", "Ready", "--key", "T-1/review")
	require.NoError(t, err)
	assert.Len(t, n.Posts, 1)

	n.Shown = true // the report showed in its conversation

	_, err = n.Zm(t, file, "todo", "add", "--rec", "keep the name", "rename the flag?")
	require.NoError(t, err)
	out, err = n.Zm(t, file, "todo", "yes", "1")
	require.NoError(t, err)
	assert.Equal(t, "A-1 · yes · queued for the dispatcher\n", out)
	require.Len(t, n.Posts, 2, "the answer is posted as the command ends")
	assert.True(t, strings.Contains(n.Posts[1], "A-1 · yes: keep the name"), n.Posts[1])
	assert.Equal(t, beat, stateOf(t, file).LastTick.UTC())
}

func TestReportToADispatcherWithADialogWaitsForTheBeat(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{Status: "waiting"}
	n.Up(t, file, time.Time{})

	_, err := n.Zm(t, file, "report", "Ready", "--key", "T-1/review")
	require.NoError(t, err)
	assert.Empty(t, n.Posts, "never into a dialog")
	assert.Len(t, stateOf(t, file).Signals, 1, "queued for the beat")
}

func TestLaterTakeHandoffGoesOutWithTheCommand(t *testing.T) {
	file := testCrew(t, "  dev:\n")
	n := &nowRoles{Status: "idle"}
	n.Up(t, file, time.Time{})

	_, err := n.Zm(t, file, "later", "add", "rotate the deploy key")
	require.NoError(t, err)
	out, err := n.Zm(t, file, "later", "take", "L-1", "dev")
	require.NoError(t, err)
	assert.Contains(t, out, "L-1 taken")
	require.Len(t, n.Posts, 1)
	assert.Contains(t, n.Posts[0], "[zmina T-1] Read handoff packet ")
}
