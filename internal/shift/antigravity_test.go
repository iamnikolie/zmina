package shift

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/antigravity"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const agyBridgeCrew = crewYAML + "  architect:\n    runtime: antigravity\n    model: test-model-high\n    mode: plan\n" +
	"    sandbox: workspace-write\n    approval_policy: never\n    args: [--add-dir, /extra]\n"

// An Antigravity seat starts as zmina's bridge over agy acp: its fields go on the bridge's command line, its boot in a
// 0600 file the command line names (never the boot itself), and its pane gets zmina's names without a Claude or Codex
// home.
func TestAntigravityCommandBootAndEnv(t *testing.T) {
	f, _ := nativeFixture(t, agyBridgeCrew)
	f.s.AntigravityInbox = newFakePeer()
	f.s.Crew.Antigravity = "/opt/bin/agy"

	r, err := f.s.Role("architect")
	require.NoError(t, err)

	argv := f.s.Command(r, "saved-session")
	assert.Equal(t, "_agy", argv[1])
	for _, pair := range [][2]string{{"--bin", "/opt/bin/agy"}, {"--session", r.Session}, {"--role", "architect"},
		{"--state-dir", filepath.Join(f.s.Crew.StateDir(), "antigravity")}, {"--resume", "saved-session"},
		{"--model", "test-model-high"}, {"--mode", "plan"}, {"--sandbox", "workspace-write"}, {"--approval", "never"}} {
		assert.Subset(t, argv, pair[:], pair[0])
	}
	assert.Equal(t, []string{"--", "--add-dir", "/extra"}, argv[len(argv)-3:], "the role's args go to agy acp")
	assert.NotContains(t, argv, "--settings", "a bridge takes no Claude settings")
	assert.NotContains(t, argv, "--kit-config", "no kit, no kit config")

	env := f.s.Env(r)
	assert.Contains(t, env, "ZMINA_ROLE=architect")
	for _, v := range env {
		assert.NotContains(t, v, "CLAUDE_CONFIG_DIR=")
		assert.NotContains(t, v, "CODEX_HOME=")
	}

	require.NoError(t, f.s.Up("architect"))
	boot := antigravity.BootFile(filepath.Join(f.s.Crew.StateDir(), "antigravity"), r.Session)
	assert.Subset(t, f.tm.argv["architect"], []string{"--boot-file", boot})
	info, err := os.Stat(boot)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	text, err := os.ReadFile(boot)
	require.NoError(t, err)
	tag := f.s.State.Role("architect").Tag
	require.NotEmpty(t, tag)
	assert.Contains(t, string(text), tag, "the boot names the start's tag")
	for _, a := range f.tm.argv["architect"] {
		assert.NotContains(t, a, tag, "never on the command line")
	}
}

// A start that fails takes the boot file it wrote away with it.
func TestAntigravityBootFileGoesWhenTheStartFails(t *testing.T) {
	f, _ := nativeFixture(t, agyBridgeCrew)
	f.s.AntigravityInbox = newFakePeer()
	f.tm.startErr = errors.New("no server")

	require.Error(t, f.s.Up("architect"))
	assert.NoFileExists(t, antigravity.BootFile(filepath.Join(f.s.Crew.StateDir(), "antigravity"), "zm-architect"))
}

// zmina's lines to an Antigravity seat go to its bridge's inbox, not typed into its console, and only once its
// bridge's own record says it is idle: a turn that waits for an approval takes none. Its status, its presence and how
// its line was accepted come from the bridge's registry.
func TestAntigravityLinesGoToItsBridgeInbox(t *testing.T) {
	f, _ := nativeFixture(t, agyBridgeCrew)
	ap := newFakePeer()
	f.s.AntigravityInbox = ap

	r, err := f.s.Role("architect")
	require.NoError(t, err)
	assert.Equal(t, crew.DeliveryNative, f.s.Crew.DeliveryFor(r))
	_, dir := f.s.channel(r)
	assert.Equal(t, antigravity.InboxDir(filepath.Join(f.s.Crew.StateDir(), "antigravity"), r.Session), dir)

	require.NoError(t, f.s.Up("architect"))
	assert.True(t, f.s.State.Role("architect").Inbound)

	reg := &antigravity.Registry{Dir: filepath.Join(f.s.Crew.StateDir(), "antigravity")}
	assert.IsType(t, reg, f.s.registryFor("architect"))
	rec := antigravity.Record{Session: registry.Session{PID: f.tm.up["architect"], Name: r.Session, SessionID: "agy-1",
		Status: "waiting", StatusUpdatedAt: f.now.UnixMilli(), Inbox: dir}}
	require.NoError(t, reg.Save(rec))
	*f.now = f.now.Add(3 * time.Minute)

	v, _, ok := f.s.Look("architect")
	require.True(t, ok)
	assert.Equal(t, "agy-1", v.SessionID)
	assert.True(t, v.Prompt, "waiting on its bridge's record is a prompt, whatever the screen shows")
	assert.Equal(t, "antigravity", f.s.engineOf("architect"))

	id, err := f.s.QueueTracked("architect", "[dispatcher] look at T-1")
	require.NoError(t, err)
	assert.Empty(t, f.s.deliverInbox("architect", *f.now), "a turn waiting for an approval takes no line")

	rec.Status = "idle"
	require.NoError(t, reg.Save(rec))
	assert.Equal(t, "posted to architect: [dispatcher] look at T-1 (zmina "+id+")", f.s.deliverInbox("architect", *f.now))
	assert.Equal(t, []string{"[dispatcher] look at T-1 (zmina " + id + ")"}, ap.posted["agy-1"])
	assert.Empty(t, f.tm.typed["architect"], "nothing typed into the bridge's console")
	assert.Equal(t, AcceptedAgyInbox, f.s.acceptedBy("architect"))

	p, err := f.s.probe("architect")
	require.NoError(t, err)
	f.s.remember("architect", p)
	assert.Equal(t, "agy-1", f.s.State.Role("architect").LastSession)
}
