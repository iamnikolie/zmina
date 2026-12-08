package shift

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/chat"
	"github.com/iamnikolie/zmina/internal/peer"
)

// sayOnce queues a line to the role, posts it and lets its conversation show it, so the next can go.
func sayOnce(t *testing.T, f fix, p *fakePeer, role, line string) {
	t.Helper()

	require.NoError(t, f.s.Queue(role, line))
	*f.now = f.now.Add(time.Minute)
	require.NotEmpty(t, f.s.deliverInbox(role, *f.now), "posted: %s", line)
	p.showAll()
	*f.now = f.now.Add(time.Minute)
	f.s.deliverInbox(role, *f.now)
}

// Claude Code drops a peer message identical to the one before it from the same sender, and zmina sends them all: a
// line said again to the same session (a hand-off refreshed, a nudge, a signal again) must not be the same text.
func TestNativeLineSaidAgainIsNeverTheSameText(t *testing.T) {
	f, p := nativeFixture(t, crewYAML)
	allHooked(f)
	require.NoError(t, f.s.Up("designer"))
	f.status("designer", "idle", *f.now)
	*f.now = f.now.Add(3 * time.Minute)
	tag := tagMark(f.s.State.Role("designer").Tag)

	const line = "[zmina T-1] handoff to designer: look at the cards"

	sayOnce(t, f, p, "designer", line)
	sayOnce(t, f, p, "designer", line)
	sayOnce(t, f, p, "designer", line)
	require.Len(t, p.raw, 3)
	assert.Equal(t, tag+" "+line, p.raw[0], "the first goes as it is")
	assert.Equal(t, tag+" [again 2] "+line, p.raw[1])
	assert.Equal(t, tag+" [again 3] "+line, p.raw[2])
	assert.NotEqual(t, p.raw[0], p.raw[1])

	assert.Equal(t, 3, f.s.State.Role("designer").LastPost.N)

	// Another line between them: the one before is not the same, so it goes as it is.
	sayOnce(t, f, p, "designer", "[dispatcher] something else")
	sayOnce(t, f, p, "designer", line)
	assert.Equal(t, tag+" "+line, p.raw[len(p.raw)-1])

	// A post that did not reach the session does not count: the one that does is the second the session sees.
	p.err = peer.ErrUnavailable
	require.NoError(t, f.s.Queue("designer", line))
	*f.now = f.now.Add(time.Minute)
	assert.Empty(t, f.s.deliverInbox("designer", *f.now), "kept in the queue for the next try")
	p.err = nil
	*f.now = f.now.Add(10 * time.Minute)
	require.NotEmpty(t, f.s.deliverInbox("designer", *f.now))
	assert.Equal(t, tag+" [again 2] "+line, p.raw[len(p.raw)-1])
	p.showAll()
	*f.now = f.now.Add(time.Minute)
	f.s.deliverInbox("designer", *f.now)

	// A new conversation never saw the one before: the same line goes to it as it is.
	f.rg.byPID[f.tm.up["designer"]].SessionID = "sid-designer-2"
	sayOnce(t, f, p, "designer", line)
	assert.Equal(t, tag+" "+line, p.raw[len(p.raw)-1])
	assert.Equal(t, 1, f.s.State.Role("designer").LastPost.N)
}

func TestAgainMarkIsTakenOffWithTheTag(t *testing.T) {
	const tagged = "[zmina:abcdefghijk2] [again 2] "

	m := chat.Normalize(chat.Message{Role: "user", Text: tagged + chat.Prefix("0123456789abcdef") + "hello"})
	assert.Equal(t, "hello", m.Text)
	assert.Equal(t, "web:0123456789abcdef", m.ID)
	assert.True(t, m.Peer)

	assert.Empty(t, againMark(1))
	assert.Equal(t, "[again 4] ", againMark(4))
}
