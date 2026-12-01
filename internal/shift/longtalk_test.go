package shift

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
)

// longTalkNotes are the dispatcher's notes about long conversations.
func longTalkNotes(s *Shift) []string {
	var out []string

	for _, n := range s.State.Notes {
		if strings.Contains(n, ": long conversation, ") {
			out = append(out, n)
		}
	}

	return out
}

// A role whose conversation is long and that no restart will shorten is told to the dispatcher, once a conversation;
// nothing goes on the owner's todo. One whose restart is still to come is not told; one that shrank and grows long
// again is told again.
func TestLongConversationIsToldToTheDispatcherOnce(t *testing.T) {
	f := restarting(t, "", 300_000, time.Minute)
	store := &asks.Store{Dir: f.s.Crew.Layout().Asks()}
	f.s.Asks = store

	r, err := f.s.Role("designer")
	require.NoError(t, err)

	held := []string{"T-1"}

	assert.Empty(t, f.s.longTalk("designer", r, *f.now, held), "its restart is still to come")
	assert.Empty(t, longTalkNotes(f.s))

	// The restart of this conversation was called off: nothing shortens it now.
	f.s.State.Role("designer").RestartGaveUp = "sid-designer"

	line := f.s.longTalk("designer", r, *f.now, held)
	assert.Equal(t, "designer: a long conversation (300k): told the dispatcher", line)
	assert.Equal(t, []string{LongTalkNote("designer", "300k", "sid-desi")}, longTalkNotes(f.s))
	assert.Contains(t, longTalkNotes(f.s)[0], "zmina restart designer --fresh")
	assert.Empty(t, store.Pending(), "nothing on the owner's todo")
	assert.Equal(t, "sid-designer", f.s.State.Role("designer").LongTalk)

	f.s.State.Notes = nil
	assert.Empty(t, f.s.longTalk("designer", r, *f.now, held), "said once")
	assert.Empty(t, longTalkNotes(f.s))

	// It shrank, then grew long again: told again.
	f.rg.context["sid-designer"] = 100_000
	assert.Empty(t, f.s.longTalk("designer", r, *f.now, held))
	assert.Empty(t, f.s.State.Role("designer").LongTalk)
	f.rg.context["sid-designer"] = 310_000
	assert.Contains(t, f.s.longTalk("designer", r, *f.now, held), "told the dispatcher")
	assert.Equal(t, []string{LongTalkNote("designer", "310k", "sid-desi")}, longTalkNotes(f.s))

	// A role that holds nothing is restarted for no task: another conversation of it is told too.
	f.s.State.Notes = nil
	f.rg.byPID[f.tm.up["designer"]].SessionID = "next-designer"
	f.rg.context["next-designer"] = 300_000
	f.s.State.Role("designer").RestartGaveUp = ""
	assert.Contains(t, f.s.longTalk("designer", r, *f.now, nil), "told the dispatcher")
	assert.Equal(t, []string{LongTalkNote("designer", "300k", "next-des")}, longTalkNotes(f.s))
	assert.Empty(t, store.Pending())

	d, err := f.s.Role("dispatcher")
	require.NoError(t, err)
	assert.Empty(t, f.s.longTalk("dispatcher", d, *f.now, nil), "the dispatcher's is nobody's")
}

// A context_max compacts a long conversation when it gets there: the dispatcher is not told of it, unless the trim
// left it over the limit.
func TestLongConversationUnderAContextMaxIsNotTold(t *testing.T) {
	f := restarting(t, "context_max: 400k\n", 300_000, time.Minute)

	r, err := f.s.Role("designer")
	require.NoError(t, err)

	assert.Empty(t, f.s.longTalk("designer", r, *f.now, nil), "under its context_max: the trim comes there")

	f.rg.context["sid-designer"] = 450_000
	assert.Empty(t, f.s.longTalk("designer", r, *f.now, nil), "over it: the trim comes at the next idle moment")

	rs := f.s.State.Role("designer")
	rs.TrimSession, rs.TrimBase = "sid-designer", 420_000
	assert.Contains(t, f.s.longTalk("designer", r, *f.now, nil), "told the dispatcher", "a trim that left it over")
}

// A long-conversation check an earlier build put on the owner's todo is closed on the beat, whatever its conversation
// does, with an answer that an earlier build does not read as a conversation that shrank (so it files none again).
func TestLongConversationChecksLeaveTheOwnersTodo(t *testing.T) {
	f := restarting(t, "", 300_000, time.Minute)
	store := &asks.Store{Dir: f.s.Crew.Layout().Asks()}
	f.s.Asks = store

	old, err := store.Add(asks.Ask{Kind: asks.Check, Role: "ticker", By: longTalkBy,
		Title: "designer: a long conversation, 300k", Text: "… ignore this. (conversation designer sid-desi)"}, *f.now)
	require.NoError(t, err)
	other, err := store.Add(asks.Ask{Kind: asks.Check, Role: "dev", Title: "log in on the box"}, *f.now)
	require.NoError(t, err)

	lines := f.s.staleLongTalks(*f.now)
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "designer: the long conversation check "+old.ID+" closed")

	a, err := store.Get(old.ID)
	require.NoError(t, err)
	assert.Equal(t, asks.Done, a.State)
	assert.Equal(t, longTalkMoved, a.Answer)
	assert.False(t, strings.HasSuffix(a.Answer, "; zmina closed it"), "an earlier build would file it again")

	pending := store.Pending()
	require.Len(t, pending, 1)
	assert.Equal(t, other.ID, pending[0].ID, "the owner's other items stay")

	assert.Empty(t, f.s.staleLongTalks(*f.now), "once")

	// The tick runs the sweep, and tells the dispatcher instead.
	_, err = store.Add(asks.Ask{Kind: asks.Check, Role: "ticker", By: longTalkBy,
		Title: "designer: a long conversation, 300k", Text: "(conversation designer sid-desi)"}, *f.now)
	require.NoError(t, err)

	f.s.State.Role("designer").RestartGaveUp = "sid-designer"
	out := strings.Join(f.s.Tick(), "\n")
	assert.Contains(t, out, "closed: the dispatcher's now")
	assert.Contains(t, out, "designer: a long conversation (300k): told the dispatcher")
	assert.Len(t, store.Pending(), 1)
}

// A state of version 4, which has no long_talk, reads as it is; the field is written when it is set, under version 5.
func TestLongTalkIsOptionalInTheState(t *testing.T) {
	assert.GreaterOrEqual(t, stateVersion, 5)

	st, _, err := decode([]byte(`{"version":4,"roles":{"dev":{"up":true}}}`))
	require.NoError(t, err)
	assert.Empty(t, st.Roles["dev"].LongTalk)

	st.Roles["dev"].LongTalk = "sid-dev"
	raw, err := json.Marshal(st)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"long_talk":"sid-dev"`)
}
