package shift

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/chat"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/registry"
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

// What a hook recorded for an earlier start, or another session, is not this one's evidence. The /rename a resumed
// start queues is typed and settled first, so the line held is the work at the head of the queue, held for its record
// alone.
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

	*f.now = f.now.Add(f.s.Crew.BootGraceD())
	f.s.deliverInbox("designer", *f.now)
	assert.Equal(t, []string{"/rename zm-designer"}, f.tm.typed["designer"], "a slash command is typed while the tag is held")
	*f.now = f.now.Add(slashSettle) // the /rename settles: nothing else stands before the work

	rs := f.s.State.Role("designer")
	require.NoError(t, f.s.Queue("designer", "[dispatcher] look at T-1"))
	require.Equal(t, []string{"[dispatcher] look at T-1"}, rs.Inbox)

	// Even put back, the old record names the tag of the start before.
	require.NoError(t, os.WriteFile(record, old, 0o600))
	f.s.deliverInbox("designer", *f.now)
	assert.Empty(t, p.raw, "the last start's record: held")
	assert.Equal(t, []string{"[dispatcher] look at T-1"}, rs.Inbox)

	// This start's tag told to another session (a clear the hook did not follow) is not this session's.
	require.NoError(t, f.s.RecordTagTold("designer", "sid-other", "startup"))
	f.s.deliverInbox("designer", *f.now)
	assert.Empty(t, p.raw, "another session's record: held")
	assert.Equal(t, []string{"[dispatcher] look at T-1"}, rs.Inbox)
	assert.Len(t, f.tm.typed["designer"], 1, "nor typed")

	tellTag(t, f, "designer")
	f.s.deliverInbox("designer", *f.now)
	assert.Len(t, p.raw, 1, "this session told this start's tag: it goes")
	assert.Empty(t, rs.Inbox)
}

// The same with the work at the head of the queue from the start: a record of another session or another start's tag
// holds it.
func TestReviewStaleRecordsWithoutSlashInTheWay(t *testing.T) {
	for _, kind := range []string{"session", "tag"} {
		t.Run(kind, func(t *testing.T) {
			f, p := untoldFixture(t)
			rs := f.s.State.Role("designer")

			rec := tagRecord{SessionID: "sid-designer", Tag: tagDigest(rs.Tag), At: *f.now}
			if kind == "session" {
				rec.SessionID = "sid-previous"
			} else {
				rec.Tag = tagDigest("old-start-tag")
			}

			l := f.s.Crew.Layout()
			require.NoError(t, writeRecord(l, l.HookTag("designer"), rec))

			f.s.deliverInbox("designer", *f.now)
			assert.Empty(t, p.raw, "stale evidence must hold the actual work line at the queue head")
			assert.NotEmpty(t, rs.Inbox)
		})
	}
}

// A compaction keeps the conversation's id but replaces the context. A compact hook that did not run (or failed) does
// not leave the context before it as evidence: the lines wait, and the dispatcher is told.
func TestReviewCompactionNeedsFreshTagEvidence(t *testing.T) {
	f, p := untoldFixture(t)
	tellTag(t, f, "designer")
	*f.now = f.now.Add(time.Minute)
	f.rg.compacted["sid-designer"] = *f.now
	f.rg.ended = map[string]bool{"sid-designer": true}

	// No compact hook runs. In particular no RecordTagTold after the boundary.
	f.s.deliverInbox("designer", *f.now)
	assert.Empty(t, p.raw, "old context's tag record must not authorize delivery after a failed compact hook")
	assert.Empty(t, f.tm.typed["designer"])
	assert.Equal(t, []string{"[dispatcher] look at T-1"}, f.s.State.Role("designer").Inbox)

	// The hook of a compaction after it tells the new context: the line goes.
	*f.now = f.now.Add(time.Minute)
	require.NoError(t, f.s.RecordTagTold("designer", "sid-designer", "compact"))
	f.rg.compacted["sid-designer"] = f.now.Add(500 * time.Millisecond) // its boundary, written after the hook ran
	f.rg.compactTook = map[string]time.Duration{"sid-designer": 12 * time.Second}
	*f.now = f.now.Add(time.Second)
	f.s.deliverInbox("designer", *f.now)

	tag := f.s.State.Role("designer").Tag
	assert.Equal(t, []string{tagMark(tag) + " [dispatcher] look at T-1"}, p.raw, "told by its compact hook: it goes")
}

// What makes a record evidence after a compaction, manual or Claude Code's own (one boundary for both): only the hook
// of that compaction, which runs before its boundary is written. Seen stale once, a record stays so.
func TestCompactionTagEvidence(t *testing.T) {
	compact := func(f fix, took time.Duration) {
		*f.now = f.now.Add(time.Minute)
		f.rg.compacted["sid-designer"] = *f.now
		f.rg.compactTook = map[string]time.Duration{"sid-designer": took}
		*f.now = f.now.Add(time.Second)
	}

	t.Run("the hook ran before its boundary", func(t *testing.T) {
		f, p := untoldFixture(t)
		tellTag(t, f, "designer")
		*f.now = f.now.Add(time.Minute)
		require.NoError(t, f.s.RecordTagTold("designer", "sid-designer", "compact"))
		f.rg.compacted["sid-designer"] = f.now.Add(2 * time.Second) // a boundary that does not say how long it took

		*f.now = f.now.Add(3 * time.Second)
		f.s.deliverInbox("designer", *f.now)
		assert.Len(t, p.raw, 1)
	})

	t.Run("an earlier compaction's hook", func(t *testing.T) {
		f, p := untoldFixture(t)
		tellTag(t, f, "designer")
		compact(f, 12*time.Second)
		require.NoError(t, f.s.RecordTagTold("designer", "sid-designer", "compact")) // the first compaction told it

		compact(f, 12*time.Second) // the second's hook failed
		f.s.deliverInbox("designer", *f.now)
		assert.Empty(t, p.raw, "told before this compaction began: held")

		r, err := f.s.Role("designer")
		require.NoError(t, err)
		assert.Contains(t, f.s.hooksNote("designer", r, *f.now), "was not told its start's tag", "the dispatcher is told")
	})

	t.Run("revoked once seen", func(t *testing.T) {
		f, p := untoldFixture(t)
		tellTag(t, f, "designer")
		compact(f, 12*time.Second)
		f.s.deliverInbox("designer", *f.now)
		require.Empty(t, p.raw)
		assert.True(t, f.ev.has("designer", "tag-untold"))

		delete(f.rg.compacted, "sid-designer") // the boundary is out of the part of the transcript read
		f.s.deliverInbox("designer", *f.now)
		assert.Empty(t, p.raw, "still held")

		*f.now = f.now.Add(time.Minute)
		require.NoError(t, f.s.RecordTagTold("designer", "sid-designer", "resume"))
		f.s.deliverInbox("designer", *f.now)
		assert.Len(t, p.raw, 1, "a hook told the context it has now")
	})

	t.Run("a command line that named the tag", func(t *testing.T) {
		f, p := untoldFixture(t)
		f.rg.byPID[f.tm.up["designer"]].PID = f.tm.up["designer"]

		tag := f.s.State.Role("designer").Tag
		f.s.ProcArgs = func(int) (string, error) { return "claude '[zmina] … `" + tagMark(tag) + "` …'", nil }

		r, err := f.s.Role("designer")
		require.NoError(t, err)
		require.True(t, f.s.tagKnown("designer", r, f.s.session("designer")), "an earlier zmina's start: its command line is its evidence")
		assert.FileExists(t, f.s.Crew.Layout().HookTag("designer"))

		compact(f, 12*time.Second)
		f.s.tagAsked = nil // another run asks again
		f.s.deliverInbox("designer", *f.now)
		assert.Empty(t, p.raw, "compacted, the boot line that named it may be gone: held")
	})

	// A transcript longer than the end Last reads hides a compaction older than it: the command line is evidence only
	// once the whole transcript shows none.
	t.Run("a command line before a compaction out of the part read", func(t *testing.T) {
		for _, ever := range []bool{true, false} {
			t.Run(fmt.Sprint("compacted=", ever), func(t *testing.T) {
				f, p := untoldFixture(t)
				f.rg.byPID[f.tm.up["designer"]].PID = f.tm.up["designer"]
				f.rg.cut = map[string]bool{"sid-designer": true}
				f.rg.everCompacted = map[string]bool{"sid-designer": ever}

				tag := f.s.State.Role("designer").Tag
				f.s.ProcArgs = func(int) (string, error) { return "claude '[zmina] … `" + tagMark(tag) + "` …'", nil }

				f.s.deliverInbox("designer", *f.now)
				if ever {
					assert.Empty(t, p.raw, "compacted before the part read: the boot line may be gone")
					assert.NoFileExists(t, f.s.Crew.Layout().HookTag("designer"))

					return
				}

				assert.Len(t, p.raw, 1, "never compacted: the command line is its evidence")
			})
		}
	})

	t.Run("a command line after a compaction", func(t *testing.T) {
		f, p := untoldFixture(t)
		f.rg.byPID[f.tm.up["designer"]].PID = f.tm.up["designer"]

		tag := f.s.State.Role("designer").Tag
		f.s.ProcArgs = func(int) (string, error) { return "claude '[zmina] … `" + tagMark(tag) + "` …'", nil }
		compact(f, 12*time.Second)
		f.s.deliverInbox("designer", *f.now)
		assert.Empty(t, p.raw, "the boot line may be gone: no evidence")
	})
}

// The owner's own line goes through the tag hold, at the head of the queue or behind the work it holds, and alone.
func TestReviewOwnerChatBypassesTagHold(t *testing.T) {
	for _, behind := range []bool{false, true} {
		t.Run(fmt.Sprint("behind=", behind), func(t *testing.T) {
			f, p := untoldFixture(t)
			rs := f.s.State.Role("designer")

			if !behind {
				rs.Inbox = nil
			}

			owner := "[zmina chat abcdefab-1234-1234-1234-123456789abc] repair your hook"
			rs.ChatReceipts = append(rs.ChatReceipts, chat.Receipt{ID: "abcdefab-1234-1234-1234-123456789abc", Line: owner, At: *f.now})
			require.NoError(t, f.s.QueueOwner("designer", owner))

			f.s.deliverInbox("designer", *f.now)
			assert.Equal(t, []string{owner}, f.tm.typed["designer"], "owner must be able to repair a held seat with work already queued")
			assert.Empty(t, p.raw)

			if behind {
				assert.Equal(t, []string{"[dispatcher] look at T-1"}, rs.Inbox, "the work stays held")
			}
		})
	}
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

// A first compaction's hook told the context; a second compaction began a second after it and its hook never ran. The
// first hook's record answers the first compaction, whose boundary is the one before the latest: with the time the latest
// took or without it, the record is no evidence for the context the second left.
func TestRound3PreviousCompactHookInsideLead(t *testing.T) {
	for _, took := range []time.Duration{0, 3 * time.Second} {
		t.Run(fmt.Sprint(took), func(t *testing.T) {
			f, p := untoldFixture(t)
			require.NoError(t, f.s.RecordTagTold("designer", "sid-designer", "compact"))
			firstHook := *f.now
			// The first compaction's boundary, written just after its hook ran.
			f.rg.compacted["sid-designer"] = firstHook.Add(100 * time.Millisecond)
			// A second manual compaction starts 1s after the first hook, takes 3s, and never runs its own hook. It ends 4s
			// after the first hook; the boundary before it, the first's, is read with it.
			f.rg.prevCompacted = map[string]time.Time{"sid-designer": f.rg.compacted["sid-designer"]}
			f.rg.compacted["sid-designer"] = firstHook.Add(4 * time.Second)
			f.rg.compactTook = map[string]time.Duration{"sid-designer": took}
			*f.now = firstHook.Add(5 * time.Second)
			f.s.deliverInbox("designer", *f.now)
			assert.Empty(t, p.raw, "an earlier compaction's hook must not release a failed later compaction")
			assert.NotEmpty(t, f.s.State.Role("designer").Inbox)
		})
	}
}

// Which compaction a compact hook's record answers, by what is read of the transcript: the boundary the hook saw, the one
// before the latest, the time the latest took, and whether the transcript was read whole.
func TestTagFreshByCompaction(t *testing.T) {
	b0 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	b1 := b0.Add(10 * time.Minute)
	hook := b1.Add(-2 * time.Second) // the hook of the compaction b1 ends, which saw b0

	for _, c := range []struct {
		name string
		rec  tagRecord
		turn registry.Turn
		want bool
	}{
		{"no compaction read", tagRecord{At: b0}, registry.Turn{}, true},
		{"made after the latest", tagRecord{At: b1.Add(time.Second)}, registry.Turn{Compacted: b1}, true},
		{"a start's record before it", tagRecord{At: hook, Source: "startup"}, registry.Turn{Compacted: b1, CompactTook: time.Minute}, false},
		{"its hook, inside its time", tagRecord{At: hook, Source: "compact", Prior: b0}, registry.Turn{Compacted: b1, CompactTook: time.Minute, Cut: true}, true},
		{"its hook, the one before read", tagRecord{At: hook, Source: "compact", Prior: b0}, registry.Turn{Compacted: b1, PrevCompacted: b0, CompactTook: time.Minute}, true},
		{"before its time", tagRecord{At: b1.Add(-2 * time.Minute), Source: "compact", Prior: b0}, registry.Turn{Compacted: b1, CompactTook: time.Minute, Cut: true}, false},
		{"the hook saw another boundary", tagRecord{At: hook, Source: "compact", Prior: b0.Add(-time.Hour)}, registry.Turn{Compacted: b1, PrevCompacted: b0, CompactTook: time.Minute}, false},
		{"no time, the one before read", tagRecord{At: hook, Source: "compact", Prior: b0}, registry.Turn{Compacted: b1, PrevCompacted: b0}, true},
		{"no time, the first, read whole", tagRecord{At: hook, Source: "compact"}, registry.Turn{Compacted: b1}, true},
		{"no time, the one before not read", tagRecord{At: hook, Source: "compact", Prior: b0}, registry.Turn{Compacted: b1, Cut: true}, false},
		{"no time, none seen, read in part", tagRecord{At: hook, Source: "compact"}, registry.Turn{Compacted: b1, Cut: true}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, tagFresh(c.rec, c.turn))
		})
	}
}

// fsx's crash-test seam gives an exact cross-process interleaving: the ticker stages the stale copy of a record, the
// hook commits a fresh record, the ticker commits the copy. The fresh record is what the next pass reads.
func TestRound3RevocationMustNotOverwriteFreshHook(t *testing.T) {
	f, _ := untoldFixture(t)
	tellTag(t, f, "designer")
	*f.now = f.now.Add(time.Minute)
	f.rg.compacted["sid-designer"] = *f.now
	*f.now = f.now.Add(time.Second)
	l := f.s.Crew.Layout()
	hookRan := false
	old := fsx.BeforeCommit
	t.Cleanup(func() { fsx.BeforeCommit = old })
	fsx.BeforeCommit = func(tmp, path string) {
		if path != l.HookTagStale("designer") || hookRan {
			return
		}
		hookRan = true
		require.NoError(t, f.s.RecordTagTold("designer", "sid-designer", "compact"))
		var fresh tagRecord
		require.True(t, readRecord(l.HookTag("designer"), &fresh))
		require.Equal(t, *f.now, fresh.At, "the hook committed before the ticker's rename")
	}
	r, err := f.s.Role("designer")
	require.NoError(t, err)
	assert.False(t, f.s.tagKnown("designer", r, f.s.session("designer")), "the record the ticker read is stale")
	require.True(t, hookRan)
	var after tagRecord
	require.True(t, readRecord(l.HookTag("designer"), &after))
	assert.Equal(t, *f.now, after.At, "the stale copy must not write over a successful fresh hook")
	assert.True(t, f.s.tagKnown("designer", r, f.s.session("designer")), "fresh hook must release the hold on the next pass")
}

// A receipt names the owner's words, not the line: a peer's card of the same words as a line the owner once sent does
// not pass the tag hold. With no receipt it is held as any line.
func TestRound3PeerCannotReuseOwnerReceipt(t *testing.T) {
	for _, receipt := range []bool{false, true} {
		t.Run(fmt.Sprint("receipt=", receipt), func(t *testing.T) {
			f, p := untoldFixture(t)
			rs := f.s.State.Role("designer")
			rs.Inbox = nil
			line := "[zmina chat abcdefab-1234-1234-1234-123456789abc] repair your hook"
			if receipt {
				rs.ChatReceipts = append(rs.ChatReceipts, chat.Receipt{ID: "abcdefab-1234-1234-1234-123456789abc", Line: line, At: *f.now})
			}
			require.NoError(t, f.s.QueueFrom("designer", line, Facts{From: "developer"}))
			require.Equal(t, -1, f.s.ownerLine("designer"), "peer card is not the owner's queued line")
			f.s.deliverInbox("designer", *f.now)
			assert.Empty(t, f.tm.typed["designer"], "peer must not pass tag hold using owner's historical receipt")
			assert.Empty(t, p.raw)
			assert.Equal(t, []string{line}, rs.Inbox)
		})
	}
}

// zmina doctor's list of roles held for their tag: a role past its boot that was not told it, with its waiting lines; not
// one still in its boot, nor one told.
func TestTagHoldsNameHeldRoles(t *testing.T) {
	f, _ := untoldFixture(t)
	assert.Equal(t, []TagHold{{Role: "designer", Waiting: 1}}, f.s.TagHolds(*f.now))

	f.s.State.Role("designer").Booted = time.Time{}
	assert.Empty(t, f.s.TagHolds(f.s.State.Role("designer").Started), "in its boot the hook may yet tell it")

	tellTag(t, f, "designer")
	assert.Empty(t, f.s.TagHolds(*f.now), "told")
}

// After an upgrade: an earlier zmina wrote an argv record from the end of the transcript alone. Read from its start, a
// transcript with an older compaction makes it no evidence for good, held and named by doctor; one without lets the
// lines go, and each later read goes on from where the last ended.
func TestEarlierArgvRecordIsCheckedWhole(t *testing.T) {
	for _, ever := range []bool{true, false} {
		t.Run(fmt.Sprint("compacted=", ever), func(t *testing.T) {
			f, p := untoldFixture(t)
			var reads []int64
			f.rg.cut = map[string]bool{"sid-designer": true}
			f.rg.everCompacted = map[string]bool{"sid-designer": ever}
			f.rg.size = map[string]int64{"sid-designer": 5000}
			f.rg.everRead = func(from int64) { reads = append(reads, from) }

			l := f.s.Crew.Layout()
			old := tagRecord{SessionID: "sid-designer", Tag: tagDigest(f.s.State.Role("designer").Tag),
				At: f.now.Add(-time.Hour), Source: sourceArgv} // no Clean: an earlier zmina's
			require.NoError(t, writeRecord(l, l.HookTag("designer"), old))

			holds := f.s.TagHolds(*f.now)
			f.s.deliverInbox("designer", *f.now)
			f.s.deliverInbox("designer", *f.now)

			if ever {
				assert.Equal(t, []TagHold{{Role: "designer", Waiting: 1}}, holds, "doctor names it")
				assert.Empty(t, p.raw, "held")
				assert.Equal(t, []string{"[dispatcher] look at T-1"}, f.s.State.Role("designer").Inbox)
				assert.FileExists(t, l.HookTagStale("designer"), "kept stale: not read again")
				assert.Equal(t, []int64{0}, reads)

				return
			}

			assert.Empty(t, holds)
			assert.Len(t, p.raw, 1, "never compacted: the record stands")
			require.NotEmpty(t, reads)
			assert.Equal(t, int64(0), reads[0], "read from its start")
			assert.Equal(t, slices.Repeat([]int64{5000}, len(reads)-1), reads[1:], "then from where the last read ended")
		})
	}

	t.Run("a record of this build is read on from where it was clean", func(t *testing.T) {
		f, p := untoldFixture(t)
		var reads []int64
		f.rg.cut = map[string]bool{"sid-designer": true}
		f.rg.size = map[string]int64{"sid-designer": 5000}
		f.rg.everRead = func(from int64) { reads = append(reads, from) }

		l := f.s.Crew.Layout()
		require.NoError(t, writeRecord(l, l.HookTag("designer"), tagRecord{SessionID: "sid-designer",
			Tag: tagDigest(f.s.State.Role("designer").Tag), At: f.now.Add(-time.Hour), Source: sourceArgv, Clean: 4096}))

		f.s.deliverInbox("designer", *f.now)
		assert.Len(t, p.raw, 1)
		require.NotEmpty(t, reads)
		assert.Equal(t, int64(4096), reads[0], "not the part it was made on")
	})

	// A record found clean once is no evidence for the rest of the run: a compaction whose hook failed, past the end Last
	// reads by the next pass, is found in what was written since.
	t.Run("a record read clean is read again", func(t *testing.T) {
		f, p := untoldFixture(t)
		f.rg.cut = map[string]bool{"sid-designer": true}

		l := f.s.Crew.Layout()
		require.NoError(t, writeRecord(l, l.HookTag("designer"), tagRecord{SessionID: "sid-designer",
			Tag: tagDigest(f.s.State.Role("designer").Tag), At: f.now.Add(-time.Hour), Source: sourceArgv}))

		f.s.deliverInbox("designer", *f.now)
		require.Len(t, p.raw, 1)
		p.showAll()

		*f.now = f.now.Add(time.Minute)
		f.rg.everCompacted = map[string]bool{"sid-designer": true}
		require.NoError(t, f.s.Queue("designer", "[dispatcher] after compaction"))

		r, err := f.s.Role("designer")
		require.NoError(t, err)
		assert.False(t, f.s.tagKnown("designer", r, f.s.session("designer")))
		assert.FileExists(t, l.HookTagStale("designer"), "kept stale")
	})
}

// A command line's record proves only that no compaction came before it was made. One whose hook fails afterwards and
// whose boundary falls out of the end Last reads before the next pass leaves the lines held, named by doctor, and queued.
func TestArgvRecordDoesNotOutliveAHiddenCompaction(t *testing.T) {
	f, p := untoldFixture(t)
	f.rg.byPID[f.tm.up["designer"]].PID = f.tm.up["designer"]
	f.rg.cut = map[string]bool{"sid-designer": true}
	f.rg.size = map[string]int64{"sid-designer": 3 << 20}

	tag := f.s.State.Role("designer").Tag
	f.s.ProcArgs = func(int) (string, error) { return "claude '[zmina] `" + tagMark(tag) + "`'", nil }

	// Never compacted: the start's command line is the evidence, recorded with how far the transcript was read clean.
	f.s.deliverInbox("designer", *f.now)
	require.Len(t, p.raw, 1)
	p.showAll()

	l := f.s.Crew.Layout()
	var rec tagRecord
	require.True(t, readRecord(l.HookTag("designer"), &rec))
	require.Equal(t, sourceArgv, rec.Source)
	require.Equal(t, int64(3<<20), rec.Clean)

	// A compaction whose hook failed, and over a mebibyte written after its boundary before the next pass.
	*f.now = f.now.Add(time.Minute)
	f.rg.everCompacted = map[string]bool{"sid-designer": true}
	require.NoError(t, f.s.Queue("designer", "[dispatcher] after compaction"))

	holds := f.s.TagHolds(*f.now)
	f.s.deliverInbox("designer", *f.now)
	f.s.deliverInbox("designer", *f.now)

	assert.Equal(t, []TagHold{{Role: "designer", Waiting: 1}}, holds, "doctor names it")
	assert.Len(t, p.raw, 1, "no line until the new context is told its tag")
	assert.Equal(t, []string{"[dispatcher] after compaction"}, f.s.State.Role("designer").Inbox, "queued")
	assert.FileExists(t, l.HookTagStale("designer"), "kept stale")
}
