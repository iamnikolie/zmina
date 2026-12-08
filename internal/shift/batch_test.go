package shift

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/chat"
)

// batchYAML is crewYAML with a batch window of 5m on the designer.
var batchYAML = strings.Replace(crewYAML, "  designer:\n", "  designer:\n    batch: 5m\n", 1)

// batchPosted is a designer on its own channel with a batch window, given one line a minute ago that its conversation
// shows: its window runs from then.
func batchPosted(t *testing.T) (fix, *fakePeer, time.Time) {
	t.Helper()

	f, p := nativeFixture(t, batchYAML)
	upNative(t, f, "designer")

	// A role sends them (zmina send --when-idle): a line the owner queued is never routine.
	f.s.By = "dev"

	queueLines(t, f, "designer", "[dev] look at T-1")
	require.NotEmpty(t, f.s.deliverInbox("designer", *f.now), "the first line goes at once: no turn was given yet")

	given := *f.now
	assert.Equal(t, given, f.s.State.Role("designer").BatchedAt, "its window starts")

	p.showAll()
	*f.now = f.now.Add(time.Minute)
	f.s.deliverInbox("designer", *f.now)
	require.Empty(t, f.s.State.Role("designer").Posted, "shown")

	return f, p, given
}

// Routine lines that come inside the window wait for it to end, and then go together in one post.
func TestBatchHoldsRoutineLinesForTheWindow(t *testing.T) {
	f, p, given := batchPosted(t)

	lines, _ := queueLines(t, f, "designer", "[ops] the build is red", "[dev] and then T-2")
	assert.Empty(t, f.s.deliverInbox("designer", *f.now), "inside the window")
	assert.NotContains(t, f.s.Waiting(), "designer", "a pass has nothing to give it")
	assert.Equal(t, given.Add(5*time.Minute), f.s.BatchUntil("designer"))
	require.Len(t, p.raw, 1)

	for _, q := range f.s.Queues() {
		if q.Role == "designer" {
			assert.True(t, given.Add(5*time.Minute).Equal(q.BatchUntil), "queue ls says when they go")
		}
	}

	*f.now = given.Add(5*time.Minute - time.Second)
	assert.Empty(t, f.s.deliverInbox("designer", *f.now))

	*f.now = given.Add(5 * time.Minute)
	assert.Contains(t, f.s.Waiting(), "designer")
	assert.Zero(t, f.s.BatchUntil("designer"))
	assert.NotEmpty(t, f.s.deliverInbox("designer", *f.now), "the window is over")
	require.Len(t, p.raw, 2, "one post for both")
	assert.Equal(t, tagged(f, "designer", "1. "+lines[0]+"\n2. "+lines[1]), p.raw[1])
	assert.Equal(t, *f.now, f.s.State.Role("designer").BatchedAt, "a new window")
}

// A line that is not routine lets the queue go inside the window: the routine lines before it first, then it.
func TestBatchLetsALineThatIsNotRoutineGo(t *testing.T) {
	const packet = `[zmina T-1] Read handoff packet "/state/handoff/h-1.json"; before work run: zmina task accept T-1 --handoff h-1 --role designer`

	kinds := map[string]func(f fix) string{
		"a task's packet": func(f fix) string {
			require.NoError(t, f.s.QueueFrom("designer", packet, Facts{From: "zmina", Task: "T-1"}))

			return packet
		},
		"a line the owner queued": func(f fix) string {
			require.NoError(t, f.s.QueueFrom("designer", "[owner] a word", Facts{From: "owner"}))

			return "[owner] a word"
		},
		"the owner's message from Chat": func(f fix) string {
			own := chat.Prefix("web:1") + "can you look"

			rs := f.s.State.Role("designer")
			rs.ChatReceipts = append(rs.ChatReceipts, chat.Receipt{ID: "1", Line: own})
			require.NoError(t, f.s.QueueFrom("designer", own, Facts{From: "owner"}))

			return own
		},
	}

	for name, queue := range kinds {
		t.Run(name, func(t *testing.T) {
			f, p, _ := batchPosted(t)

			lines, _ := queueLines(t, f, "designer", "[ops] the build is red")
			assert.Empty(t, f.s.deliverInbox("designer", *f.now), "routine alone waits")

			urgent := queue(f)
			assert.Contains(t, f.s.Waiting(), "designer")
			assert.Zero(t, f.s.BatchUntil("designer"))
			assert.NotEmpty(t, f.s.deliverInbox("designer", *f.now), "it goes inside the window")

			rs := f.s.State.Role("designer")
			if len(rs.Inbox) > 0 {
				// The routine line went first, alone or typed after: what is left is the line that goes alone.
				assert.Equal(t, []string{urgent}, rs.Inbox)
				require.Len(t, p.raw, 2)
				assert.Equal(t, tagged(f, "designer", lines[0]), p.raw[1])
			}
		})
	}
}

// A role without the key is given its lines as before, and its state keeps no window.
func TestNoBatchKeyHoldsNothing(t *testing.T) {
	f, p := nativeFixture(t, crewYAML)
	upNative(t, f, "designer")

	queueLines(t, f, "designer", "[dev] look at T-1")
	require.NotEmpty(t, f.s.deliverInbox("designer", *f.now))

	p.showAll()
	*f.now = f.now.Add(time.Minute)

	queueLines(t, f, "designer", "[ops] the build is red")
	assert.NotEmpty(t, f.s.deliverInbox("designer", *f.now), "no window")
	assert.Len(t, p.raw, 2)
	assert.Zero(t, f.s.State.Role("designer").BatchedAt)
}

// A line typed at the role's prompt starts its window as a post does, and the next routine line waits for it.
func TestBatchHoldsTypedLinesToo(t *testing.T) {
	f := typedFixture(t, batchYAML, "designer")
	f.s.By = "dev"

	require.NoError(t, f.s.Queue("designer", "one"))
	assert.Equal(t, "typed into designer: one", f.s.deliverInbox("designer", *f.now))

	rs := f.s.State.Role("designer")
	given := rs.BatchedAt
	require.False(t, given.IsZero(), "typed, its window starts")

	rs.Sent = nil
	require.NoError(t, f.s.Queue("designer", "two"))
	*f.now = given.Add(time.Minute)
	f.status("designer", "idle", *f.now)
	assert.Empty(t, f.s.deliverInbox("designer", *f.now), "inside the window")

	*f.now = given.Add(5 * time.Minute)
	f.status("designer", "idle", *f.now)
	assert.Equal(t, "typed into designer: two", f.s.deliverInbox("designer", *f.now))
}

// dispatcherBatched is a dispatcher on its own channel with a batch window of 5m, given one post a minute ago that its
// conversation shows.
func dispatcherBatched(t *testing.T) (fix, *fakePeer, time.Time) {
	t.Helper()

	f, p := nativeFixture(t, strings.Replace(crewYAML, "  dispatcher:\n", "  dispatcher:\n    batch: 5m\n", 1))
	upNative(t, f, "dispatcher")

	_, err := f.s.Note("dev", "T-1 result ready", false)
	require.NoError(t, err)
	require.NotEmpty(t, f.s.deliver(*f.now), "nothing was given yet: it goes at once")

	given := *f.now
	assert.Equal(t, given, f.s.State.Role("dispatcher").BatchedAt)

	p.showAll()
	*f.now = f.now.Add(time.Minute)

	return f, p, given
}

// A post to the dispatcher that would start a turn waits for its window; into a turn it is in, it goes and starts no window.
func TestBatchHoldsTheDispatchersPostBetweenTurns(t *testing.T) {
	f, p, given := dispatcherBatched(t)

	_, err := f.s.Note("dev", "T-2 result ready", false)
	require.NoError(t, err)
	_, err = f.s.Note("codex-reviewer", "T-3 result ready", false)
	require.NoError(t, err)

	assert.Empty(t, f.s.deliver(*f.now), "between turns, inside the window")
	assert.NotContains(t, f.s.Waiting(), "dispatcher")
	assert.Equal(t, given.Add(5*time.Minute), f.s.BatchUntil("dispatcher"))

	*f.now = given.Add(5 * time.Minute)
	assert.Equal(t, "[zmina] S-2 dev: T-2 result ready · S-3 codex-reviewer: T-3 result ready (zmina S-2 S-3)",
		f.s.deliver(*f.now), "the window is over: both in one post")
	assert.Equal(t, *f.now, f.s.State.Role("dispatcher").BatchedAt)

	p.showAll()
	*f.now = f.now.Add(time.Minute)
	f.status("dispatcher", "busy", *f.now)
	_, err = f.s.Note("dev", "T-4 result ready", false)
	require.NoError(t, err)
	assert.Equal(t, "[zmina] S-4 dev: T-4 result ready (zmina S-4)", f.s.deliver(*f.now), "into a turn: no new turn, not held")
	assert.Equal(t, f.now.Add(-time.Minute), f.s.State.Role("dispatcher").BatchedAt, "a post into a turn starts no window")
}

// What is not routine for the dispatcher goes inside its window: a signal of the owner's, a line of its own queue.
func TestBatchLetsTheOwnersSignalReachTheDispatcher(t *testing.T) {
	for _, from := range []string{"hand", "ui", "owner"} {
		t.Run(from, func(t *testing.T) {
			f, _, _ := dispatcherBatched(t)

			_, err := f.s.Note("dev", "T-2 result ready", false)
			require.NoError(t, err)
			assert.Empty(t, f.s.deliver(*f.now))

			_, err = f.s.Note(from, "stop T-2", false)
			require.NoError(t, err)
			assert.Contains(t, f.s.Waiting(), "dispatcher")
			assert.Equal(t, "[zmina] S-2 dev: T-2 result ready · S-3 "+from+": stop T-2 (zmina S-2 S-3)", f.s.deliver(*f.now))
		})
	}

	f, _, _ := dispatcherBatched(t)
	_, err := f.s.Note("dev", "T-2 result ready", false)
	require.NoError(t, err)
	f.s.queueRecovery("/state/pack-1.json")
	assert.Zero(t, f.s.BatchUntil("dispatcher"), "its own queue is never routine")
	assert.NotEmpty(t, f.s.deliver(*f.now))
}

// A line a role queued for the dispatcher (zmina send --when-idle) is routine: it waits for the window with the signals,
// and goes with them once it is over. One the owner queued goes inside the window.
func TestBatchHoldsTheDispatchersQueuedLinesFromRoles(t *testing.T) {
	f, _, given := dispatcherBatched(t)
	f.s.By = "dev"

	_, err := f.s.QueueTracked("dispatcher", "[dev] build finished")
	require.NoError(t, err)
	assert.Empty(t, f.s.deliver(*f.now), "alone, inside the window")
	assert.NotContains(t, f.s.Waiting(), "dispatcher")
	assert.Equal(t, given.Add(5*time.Minute), f.s.BatchUntil("dispatcher"))

	_, err = f.s.Note("codex-reviewer", "T-3 result ready", false)
	require.NoError(t, err)
	assert.Empty(t, f.s.deliver(*f.now), "with a signal, inside the window")

	*f.now = given.Add(5 * time.Minute)
	post := f.s.deliver(*f.now)
	assert.Contains(t, post, "build finished", "the window is over")
	assert.Contains(t, post, "T-3 result ready", "in the same post")
	assert.Empty(t, f.s.State.Role("dispatcher").Inbox)

	f, _, _ = dispatcherBatched(t)
	f.s.By = "dev"
	_, err = f.s.QueueTracked("dispatcher", "[dev] build finished")
	require.NoError(t, err)
	require.NoError(t, f.s.QueueFrom("dispatcher", "[owner] stop T-2", Facts{From: "owner"}))
	assert.Zero(t, f.s.BatchUntil("dispatcher"), "the owner's line is not routine")
	assert.Contains(t, f.s.Waiting(), "dispatcher")
	assert.Contains(t, f.s.deliver(*f.now), "stop T-2")
}

// A dispatcher held by its window between turns is still waiting while it is in a turn and a signal waits for its ack: the
// courier's pass puts it into that turn.
func TestBatchLetsThePassPostIntoTheDispatchersTurn(t *testing.T) {
	f, p, _ := dispatcherBatched(t)
	f.status("dispatcher", "busy", *f.now)

	_, err := f.s.Note("dev", "T-2 result ready", false)
	require.NoError(t, err)
	require.NotZero(t, f.s.BatchUntil("dispatcher"))
	assert.Contains(t, f.s.Waiting(), "dispatcher", "in a turn")

	changed, err := f.s.DeliverPass()
	require.NoError(t, err)
	assert.True(t, changed)
	require.Len(t, p.raw, 2)
	assert.Contains(t, p.raw[1], "T-2 result ready")
	assert.Empty(t, f.s.State.Signals)

	f, p, _ = dispatcherBatched(t)
	_, err = f.s.Note("dev", "T-2 result ready", false)
	require.NoError(t, err)
	assert.NotContains(t, f.s.Waiting(), "dispatcher", "between turns it waits for the window")

	changed, err = f.s.DeliverPass()
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Len(t, p.raw, 1)
}

// A typed line its Enter never sent started no turn: the role's window stays as it was, and the line is tried again after
// the usual gap, not after a new window.
func TestBatchKeepsTheWindowOfALineNeverSent(t *testing.T) {
	f := typedFixture(t, batchYAML, "designer")
	f.s.By = "dev"

	require.NoError(t, f.s.Queue("designer", "one"))
	require.Equal(t, "typed into designer: one", f.s.deliverInbox("designer", *f.now))

	rs := f.s.State.Role("designer")
	given := rs.BatchedAt
	rs.Sent = nil

	*f.now = given.Add(6 * time.Minute)
	f.status("designer", "idle", *f.now)
	require.NoError(t, f.s.Queue("designer", "two"))
	f.tm.enterLost = map[string]int{"designer": submitTries + 1}
	f.s.deliverInbox("designer", *f.now)
	assert.Equal(t, given, rs.BatchedAt, "never sent: no new window")
	require.Equal(t, []string{"two"}, rs.Inbox)

	f.tm.enterLost = nil
	*f.now = f.now.Add(countedGap)
	f.status("designer", "idle", *f.now)
	assert.Zero(t, f.s.BatchUntil("designer"))
	assert.Equal(t, "typed into designer: two", f.s.deliverInbox("designer", *f.now))
}

// A state of the build before the batch window (version 9: a role's last post and how its last session ended in it) reads
// whole and keeps both next to the window when written again; one of a later build is refused.
func TestBatchStateKeepsTheFieldsOfVersion9(t *testing.T) {
	st, legacy, err := decode([]byte(`{"version":9,"roles":{"dev":{"last_post":{"session":"sid-1","sum":"ab12","n":2},` +
		`"last_end":{"at":"2026-10-24T12:00:00Z","exit":"killed"}}}}`))
	require.NoError(t, err)
	require.False(t, legacy)
	require.NotNil(t, st.Roles["dev"].LastPost)
	require.NotNil(t, st.Roles["dev"].LastEnd)

	given := time.Date(2026, 10, 24, 12, 3, 0, 0, time.UTC)
	st.Roles["dev"].BatchedAt = given
	st.Version = stateVersion

	raw, err := json.Marshal(st)
	require.NoError(t, err)

	again, _, err := decode(raw)
	require.NoError(t, err)
	assert.Equal(t, &LastPost{Session: "sid-1", Sum: "ab12", N: 2}, again.Roles["dev"].LastPost)
	assert.Equal(t, "killed", again.Roles["dev"].LastEnd.Exit)
	assert.True(t, given.Equal(again.Roles["dev"].BatchedAt))

	_, _, err = decode(fmt.Appendf(nil, `{"version":%d,"roles":{}}`, stateVersion+1))
	require.ErrorIs(t, err, ErrStateFuture)
}
