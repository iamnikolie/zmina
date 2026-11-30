package shift

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// untoldFixture is a Claude role up on its own channel, idle, past its boot, whose session-start hook has not told it
// its tag, with one line of zmina's queued for it. The ticker's zmina exists, so its hooks are not gone.
func untoldFixture(t *testing.T) (fix, *fakePeer) {
	t.Helper()

	f, p := nativeFixture(t, crewYAML)
	self := filepath.Join(t.TempDir(), "zmina")
	require.NoError(t, os.WriteFile(self, []byte("#!/bin/sh\n"), 0o700))
	f.s.Self = self

	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	require.NoError(t, f.s.Queue("designer", "[dispatcher] look at T-1"))
	*f.now = f.now.Add(f.s.Crew.BootGraceD())

	return f, p
}

// noted is what was said of a role to the dispatcher that holds a phrase: queued notes and posted lines alike.
func noted(f fix, p *fakePeer, phrase string) []string {
	return slices.DeleteFunc(append(slices.Clone(f.s.State.Notes), p.raw...), func(s string) bool {
		return !strings.Contains(s, phrase)
	})
}

// A session-start hook that failed (or never ran) leaves the role's lines queued, posted and typed alike, and the
// dispatcher is told once per session.
func TestFailedTagHookHoldsTheLinesAndTellsTheDispatcher(t *testing.T) {
	f, p := untoldFixture(t)
	upNative(t, f, "dispatcher")

	f.s.Tick()
	assert.Empty(t, p.posted["sid-designer"], "nothing posted to a session that does not know its tag")
	assert.Empty(t, f.tm.typed["designer"], "nor typed: it would pass for the owner's own")
	assert.Equal(t, []string{"[dispatcher] look at T-1"}, f.s.State.Role("designer").Inbox)

	said := noted(f, p, "was not told its start's tag")
	require.Len(t, said, 1, "the dispatcher is told")
	assert.Contains(t, said[0], "designer")
	assert.Contains(t, said[0], "lines are held")
	assert.Contains(t, said[0], "zmina restart designer --continue")

	*f.now = f.now.Add(time.Minute)
	f.s.Tick()
	assert.Len(t, noted(f, p, "was not told its start's tag"), 1, "once per session")
	assert.Empty(t, p.posted["sid-designer"])
}

// A start with no hooks of zmina's has no hook to tell it the tag: its lines are held too, and the note says so.
func TestMissingTagHookHoldsTheLines(t *testing.T) {
	f, p := nativeFixture(t, crewYAML)
	f.s.Self = "" // the zmina that starts it has no executable to run as its hooks
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	require.NoError(t, f.s.Queue("designer", "[dispatcher] look at T-1"))
	*f.now = f.now.Add(f.s.Crew.BootGraceD())

	self := filepath.Join(t.TempDir(), "zmina")
	require.NoError(t, os.WriteFile(self, []byte("#!/bin/sh\n"), 0o700))
	f.s.Self = self // the ticker's zmina
	upNative(t, f, "dispatcher")

	f.s.Tick()
	assert.Empty(t, p.posted["sid-designer"])
	assert.Empty(t, f.tm.typed["designer"])

	said := noted(f, p, "runs without zmina's turn-end hook")
	require.Len(t, said, 1)
	assert.Contains(t, said[0], "lines are held")
}

// A hook that tells the tag late lets the held lines go then; before the boot is over nobody is told.
func TestDelayedTagHookLetsTheLinesGo(t *testing.T) {
	f, p := nativeFixture(t, crewYAML)
	self := filepath.Join(t.TempDir(), "zmina")
	require.NoError(t, os.WriteFile(self, []byte("#!/bin/sh\n"), 0o700))
	f.s.Self = self

	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	require.NoError(t, f.s.Queue("designer", "[dispatcher] look at T-1"))

	r, err := f.s.Role("designer")
	require.NoError(t, err)

	*f.now = f.now.Add(time.Second)
	assert.Empty(t, f.s.hooksNote("designer", r, *f.now), "its boot is not over: the hook may still run")

	*f.now = f.now.Add(f.s.Crew.BootGraceD())
	f.s.deliverInbox("designer", *f.now)
	assert.Empty(t, p.raw)
	assert.Contains(t, f.s.hooksNote("designer", r, *f.now), "was not told its start's tag")

	tellTag(t, f, "designer")
	f.s.deliverInbox("designer", *f.now)

	tag := f.s.State.Role("designer").Tag
	assert.Equal(t, []string{"[zmina:" + tag + "] [dispatcher] look at T-1"}, p.raw, "told, the line goes")
}

// What a hook recorded for an earlier start, or another session, is not this one's evidence.
func TestStaleTagRecordIsNoEvidence(t *testing.T) {
	f, p := nativeFixture(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	tellTag(t, f, "designer") // the hook of the first start, and of none after it

	record := f.s.Crew.Layout().HookTag("designer")
	old, err := os.ReadFile(record)
	require.NoError(t, err)

	// A restart on the same conversation (the same session id): a new tag, and the record of the last start goes.
	require.NoError(t, f.tm.Kill("designer"))
	require.NoError(t, f.s.UpWith("designer", UpOptions{Resume: "sid-designer"}))
	f.status("designer", "idle", *f.now)
	assert.NoFileExists(t, record, "the start drops the record of the start before")

	require.NoError(t, f.s.Queue("designer", "[dispatcher] look at T-1"))
	*f.now = f.now.Add(f.s.Crew.BootGraceD())

	// Even put back, the old record names the tag of the start before.
	require.NoError(t, os.WriteFile(record, old, 0o600))
	f.s.deliverInbox("designer", *f.now)
	assert.Empty(t, p.raw, "the last start's record: held")

	// This start's tag told to another session (a clear the hook did not follow) is not this session's.
	require.NoError(t, f.s.RecordTagTold("designer", "sid-other"))
	f.s.deliverInbox("designer", *f.now)
	assert.Empty(t, p.raw, "another session's record: held")

	tellTag(t, f, "designer")
	*f.now = f.now.Add(slashSettle) // the /rename a resumed start types settles
	f.s.deliverInbox("designer", *f.now)
	assert.Equal(t, []string{"/rename zm-designer"}, f.tm.typed["designer"], "a slash command is typed while the tag is held")
	assert.Len(t, p.raw, 1, "this session told this start's tag: it goes")
}

// A role an earlier zmina started named its tag in the boot line of its command: its process is asked once, and what
// it says is recorded as if its hook had told it.
func TestEarlierStartNamedItsTagInItsCommand(t *testing.T) {
	f, p := nativeFixture(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	*f.now = f.now.Add(f.s.Crew.BootGraceD())

	f.rg.byPID[f.tm.up["designer"]].PID = f.tm.up["designer"]

	tag := f.s.State.Role("designer").Tag
	asked := 0
	args := "claude --name designer '[zmina] … starts with `[zmina:other12345ab]` …'"
	f.s.ProcArgs = func(int) (string, error) { asked++; return args, nil }

	require.NoError(t, f.s.Queue("designer", "[dispatcher] look at T-1"))
	f.s.deliverInbox("designer", *f.now)
	f.s.deliverInbox("designer", *f.now)
	assert.Empty(t, p.raw, "a command line with another tag is no evidence")
	assert.Equal(t, 1, asked, "asked once a session")

	f.s.tagAsked = nil // another run
	args = "claude --name designer '[zmina] … starts with `" + tagMark(tag) + "` …'"
	f.s.deliverInbox("designer", *f.now)
	assert.Equal(t, []string{tagMark(tag) + " [dispatcher] look at T-1"}, p.raw)
	assert.FileExists(t, f.s.Crew.Layout().HookTag("designer"), "recorded: not asked again")
}

// A line that cannot be posted is typed to a role told its tag, as before; to one not told, it waits, while a slash
// command is typed all the same.
func TestTypedFallbackWaitsForTheTag(t *testing.T) {
	f, p := untoldFixture(t)
	p.unusable = true

	f.s.deliverInbox("designer", *f.now)
	assert.Empty(t, f.tm.typed["designer"], "not told its tag: not typed")

	why, err := f.s.sendNow("designer", "[dispatcher] now", "dispatcher")
	require.NoError(t, err)
	assert.Equal(t, untoldWhy, why, "nor sent at once")

	tellTag(t, f, "designer")
	f.s.deliverInbox("designer", *f.now)
	assert.Equal(t, []string{"[dispatcher] look at T-1"}, f.tm.typed["designer"], "told, a line no socket takes is typed")
}

func TestSlashCommandIsTypedWhileTheTagIsHeld(t *testing.T) {
	f, _ := untoldFixture(t)
	f.s.State.Role("designer").Inbox = []string{"/compact"}

	f.s.deliverInbox("designer", *f.now)
	assert.Equal(t, []string{"/compact"}, f.tm.typed["designer"])
}
