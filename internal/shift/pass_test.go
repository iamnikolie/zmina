package shift

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/registry"
)

// The dispatcher pass sits in the dispatcher's seat as a bridge does: zmina starts it as zmina's own _pass, and what waits
// for the dispatcher (signals, notes) is posted to its file inbox, the pass's registry record saying when it is idle.
func TestPassDispatcherTakesSignalsFromItsInbox(t *testing.T) {
	f, _ := nativeFixture(t, strings.Replace(crewYAML, "  dispatcher:\n    boot: read d and boot\n",
		"  dispatcher:\n    runtime: pass\n    model: sonnet\n    budget: 4\n", 1))
	f.s.CodexInbox = codex.Inbox{}

	r, err := f.s.Role("dispatcher")
	require.NoError(t, err)

	argv := f.s.Command(r, "")
	assert.Contains(t, argv, "_pass")
	assert.Subset(t, argv, []string{"--state-dir", f.s.PassDir(), "--model", "sonnet", "--budget", "4"})
	assert.NotContains(t, argv, "claude")
	assert.Contains(t, f.s.Env(r), "CLAUDE_CONFIG_DIR=/ns", "the pass's runs log in as the crew's roles do")
	assert.NotContains(t, f.s.BootText(f.s.Crew.Roles["designer"]), MixedRuntimeRule, "the pass alone makes no crew mixed")

	dir := codex.InboxDir(f.s.PassDir(), r.Session)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "taken"), 0o700))
	require.NoError(t, f.s.Up("dispatcher"))

	*f.now = f.now.Add(3 * time.Minute)
	reg := &codex.Registry{Dir: f.s.PassDir()}
	require.NoError(t, reg.Save(codex.Record{Session: registry.Session{PID: f.tm.up["dispatcher"], Name: r.Session,
		SessionID: "pass-1", Status: "idle", StatusUpdatedAt: f.now.UnixMilli(), Inbox: dir},
		Turn: registry.Turn{Ended: true, At: *f.now}}))

	f.s.AddNotes([]string{"designer: idle 20m holding T-1"})
	require.NotEmpty(t, f.s.Deliver())

	files, err := filepath.Glob(filepath.Join(dir, "*.line"))
	require.NoError(t, err)
	require.Len(t, files, 1)

	raw, err := os.ReadFile(files[0])
	require.NoError(t, err)
	assert.Contains(t, string(raw), "designer: idle 20m holding T-1")
	assert.Empty(t, f.s.State.Notes, "the notes went with the post")
}

// The pass draws none of a role's words on its screen: what its last run came to, kept in its record, is its status line, and a
// start drops the line of the session before, which is not the new one's.
func TestPassSaysWhatItsLastRunCameTo(t *testing.T) {
	f, _ := nativeFixture(t, strings.Replace(crewYAML, "  dispatcher:\n    boot: read d and boot\n",
		"  dispatcher:\n    runtime: pass\n    model: sonnet\n    budget: 4\n", 1))
	f.s.CodexInbox = codex.Inbox{}

	rs := f.s.State.Role("dispatcher")
	rs.Now, rs.NowAt = "Read the change to my instructions.", f.now.Add(-time.Hour)

	require.NoError(t, f.s.Up("dispatcher"))
	assert.Empty(t, f.s.State.Role("dispatcher").Now, "a start drops what the session before said")
	assert.True(t, f.s.State.Role("dispatcher").NowAt.IsZero())

	r, err := f.s.Role("dispatcher")
	require.NoError(t, err)

	*f.now = f.now.Add(3 * time.Minute)
	at, said := *f.now, "Lead is idle and waits on the owner, so no action."
	reg := &codex.Registry{Dir: f.s.PassDir()}
	require.NoError(t, reg.Save(codex.Record{Session: registry.Session{PID: f.tm.up["dispatcher"], Name: r.Session,
		SessionID: "pass-1", Status: "idle", StatusUpdatedAt: at.UnixMilli()},
		Turn: registry.Turn{Ended: true, At: at, Said: said}}))

	v, _, _ := f.s.Look("dispatcher")
	assert.Equal(t, said, v.Now)
	assert.True(t, v.NowAt.Equal(at), "since the run ended, not since it was looked at")

	*f.now = f.now.Add(time.Minute)
	f.s.watchScreen("dispatcher", *f.now)
	assert.Equal(t, said, f.s.State.Role("dispatcher").Now, "kept for the stretch the next run is under way")
	assert.True(t, f.s.State.Role("dispatcher").NowAt.Equal(at))
}
