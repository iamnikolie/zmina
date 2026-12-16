package cmd

import (
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The cockpit does not call a line that may have reached the role failed: it is unconfirmed, which the owner can look
// at and set aside; a line nothing reached is failed.
func TestChatSnapshotCallsAnUnclearLineUnconfirmedNotFailed(t *testing.T) {
	uiHome(t)

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard}}
	unclear, plain := "aaaaaaaa-1234-1234-1234-123456789abc", "bbbbbbbb-1234-1234-1234-123456789abc"

	_, err := cockpit.Services(a.App).ChatSend("default", "dev", unclear, "maybe delivered")
	require.NoError(t, err)
	_, err = cockpit.Services(a.App).ChatSend("default", "dev", plain, "refused")
	require.NoError(t, err)

	run, err := a.CrewRun("default")
	require.NoError(t, err)

	c := &app{App: run}
	require.NoError(t, c.WithState(func(s *shift.Shift) error {
		rs := s.State.Role("dev")
		rs.LastSession, rs.LastRuntime = "session", "claude"
		rs.ChatReceipts[0].Session, rs.ChatReceipts[1].Session = "session", "session"
		rs.Failed = []shift.Failed{
			{Line: rs.Inbox[0], Error: shift.UnclearTyping, At: s.Now()},
			{Line: rs.Inbox[1], Error: "tmux refused", At: s.Now()},
		}
		rs.Inbox = nil

		return nil
	}))

	snapshot, err := cockpit.Services(a.App).ChatRead("default", "dev")
	require.NoError(t, err)
	require.Len(t, snapshot.Pending, 2)
	assert.Equal(t, "unconfirmed", snapshot.Pending[0].State)
	assert.Equal(t, "failed", snapshot.Pending[1].State)

	_, err = cockpit.Services(a.App).ChatAction("default", "dev", "dismiss:"+unclear)
	require.NoError(t, err, "the owner can set a line aside that may have reached the role")

	// Looked at and set aside: it no longer counts as a line that needs attention; the one that only failed stays.
	require.NoError(t, c.ReadState(func(s *shift.Shift) error {
		failed := s.State.Role("dev").Failed
		require.Len(t, failed, 1)
		require.Equal(t, "tmux refused", failed[0].Error)
		return nil
	}))
}

// ls says how many lines of a role need attention, apart from the ones that only failed; --json counts them.
func TestLsSaysHowManyLinesNeedAttention(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	now := time.Now()

	failedLines(t, file, "dev", nil,
		shift.Failed{Line: "refused", Error: "tmux refused", At: now},
		shift.Failed{Line: "maybe there", Error: shift.UnclearTyping, At: now},
		shift.Failed{Line: "never shown", Error: shift.UnclearUnconfirmed, At: now})

	out, _, err := zm(t, file, "ls", "--all")
	require.NoError(t, err)
	assert.Contains(t, out, "2 lines need attention")
	assert.Contains(t, out, "1 failed line")

	out, _, err = zm(t, file, "ls", "--json")
	require.NoError(t, err)

	var views []struct {
		Role      string `json:"role"`
		Failed    int    `json:"failed"`
		Attention int    `json:"attention"`
	}

	require.NoError(t, json.Unmarshal([]byte(out), &views))

	for _, v := range views {
		if v.Role == "dev" {
			assert.Equal(t, 3, v.Failed)
			assert.Equal(t, 2, v.Attention)
		}
	}

	// Only lines that failed: no attention.
	failedLines(t, file, "dev", nil, shift.Failed{Line: "refused", Error: "tmux refused", At: now})

	out, _, err = zm(t, file, "ls", "--all")
	require.NoError(t, err)
	assert.NotContains(t, out, "need attention")
	assert.Contains(t, out, "1 failed line")
}

// doctor counts the two kinds apart.
func TestDoctorSaysHowManyQueuedLinesNeedAttention(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	now := time.Now()

	failedLines(t, file, "dev", nil,
		shift.Failed{Line: "refused", Error: "tmux refused", At: now},
		shift.Failed{Line: "maybe there", Error: shift.UnclearEnded, At: now})

	out, _, _ := zm(t, file, "doctor")
	assert.Regexp(t, `warn +state +1 queued lines need attention, they may have reached their role`, out)
	assert.Regexp(t, `warn +state +1 queued lines could not be typed`, out)
}
