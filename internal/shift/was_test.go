package shift

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/registry"
)

// What the state keeps under an old name is the role's: its entry, its instances', the acks it waits on.
func TestFoldWasMovesTheOldNamesState(t *testing.T) {
	st := NewState()
	st.Roles["dev-beta"] = &RoleState{LastSession: "conv-1", LastRuntime: "claude", Inbox: []string{"queued"}}
	st.Roles["dev-beta#2"] = &RoleState{Instance: true, LastSession: "conv-2"}
	st.Roles["ops"] = &RoleState{LastSession: "conv-ops"}
	st.Acks = map[string]*Ack{"S-1": {ID: "S-1", Role: "dev-beta", Text: "x"}, "S-2": {ID: "S-2", Role: "ops", Text: "y"}}

	assert.Equal(t, []WasLines{{Old: "dev-beta", Role: "dev", Lines: []string{"queued"}}}, st.FoldWas(map[string]string{"dev-beta": "dev"}),
		"the queued lines come back for the shift to queue with their cards")

	assert.Equal(t, &RoleState{LastSession: "conv-1", LastRuntime: "claude"}, st.Roles["dev"])
	assert.Equal(t, "conv-2", st.Roles["dev#2"].LastSession)
	assert.NotContains(t, st.Roles, "dev-beta")
	assert.NotContains(t, st.Roles, "dev-beta#2")
	assert.Equal(t, "conv-ops", st.Roles["ops"].LastSession)
	assert.Equal(t, "dev", st.Acks["S-1"].Role)
	assert.Equal(t, "ops", st.Acks["S-2"].Role)

	assert.Empty(t, st.FoldWas(map[string]string{"dev-beta": "dev"}), "once folded, nothing is left to fold")
	assert.Equal(t, "dev", st.Acks["S-1"].Role)
}

// With an entry of its own, the role keeps it; the old name's failed lines and tasks join it, its queued lines come back
// to be queued, and the conversation started last is the one resumed.
func TestFoldWasJoinsAnEntryOfTheRole(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	fold := func(own, old time.Time) *RoleState {
		st := NewState()
		st.Roles["dev"] = &RoleState{Started: own, LastSession: "conv-own", Inbox: []string{"a"}, Unstarted: []string{"T-1"}, Held: true}
		st.Roles["dev-beta"] = &RoleState{Started: old, LastSession: "conv-old", LastDir: "/w", Inbox: []string{"b"},
			Failed: []Failed{{Line: "f"}}, Unstarted: []string{"T-1", "T-2"}}
		require.Equal(t, []WasLines{{Old: "dev-beta", Role: "dev", Lines: []string{"b"}}}, st.FoldWas(map[string]string{"dev-beta": "dev"}))
		require.NotContains(t, st.Roles, "dev-beta")

		return st.Roles["dev"]
	}

	got := fold(at, at.Add(time.Hour))
	assert.Equal(t, []string{"a"}, got.Inbox, "the old name's line is not in the queue without its card")
	assert.Equal(t, []Failed{{Line: "f"}}, got.Failed)
	assert.Equal(t, []string{"T-1", "T-2"}, got.Unstarted)
	assert.True(t, got.Held, "the role's own entry stays")
	assert.Equal(t, "conv-old", got.LastSession, "the old name ran last")
	assert.Equal(t, "/w", got.LastDir)

	got = fold(at.Add(time.Hour), at)
	assert.Equal(t, "conv-own", got.LastSession, "the role ran last")
}

// A state without old names, or a crew without any, is left as it is.
func TestFoldWasWithoutOldNames(t *testing.T) {
	st := NewState()
	st.Roles["dev-beta"] = &RoleState{LastSession: "conv-1"}

	assert.Nil(t, st.FoldWas(nil))
	assert.Nil(t, st.FoldWas(map[string]string{"other": "dev"}))
	assert.Equal(t, "conv-1", st.Roles["dev-beta"].LastSession)
}

// The rotation records of an old name become the role's: renamed when the role has none, joined after the role's own
// when it has. The delivery's files stay where they are: a card is made for one role's name.
func TestFoldWasFiles(t *testing.T) {
	f := fixtureWith(t, crewYAML+"  dev:\n    was: [dev-beta]\n")
	l := f.s.Crew.Layout()

	put := func(path, body string) {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	}
	read := func(path string) string {
		raw, err := os.ReadFile(path)
		require.NoError(t, err)

		return string(raw)
	}

	put(l.DeliveryCards("dev-beta"), `{"old":1}`)
	put(l.Rotations("dev-beta"), "{\"old\":1}\n")
	put(l.Rotations("dev"), "{\"own\":1}")
	put(l.Rotations("dev-beta#2"), "{\"n\":2}\n")
	put(l.Rotations("designer"), "{\"other\":1}\n")

	f.s.FoldWasFiles()

	assert.Equal(t, "{\"own\":1}\n{\"old\":1}\n", read(l.Rotations("dev")), "joined after the role's own, a line each")
	assert.NoFileExists(t, l.Rotations("dev-beta"))
	assert.Equal(t, "{\"n\":2}\n", read(l.Rotations("dev#2")))
	assert.NoFileExists(t, l.Rotations("dev-beta#2"))
	assert.Equal(t, "{\"other\":1}\n", read(l.Rotations("designer")))
	assert.Equal(t, `{"old":1}`, read(l.DeliveryCards("dev-beta")), "the delivery is left to retention")
	assert.NoFileExists(t, l.DeliveryCards("dev"))
	assert.True(t, f.ev.has("dev", "was"), "what was moved is in the log")
}

// The old name's queued lines are queued for the role behind its own, each with a card that keeps who wrote it and its
// task; a line without a card of the old name's is zmina's.
func TestFoldWasQueuesTheOldNamesLines(t *testing.T) {
	f := fixtureWith(t, crewYAML+"  dev:\n    was: [dev-beta]\n")

	f.s.cardNew("dev-beta", "from ops", Facts{From: "ops", Task: "T-9"})
	f.s.FlushCards()
	f.s.cards = nil

	f.s.State.Roles["dev"] = &RoleState{}
	require.NoError(t, f.s.Queue("dev", "own"))
	f.s.State.Roles["dev-beta"] = &RoleState{Inbox: []string{"from ops", "bare"}}

	f.s.FoldWas()
	f.s.FlushCards()

	assert.Equal(t, []string{"own", "from ops", "bare"}, f.s.State.Role("dev").Inbox)
	assert.NotContains(t, f.s.State.Roles, "dev-beta")

	c := cardOn(t, f, "dev", "from ops")
	assert.Equal(t, "ops", c.From)
	assert.Equal(t, "T-9", c.Task)
	assert.Equal(t, "zmina", cardOn(t, f, "dev", "bare").From)
	assert.True(t, f.ev.has("dev", "was"))
}

// Old names reach the role: a line queued to one waits in the role's queue, and up by the old name resumes the
// conversation the state kept under it.
func TestOldNameReachesTheRole(t *testing.T) {
	f := fixtureWith(t, crewYAML+"  dev:\n    was: [dev-beta]\n")
	f.s.State.Roles["dev-beta"] = &RoleState{LastSession: "conv-old", LastRuntime: "claude"}
	f.s.FoldWas()

	require.NoError(t, f.s.Queue("dev-beta", "hello"))
	assert.Equal(t, []string{"hello"}, f.s.State.Role("dev").Inbox)
	assert.NotContains(t, f.s.State.Roles, "dev-beta")

	r, err := f.s.Role("dev-beta")
	require.NoError(t, err)
	assert.Equal(t, "dev", r.Name)

	require.NoError(t, f.s.UpWith("dev-beta", UpOptions{Resume: "last"}))
	assert.Contains(t, f.tm.argv["dev"], "conv-old")
	assert.NotContains(t, f.tm.argv, "dev-beta")
}

// The conversation a fold carried to the role is resumed by its next start, with no resume asked and no resume: always;
// that start takes the mark. A conversation of the role's own, carried by nothing, follows the role's policy.
func TestFoldWasCarriedConversationIsResumedByPlainUp(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

	for _, own := range []bool{false, true} {
		f := fixtureWith(t, crewYAML+"  dev:\n    was: [dev-beta]\n")
		if own {
			f.s.State.Roles["dev"] = &RoleState{Started: at, LastSession: "conv-own", LastRuntime: "claude"}
		}

		f.s.State.Roles["dev-beta"] = &RoleState{Started: at.Add(time.Hour), LastSession: "conv-old", LastRuntime: "claude"}
		f.s.FoldWas()
		require.FileExists(t, f.s.Crew.Layout().DeliveryCarried("dev"))

		require.NoError(t, f.s.Up("dev"))
		assert.Contains(t, f.tm.argv["dev"], "--resume", "own entry: %v", own)
		assert.Contains(t, f.tm.argv["dev"], "conv-old", "own entry: %v", own)
		assert.NoFileExists(t, f.s.Crew.Layout().DeliveryCarried("dev"), "the start took it")
	}

	f := fixtureWith(t, crewYAML+"  dev:\n    was: [dev-beta]\n")
	f.s.State.Roles["dev"] = &RoleState{Started: at.Add(time.Hour), LastSession: "conv-own", LastRuntime: "claude"}
	f.s.State.Roles["dev-beta"] = &RoleState{Started: at, LastSession: "conv-old", LastRuntime: "claude"}
	f.s.FoldWas()
	assert.NoFileExists(t, f.s.Crew.Layout().DeliveryCarried("dev"), "the role ran last: nothing was carried")

	require.NoError(t, f.s.Up("dev"))
	assert.NotContains(t, f.tm.argv["dev"], "--resume", "the role's own conversation: its policy starts fresh")
}

// What an old name had in flight is not lost when the role has an entry of its own: with the old name's session gone, a
// post its conversation never showed comes back to the role's queue and a typed line that may have landed is kept as
// failed, needing attention, as for any session that ended.
func TestFoldWasSettlesWhatTheOldNameHadInFlight(t *testing.T) {
	for _, own := range []bool{false, true} {
		f, _ := nativeFixture(t, crewYAML+"  dev:\n    was: [dev-beta]\n")
		if own {
			f.s.State.Roles["dev"] = &RoleState{LastSession: "conv-own", LastRuntime: "claude"}
		}

		f.s.State.Roles["dev-beta"] = &RoleState{LastSession: "conv-old", LastRuntime: "claude",
			Sent:   &Sent{Line: "[ops] check the build", At: *f.now},
			Posted: []Posted{{Line: "[ops] look at T-2", MsgID: "m-1", Session: "conv-old", At: *f.now}}}
		*f.now = f.now.Add(time.Minute)

		f.s.FoldWas()

		require.NotContains(t, f.s.State.Roles, "dev-beta")
		rs := f.s.State.Role("dev")
		assert.Contains(t, rs.Inbox, "[ops] look at T-2", "own entry: %v", own)
		require.Len(t, rs.Failed, 1, "own entry: %v", own)
		assert.Equal(t, "[ops] check the build", rs.Failed[0].Line)
		assert.Equal(t, UnclearEnded, rs.Failed[0].Error)
		assert.Nil(t, rs.Sent)
		assert.Empty(t, rs.Posted)
	}
}

// A fold that settles nothing (the old name's session still runs) keeps what the old name had in flight in the role's
// entry: its posts, followed by their own session, and its typed line as failed, needing attention.
func TestFoldWasKeepsWhatItDoesNotSettle(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	st := NewState()
	st.Roles["dev"] = &RoleState{Sent: &Sent{Line: "own", At: at}, Posted: []Posted{{Line: "p-own", MsgID: "m-0", Session: "conv-own"}}}
	st.Roles["dev-beta"] = &RoleState{Sent: &Sent{Line: "typed", At: at, IDs: []string{"S-1"}},
		Posted: []Posted{{Line: "p-old", MsgID: "m-1", Session: "conv-old"}}}

	st.FoldWas(map[string]string{"dev-beta": "dev"})

	got := st.Roles["dev"]
	assert.Equal(t, "own", got.Sent.Line, "the role's own typed line stays its")
	assert.Equal(t, []Posted{{Line: "p-own", MsgID: "m-0", Session: "conv-own"}, {Line: "p-old", MsgID: "m-1", Session: "conv-old"}}, got.Posted)
	assert.Equal(t, []Failed{{Line: "typed", Error: UnclearEnded, At: at, IDs: []string{"S-1"}}}, got.Failed)
}

// A Codex post of an old name is settled against the old name's own bridge inbox, keyed by the session it ran under (the
// one its last start recorded, else the default): one its bridge took is done and never queued again, one still waiting
// there is taken out and queued for the role once, so no bridge runs it a second time. With and without an entry of the
// role's own.
func TestFoldWasSettlesACodexPostInTheOldNamesInbox(t *testing.T) {
	for _, own := range []bool{false, true} {
		for _, title := range []string{"", "acme-dev-old"} {
			f := fixtureWith(t, crewYAML+"  dev:\n    runtime: codex\n    was: [dev-beta]\n")
			f.s.CodexInbox = codex.Inbox{}

			session := title
			if session == "" {
				session = f.s.Crew.Prefix + "dev-beta"
			}

			dir := codex.InboxDir(filepath.Join(f.s.Crew.StateDir(), "codex"), session)
			require.NoError(t, os.MkdirAll(filepath.Join(dir, "taken"), 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "taken", "m-1"), []byte("taken"), 0o600))

			waiting, err := codex.Inbox{}.Post("", &registry.Session{Inbox: dir}, "[ops] deploy the site")
			require.NoError(t, err)

			if own {
				f.s.State.Roles["dev"] = &RoleState{}
			}

			f.s.State.Roles["dev-beta"] = &RoleState{LastSession: "thread-old", LastRuntime: "codex", Title: title,
				Posted: []Posted{
					{Line: "[ops] carry out the job", MsgID: "m-1", Session: "thread-old", At: *f.now},
					{Line: "[ops] deploy the site", MsgID: waiting, Session: "thread-old", At: *f.now},
				}}

			f.s.FoldWas()

			what := fmt.Sprintf("own entry %v, title %q", own, title)
			rs := f.s.State.Role("dev")
			assert.Equal(t, []string{"[ops] deploy the site"}, rs.Inbox, "a taken post is never queued again, an untaken one once: %s", what)
			assert.Empty(t, rs.Posted, what)
			assert.False(t, codex.Inbox{}.Waiting(dir, waiting), "the untaken file is out of the old inbox: %s", what)
		}
	}
}
