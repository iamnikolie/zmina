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
