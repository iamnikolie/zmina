package shift

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
)

// A role whose conversation is long and that no restart will shorten is told of to the owner, once a conversation,
// answered or not. One whose restart is still to come is not.
func TestLongConversationIsToldToTheOwnerOnce(t *testing.T) {
	f := restarting(t, "", 300_000, time.Minute)
	store := &asks.Store{Dir: f.s.Crew.Layout().Asks()}
	f.s.Asks = store

	r, err := f.s.Role("designer")
	require.NoError(t, err)

	held := []string{"T-1"}

	assert.Empty(t, f.s.longTalk("designer", r, *f.now, held), "its restart is still to come")
	assert.Empty(t, store.Pending())

	// The restart of this conversation was called off: nothing shortens it now.
	f.s.State.Role("designer").RestartGaveUp = "sid-designer"

	line := f.s.longTalk("designer", r, *f.now, held)
	assert.Contains(t, line, "designer: a long conversation (300k): told the owner (A-1)")

	open := store.Pending()
	require.Len(t, open, 1)
	assert.Equal(t, "designer: a long conversation, 300k", open[0].Title)
	assert.Contains(t, open[0].Text, "zmina restart designer --fresh")

	assert.Empty(t, f.s.longTalk("designer", r, *f.now, held), "said once")

	_, err = store.Close("A-1", asks.Ignored, "", *f.now)
	require.NoError(t, err)
	assert.Empty(t, f.s.longTalk("designer", r, *f.now, held), "and not again once he set it aside")

	// A role that holds nothing is restarted for no task: the owner talks to it, and is told.
	f.rg.byPID[f.tm.up["designer"]].SessionID = "next-designer"
	f.rg.context["next-designer"] = 300_000
	f.s.State.Role("designer").RestartGaveUp = ""
	assert.Contains(t, f.s.longTalk("designer", r, *f.now, nil), "told the owner (A-2)")
	f.rg.byPID[f.tm.up["designer"]].SessionID = "sid-designer"

	// A shorter conversation, and the dispatcher's, are nobody's question.
	f.rg.context["sid-designer"] = 100_000
	f.s.State.Role("designer").RestartGaveUp = ""
	assert.Empty(t, f.s.longTalk("designer", r, *f.now, held))

	d, err := f.s.Role("dispatcher")
	require.NoError(t, err)
	assert.Empty(t, f.s.longTalk("dispatcher", d, *f.now, nil))
}

// A context_max compacts a long conversation when it gets there: the owner is not asked about it, unless the trim left
// it over the limit.
func TestLongConversationUnderAContextMaxIsNotAsked(t *testing.T) {
	f := restarting(t, "context_max: 400k\n", 300_000, time.Minute)
	f.s.Asks = &asks.Store{Dir: f.s.Crew.Layout().Asks()}

	r, err := f.s.Role("designer")
	require.NoError(t, err)

	assert.Empty(t, f.s.longTalk("designer", r, *f.now, nil), "under its context_max: the trim comes there")

	f.rg.context["sid-designer"] = 450_000
	assert.Empty(t, f.s.longTalk("designer", r, *f.now, nil), "over it: the trim comes at the next idle moment")

	rs := f.s.State.Role("designer")
	rs.TrimSession, rs.TrimBase = "sid-designer", 420_000
	assert.Contains(t, f.s.longTalk("designer", r, *f.now, nil), "told the owner (A-1)", "a trim that left it over")
}

// A long-conversation check closes itself once its conversation is over: the role runs another one, or this one shrank
// below what is long. A role that is down keeps its check.
func TestStaleLongConversationChecksCloseThemselves(t *testing.T) {
	f := restarting(t, "", 300_000, time.Minute)
	store := &asks.Store{Dir: f.s.Crew.Layout().Asks()}
	f.s.Asks = store

	r, err := f.s.Role("designer")
	require.NoError(t, err)

	require.Contains(t, f.s.longTalk("designer", r, *f.now, nil), "(A-1)")
	assert.Empty(t, f.s.staleLongTalks(*f.now), "the same conversation, as long")

	// It shrank: a /compact the role ran itself.
	f.rg.context["sid-designer"] = 60_000
	lines := f.s.staleLongTalks(*f.now)
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "A-1 closed: its conversation is down to 60k")

	a, err := store.Get("A-1")
	require.NoError(t, err)
	assert.Equal(t, asks.Done, a.State)
	assert.Contains(t, a.Answer, "zmina closed it")
	assert.Empty(t, store.Pending())

	// Long again, told again; then the role is restarted into another conversation.
	f.rg.context["sid-designer"] = 300_000
	require.Contains(t, f.s.longTalk("designer", r, *f.now, nil), "(A-2)")

	f.s.State.Role("designer").Up = false
	assert.Empty(t, f.s.staleLongTalks(*f.now), "a role that is down keeps it: nothing says the conversation ended")
	f.s.State.Role("designer").Up = true

	f.rg.byPID[f.tm.up["designer"]].SessionID = "next-designer"
	f.rg.context["next-designer"] = 30_000
	lines = f.s.staleLongTalks(*f.now)
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "A-2 closed: its conversation started again")
	assert.Empty(t, store.Pending())

	// The tick runs the sweep.
	f.rg.byPID[f.tm.up["designer"]].SessionID = "sid-designer"
	require.Contains(t, f.s.longTalk("designer", r, *f.now, nil), "(A-3)")
	f.rg.context["sid-designer"] = 50_000
	assert.Contains(t, strings.Join(f.s.Tick(), "\n"), "A-3 closed")
}
