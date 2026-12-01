package sim

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/inbox"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

var t0 = time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)

// engine is a run over a crew dir with dev up in conversation sid-1, idle, its last turn over before t0.
func engine(t *testing.T, tasks ...task.Task) *Engine {
	t.Helper()

	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "tasks"), 0o700))

	for _, tk := range tasks {
		data, err := json.Marshal(tk)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "tasks", tk.ID+".json"), data, 0o600))
	}

	e := New(Config{Seed: 1, Steps: 1, Dir: dir, Dispatcher: "dispatcher", Seats: []string{"dev"}, Start: t0})
	e.world.panes["dev"] = &pane{pid: 1001, up: true, sid: "sid-1"}
	e.world.sessions["sid-1"] = &session{id: "sid-1", role: "dev", ended: true, at: t0.Add(-time.Hour),
		turns: []time.Time{t0.Add(-time.Hour)}}
	e.world.now = t0.Add(10 * time.Minute)

	return e
}

func owedState() *shift.State {
	st := shift.NewState()
	st.Role("dev").GoOnDue = &shift.GoOnDue{Since: t0, Session: "sid-1", Why: "compacted"}

	return st
}

// paidState is dev with nothing owed.
func paidState() *shift.State {
	st := shift.NewState()
	st.Role("dev")

	return st
}

// A debt gone undelivered while the world says it still holds (up, same conversation, no turn since, the task open on
// the role) is the continuation lost.
func TestContinuationLostWhileItHolds(t *testing.T) {
	e := engine(t, task.Task{ID: "T-1", Role: "dev", State: task.Open})

	v := e.check.continuation(owedState(), paidState(), Step{}, nil, e.check.truth())
	assert.Contains(t, v, "dev: the go-on it was owed (compacted) is gone, undelivered")
	assert.Contains(t, v, "T-1 is open on it")
}

// A task file a fault broke is still the task the world has: the debt holds.
func TestContinuationTruthSeesThroughABrokenFile(t *testing.T) {
	e := engine(t, task.Task{ID: "T-1", Role: "dev", State: task.Open})
	e.fault.breakFile(filepath.Join(e.cfg.Dir, "tasks", "T-1.json"), false)

	v := e.check.continuation(owedState(), paidState(), Step{}, nil, e.check.truth())
	assert.Contains(t, v, "T-1 is open on it")
}

// Gone on what the world establishes, or delivered: no violation.
func TestContinuationEndsOnAnEstablishedFact(t *testing.T) {
	for name, set := range map[string]func(e *Engine, st *Step){
		"the task closed": func(e *Engine, _ *Step) {},
		"a turn ended since": func(e *Engine, _ *Step) {
			s := e.world.sessions["sid-1"]
			s.turns = append(s.turns, t0.Add(time.Minute))
		},
		"another conversation": func(e *Engine, _ *Step) { e.world.panes["dev"].sid = "sid-2" },
		"the role down":        func(e *Engine, _ *Step) { e.world.die("dev") },
		"delivered": func(_ *Engine, st *Step) {
			st.Typed = []Delivery{{Role: "dev", Sid: "sid-1", Text: "[zmina:abc] [zmina] go on: compacted; go on with T-1"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			state := task.Open
			if name == "the task closed" {
				state = task.Done
			}

			e := engine(t, task.Task{ID: "T-1", Role: "dev", State: state})

			var st Step
			set(e, &st)

			assert.Empty(t, e.check.continuation(owedState(), paidState(), st, nil, e.check.truth()))
		})
	}
}

// A queued line gone with no delivery and no event is lost; a task packet replaced by a newer one of its task is not.
func TestLost(t *testing.T) {
	e := engine(t)
	prev, cur := shift.NewState(), shift.NewState()
	prev.Role("dev").Inbox = []string{"hello there", `[zmina T-1] Read handoff packet "a"; before work run: …`}
	cur.Role("dev").Inbox = []string{`[zmina T-1] Read handoff packet "b"; before work run: …`}

	assert.Contains(t, e.check.lost(prev, cur, Step{}, nil, time.Time{}), `dev: "hello there" left the queue undelivered`)

	st := Step{Typed: []Delivery{{Role: "dev", Text: "[zmina:x] hello there"}}}
	assert.Empty(t, e.check.lost(prev, cur, st, nil, time.Time{}))
}

// An event that takes one line out accounts for that line only: another line gone in the same step is lost.
func TestLostUnrelatedDropHidesNothing(t *testing.T) {
	e := engine(t)
	prev, cur := shift.NewState(), shift.NewState()
	prev.Role("dev").Inbox = []string{"acked message (zmina S-1)", "second message"}
	cur.Role("dev")

	evs := []events.Event{{Role: "dev", Event: "acked-queued", Detail: "acked message (zmina S-1)"}}
	assert.Contains(t, e.check.lost(prev, cur, Step{}, evs, time.Time{}), `"second message" left the queue undelivered`)

	evs = append(evs, events.Event{Role: "dev", Event: "dropped", Detail: "meant for the conversation that ended, never shown in it: second message"})
	assert.Empty(t, e.check.lost(prev, cur, Step{}, evs, time.Time{}))
}

// Each account is good for one line: one delivery does not account for two lines of the same words, and a count of
// go-on lines retired accounts for that many go-on lines, not for a line of another kind.
func TestLostCountsEachLine(t *testing.T) {
	e := engine(t)
	prev, cur := shift.NewState(), shift.NewState()
	prev.Role("dev").Inbox = []string{"hello", "hello"}
	cur.Role("dev")

	st := Step{Typed: []Delivery{{Role: "dev", Text: "[zmina:x] hello"}}}
	assert.Contains(t, e.check.lost(prev, cur, st, nil, time.Time{}), `"hello" left the queue undelivered`)

	goOn := "[zmina] go on: your conversation was compacted; go on with T-1"
	prev.Role("dev").Inbox = []string{goOn, "another line"}
	evs := []events.Event{{Role: "dev", Event: "go-on-retired", Detail: "1 lines: its tasks are no longer open there"}}
	assert.Contains(t, e.check.lost(prev, cur, Step{}, evs, time.Time{}), `"another line" left the queue undelivered`)

	prev.Role("dev").Inbox = []string{goOn}
	assert.Empty(t, e.check.lost(prev, cur, Step{}, evs, time.Time{}))
}

// A role whose state is gone took its queue with it only when the shift archived it and said so (pruned): a copy
// forgotten with lines in its queue lost them.
func TestLostWithARoleGone(t *testing.T) {
	e := engine(t)
	prev, cur := shift.NewState(), shift.NewState()
	prev.Role("dev#2").Inbox = []string{"queued message"}

	assert.Contains(t, e.check.lost(prev, cur, Step{}, nil, time.Time{}), `dev#2: "queued message" left the queue undelivered`)

	evs := []events.Event{{Role: "dev#2", Event: "pruned", Detail: "missing from the crew file for 3 beats; state kept in x"}}
	assert.Empty(t, e.check.lost(prev, cur, Step{}, evs, time.Time{}))
}

// A line taken out of a queue with only its delivery card to say so (closed as dropped, with why, since the last state)
// is not lost; a card closed before that is no account of it.
func TestLostSaidOnTheCard(t *testing.T) {
	e := engine(t)
	prev, cur := shift.NewState(), shift.NewState()
	line := "[zmina] limit checkpoint: the 5h window of your plan is at 97%."
	prev.Role("dev").Inbox = []string{line}
	cur.Role("dev")

	card := func(at time.Time) {
		data, err := json.Marshal(map[string]any{"version": 1, "cards": []shift.Card{{ID: shift.CardID("dev", line),
			Closed: &shift.CardClosed{At: at, How: shift.ClosedDropped, Why: "the plan is held"}}}})
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Join(e.cfg.Dir, "delivery"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(e.cfg.Dir, "delivery", "dev.json"), data, 0o600))
	}

	card(t0)
	assert.Empty(t, e.check.lost(prev, cur, Step{}, nil, t0))

	assert.Contains(t, e.check.lost(prev, cur, Step{}, nil, t0.Add(time.Minute)), "left the queue undelivered")
}

// A closed task open again is the state gone back, unless a review's reject reopened it and said so.
func TestBackReopenedByAReview(t *testing.T) {
	e := engine(t)
	st := shift.NewState()
	done := map[string]task.Task{"T-1": {ID: "T-1", Role: "dev", State: task.Done}}
	open := map[string]task.Task{"T-1": {ID: "T-1", Role: "dev", State: task.Open}}

	assert.Empty(t, e.check.back(st, st, done))
	assert.Contains(t, e.check.back(st, st, open), "T-1 was closed and is open again")

	e.check.closed["T-1"], e.check.reopened["T-1"] = true, true
	assert.Empty(t, e.check.back(st, st, open))
	assert.Empty(t, e.check.back(st, st, done))
	assert.Contains(t, e.check.back(st, st, open), "T-1 was closed and is open again", "a reopen is said once for each reject")
}

// Two processes up on one conversation break the one place it runs in; one of them down does not.
func TestOnePlace(t *testing.T) {
	e := engine(t)
	assert.Empty(t, e.check.onePlace())

	e.world.panes["dev#2"] = &pane{pid: 1002, up: true, sid: "sid-1"}
	assert.Equal(t, "dev and dev#2 both run conversation sid-1", e.check.onePlace())

	e.world.die("dev")
	assert.Empty(t, e.check.onePlace())
}

// One line with an ack id twice into one conversation is typed twice; again after its conversation ended, or said again
// as still pending, is not.
func TestTwice(t *testing.T) {
	e := engine(t)
	line := Delivery{Role: "dev", Sid: "sid-1", Text: "[zmina:x] look (zmina S-3)"}

	assert.Empty(t, e.check.twice(Step{Typed: []Delivery{line}}))
	assert.Empty(t, e.check.twice(Step{Typed: []Delivery{{Role: "dev", Sid: "sid-2", Text: line.Text}}}))
	assert.Empty(t, e.check.twice(Step{Typed: []Delivery{{Role: "dev", Sid: "sid-1", Text: "S-3 (still pending since Mon) look"}}}))
	assert.Contains(t, e.check.twice(Step{Typed: []Delivery{line}}), "reached conversation sid-1 2 times")
}

// A post that carries several queued lines (the dispatcher's, composed) accounts for each of them.
func TestLostComposedPost(t *testing.T) {
	e := engine(t)
	prev, cur := shift.NewState(), shift.NewState()
	prev.Role("dispatcher").Inbox = []string{"line on T-2 (zmina S-4)", "line on T-4 (zmina S-8)"}
	cur.Role("dispatcher")

	st := Step{Typed: []Delivery{{Role: "dispatcher", Text: "[zmina:x] line on T-2 (zmina S-4)\nline on T-4 (zmina S-8)"}}}
	assert.Empty(t, e.check.lost(prev, cur, st, nil, time.Time{}))
}

// A delivery accounts for a queued line only when it carries that whole line: another line with the same first words and a
// different end (another ack id) leaves it lost.
func TestLostSamePrefixIsNotTheLine(t *testing.T) {
	e := engine(t)
	prev, cur := shift.NewState(), shift.NewState()
	prefix := strings.Repeat("same prefix ", 8)
	prev.Role("dev").Inbox = []string{prefix + "LOST tail (zmina S-1)"}
	cur.Role("dev")

	st := Step{Typed: []Delivery{{Role: "dev", Sid: "sid-1", Text: "[zmina:x] " + prefix + "DIFFERENT tail (zmina S-2)"}}}
	assert.Contains(t, e.check.lost(prev, cur, st, nil, time.Time{}), "LOST tail (zmina S-1)")

	// Nor does a line that holds it inside its own words: a post's lines are its parts.
	prev.Role("dev").Inbox = []string{"look"}
	st = Step{Typed: []Delivery{{Role: "dev", Text: "[zmina:x] do not look"}}}
	assert.Contains(t, e.check.lost(prev, cur, st, nil, time.Time{}), `"look" left the queue undelivered`)
}

// A line too long for a post goes as its head and where its whole text is (shift.Pointer), its tracked tail kept: that
// is the line delivered; a pointer to another entry is not.
func TestLostBoundedLine(t *testing.T) {
	e := engine(t)
	prev, cur := shift.NewState(), shift.NewState()
	body := strings.TrimSpace(strings.Repeat("a long line ", 40))
	prev.Role("dispatcher").Inbox = []string{body + " (zmina S-5)"}
	cur.Role("dispatcher")

	id := inbox.IDOf("queue dispatcher\x00" + body)
	st := Step{Typed: []Delivery{{Role: "dispatcher", Text: "[zmina:x] 1. " + shift.Pointer(body, id, 100) + " (zmina S-5)\n2. other"}}}
	assert.Empty(t, e.check.lost(prev, cur, st, nil, time.Time{}))

	st = Step{Typed: []Delivery{{Role: "dispatcher", Text: "[zmina:x] " + shift.Pointer(body, inbox.IDOf("other"), 100) + " (zmina S-5)"}}}
	assert.Contains(t, e.check.lost(prev, cur, st, nil, time.Time{}), "left the queue undelivered")
}

// An ack id is delivered once to a conversation, whichever post carries it: S-1 in a composed post and then alone is S-1
// twice.
func TestTwiceAcrossBatches(t *testing.T) {
	e := engine(t)
	first := Step{Typed: []Delivery{{Role: "dispatcher", Sid: "sid-1", Text: "[zmina:x] first message (zmina S-1)\nsecond message (zmina S-2)"}}}
	assert.Empty(t, e.check.twice(first))

	second := Step{Typed: []Delivery{{Role: "dispatcher", Sid: "sid-1", Text: "[zmina:x] first message (zmina S-1)"}}}
	assert.Contains(t, e.check.twice(second), "S-1 reached conversation sid-1 2 times")

	// Said again as still pending is a line of its own, and exempt only itself.
	again := Step{Typed: []Delivery{{Role: "dispatcher", Sid: "sid-1", Text: "[zmina:x] second message (zmina S-2, still pending since Mon 2 Nov 09:00)\nthird (zmina S-2)"}}}
	assert.Contains(t, e.check.twice(again), "S-2 reached conversation sid-1 2 times")
}

// The world's task file is what is on disk once a writer replaced what a fault left: a valid new write during the fault is
// the truth, and a task closed so owes no continuation.
func TestTruthHonoursAWriteDuringAFault(t *testing.T) {
	for _, half := range []bool{true, false} {
		e := engine(t, task.Task{ID: "T-1", Role: "dev", State: task.Open})
		path := filepath.Join(e.cfg.Dir, "tasks", "T-1.json")
		e.fault.breakFile(path, half)

		require.Equal(t, task.Open, e.check.truth()["T-1"].State, "while the fault's file stands, the truth is what it was")

		data, err := json.Marshal(task.Task{ID: "T-1", Role: "dev", State: task.Done})
		require.NoError(t, err)
		require.NoError(t, os.Remove(path))
		require.NoError(t, os.WriteFile(path, data, 0o600))

		truth := e.check.truth()
		assert.Equal(t, task.Done, truth["T-1"].State)
		assert.Empty(t, e.check.continuation(owedState(), paidState(), Step{}, nil, truth))

		require.NoError(t, os.Remove(path))
		assert.NotContains(t, e.check.truth(), "T-1", "a file removed during the fault is gone")
	}
}

// An event accounts for a line only by naming it whole: an acked-queued detail is the line itself, a dropped one is the line
// after shift's own reason. A detail that ends with ": "+line names another line, and the queued one is lost.
func TestClosingUnrelatedEventSuffix(t *testing.T) {
	for _, kind := range []string{"acked-queued", "dropped"} {
		t.Run(kind, func(t *testing.T) {
			e := engine(t)
			prev, cur := shift.NewState(), shift.NewState()
			prev.Role("dev").Inbox = []string{"lost message"}
			cur.Role("dev")

			detail := "other message: lost message"
			if kind == "dropped" {
				detail = "meant for the conversation that ended, never shown in it: /cmd: lost message"
			}

			evs := []events.Event{{Role: "dev", Event: kind, Detail: detail}}
			assert.NotEmpty(t, e.check.lost(prev, cur, Step{}, evs, time.Time{}), "the event names another whole message, not lost message")
		})
	}
}

// The control: an event that names the very line queued accounts for it, a line with a colon of its own too, under each of
// the reasons shift writes for a drop.
func TestClosingEventNamingTheWholeLineAccountsForIt(t *testing.T) {
	for _, ev := range []events.Event{
		{Role: "dev", Event: "acked-queued", Detail: "/cmd: lost message"},
		{Role: "dev", Event: "dropped", Detail: "typed into a session that ended, meant for that conversation only: /cmd: lost message"},
		{Role: "dev", Event: "dropped", Detail: "typed into a session that ended, never seen to land; its ack says it again: /cmd: lost message"},
		{Role: "dev", Event: "dropped", Detail: "meant for the conversation that ended, never shown in it: /cmd: lost message"},
		{Role: "dev", Event: "dropped", Detail: "withdrawn from its bridge's inbox, meant for the conversation that ended: /cmd: lost message"},
	} {
		e := engine(t)
		prev, cur := shift.NewState(), shift.NewState()
		prev.Role("dev").Inbox = []string{"/cmd: lost message"}
		cur.Role("dev")

		assert.Empty(t, e.check.lost(prev, cur, Step{}, []events.Event{ev}, time.Time{}), ev.Detail)
	}
}

// A signal said again says so at its own part's start; another signal on the same line that quotes its id with the marker
// does not exempt a duplicate of it.
func TestClosingPendingTextInOtherSignal(t *testing.T) {
	e := engine(t)
	step := func(text string) Step {
		return Step{Typed: []Delivery{{Role: "dispatcher", Sid: "sid-1", Text: "[zmina:x] " + text}}}
	}

	require.Empty(t, e.check.twice(step("[zmina] S-1 dev: result (zmina S-1)")))
	assert.NotEmpty(t, e.check.twice(step("[zmina] S-1 dev: result · S-2 reviewer: investigating S-1 (still pending since Mon 2 Nov "+
		"09:00) in the log (zmina S-1 S-2)")), "S-1 is not marked pending in its own part")
}

// The control: signals re-said with the marker at their own part's start, first on the line or after " · ", and a role's line
// re-said in its tail, pass however often they come.
func TestClosingResaidSignalsPass(t *testing.T) {
	e := engine(t)
	step := func(text string) Step {
		return Step{Typed: []Delivery{{Role: "dispatcher", Sid: "sid-1", Text: "[zmina:x] " + text}}}
	}

	require.Empty(t, e.check.twice(step("[zmina] S-1 dev: result · S-2 dev: another (zmina S-1 S-2)")))
	require.Empty(t, e.check.twice(step("role message (zmina S-3)")))

	for range 3 {
		assert.Empty(t, e.check.twice(step("[zmina] S-1 (still pending since Mon 2 Nov 09:00) dev: result · S-2 (still pending since "+
			"Mon 2 Nov 09:00) dev: another (zmina S-1 S-2)")))
		assert.Empty(t, e.check.twice(step("role message (zmina S-3, still pending since Mon 2 Nov 09:00)")))
	}

	assert.NotEmpty(t, e.check.twice(step("[zmina] S-1 dev: result · S-4 (still pending since Mon 2 Nov 09:00) dev: another "+
		"(zmina S-1 S-4)")), "another id's marker exempts only that id")
}
