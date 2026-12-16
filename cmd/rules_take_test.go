package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ruling"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// syncOnWorld is the crew-sync world with the kind on in both files, this node's set so by the owner's hand (zmina rules set).
func syncOnWorld(t *testing.T, there func(string) string) *pushWorld {
	t.Helper()
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("ZMINA_PLUGIN", "")
	t.Setenv("ZMINA_ROLE", "")

	on := func(s string) string { return strings.Replace(s, "crew-sync: shadow", "crew-sync: on", 1) }
	if there == nil {
		there = func(s string) string { return strings.Replace(s, devOnBeta, "", 1) }
	}

	w := newSyncWorld(t, nil, func(s string) string { return on(there(s)) })

	_, errOut, err := w.zmAct("rules", "set", "crew-sync", "on")
	require.NoError(t, err, errOut)
	require.Equal(t, crew.RuleOn, rulework.ReadRule(mustCrew(t, w.file), rule.KindCrewSync).Mode)

	return w
}

// Done when 5, crew-sync: on by the owner's hand, a yes of the rule runs the push the ask holds once, as his yes would, closes the
// ask by the rule and adds a decided item; his redo of it demotes the kind, and the next crew push ask is shadow.
func TestRuleCrewSyncOnPushesAndARedoDemotes(t *testing.T) {
	w := syncOnWorld(t, nil)
	local := crew.SumOf(must(os.ReadFile(w.file)))
	require.NotEqual(t, local, w.betaSum())

	id := w.syncAsk()
	require.Equal(t, asks.RuleOn, w.askOf(id).Rule.Mode)

	w.syncPass()

	a := w.askOf(id)
	require.Equal(t, asks.Yes, a.State, "facts: %+v", a.Rule.Facts)
	assert.Equal(t, "rule crew-sync v1", a.ClosedBy)
	assert.True(t, strings.HasPrefix(a.Action.Result, "pushed"), a.Action.Result)
	assert.Equal(t, local, w.betaSum(), "beta holds this node's file")

	item := w.askOf("A-2")
	assert.Equal(t, asks.Decided, item.Kind)
	require.NotNil(t, item.Rule)
	assert.Equal(t, id, item.Rule.Of)
	assert.Contains(t, item.Text, "to beta")

	evs := strings.Join(w.crewPushEvents(), "\n")
	assert.Contains(t, evs, id+" yes, rule crew-sync v1")
	assert.Contains(t, loopEvents(t, w.file), "rule-taken")

	// A second pass pushes nothing again.
	w.syncPass()
	assert.Equal(t, 2, askCount(t, w.file))

	// His redo demotes the kind; the next ask is shadow.
	w.t.Setenv("ZMINA_ROLE", "")
	_, errOut, err := w.zmAct("todo", "answer", "A-2", "ask me first")
	require.NoError(t, err, errOut)

	r := rulework.ReadRule(mustCrew(t, w.file), rule.KindCrewSync)
	assert.Equal(t, crew.RuleShadow, r.Mode)
	assert.Contains(t, r.Why, "A-2")

	w.setBeta(strings.Replace(string(must(os.ReadFile(w.file))), devOnBeta, "", 1))

	next := w.syncAsk()
	assert.Equal(t, asks.RuleShadow, w.askOf(next).Rule.Mode)
}

// On, an owner verdict leaves the push to the owner, the verdict shown; nothing is pushed.
func TestRuleCrewSyncOnOwnerVerdictPushesNothing(t *testing.T) {
	w := syncOnWorld(t, func(s string) string { return strings.Replace(s, devOnBeta, devOnBeta+"  qa:\n    place: beta\n", 1) })
	before := w.betaSum()

	id := w.syncAsk()
	w.syncPass()

	a := w.askOf(id)
	assert.Equal(t, asks.AnswerOwner, a.Rule.Answer)
	assert.True(t, a.Open())
	assert.False(t, a.RuleHidden())
	assert.Equal(t, before, w.betaSum())
	assert.Equal(t, 1, askCount(t, w.file))
}

// seatOnCrew is the seat rule's crew with seat on by the owner's hand, A-1 a role's typed seat ask about T-2, and the pass that
// took it on a host with memory to spare.
func seatOnCrew(t *testing.T) string {
	t.Helper()
	t.Setenv("CODEX_THREAD_ID", "")

	file := seatRuleCrew(t)

	_, _, err := zm(t, file, "rules", "set", "seat", "on")
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "--rule", "seat", "--task", "T-2", "--from", "dev")
	require.NoError(t, err)
	require.Equal(t, asks.RuleOn, ruleAskOf(t, file, "A-1").Rule.Mode)

	seatRulePass(t, file, host.Memory{OS: "darwin", Level: 1})

	return file
}

// seatBackNow runs the ticker's look at the added instances.
func seatBackNow(t *testing.T, file string) {
	t.Helper()

	var out bytes.Buffer

	(&app{App: &cli.App{Out: &out, Err: &out, CrewFile: file}}).wired().Beat("seat-back", time.Now())
	assert.Empty(t, out.String())
}

// idleFor writes in the journal that nothing has waited at the added instance for d.
func idleFor(t *testing.T, file string, d time.Duration) {
	t.Helper()

	c := mustCrew(t, file)
	j := rulework.ReadRulesJournal(c)
	out := j.SeatsOut()
	require.Len(t, out, 1)
	require.False(t, j.Entries[out[0]].Empty.IsZero(), "the beat saw it idle")

	j.Entries[out[0]].Empty = time.Now().Add(-d)
	require.NoError(t, j.Write(c))
}

// T-2 leaves dev's queue.
func queueEmpty(t *testing.T, file string) {
	t.Helper()

	store := cli.TaskStore(mustCrew(t, file))
	tk, err := store.Get("T-2")
	require.NoError(t, err)

	tk.State = task.Done
	require.NoError(t, store.Put(tk))
}

// Done when 5, seat: on by the owner's hand, a yes of the rule sets instances: one up in the crew file (its history keeps the file
// before, by zmina), closes the ask by the rule and adds a decided item. With nothing waiting at dev for 2h the rule takes it back,
// with an item of its own.
func TestRuleSeatOnAddsAnInstanceAndTakesItBack(t *testing.T) {
	file := seatOnCrew(t)

	a := ruleAskOf(t, file, "A-1")
	require.Equal(t, asks.Yes, a.State, "failed: %v", seatFailedFacts(a))
	assert.Equal(t, "rule seat v1", a.ClosedBy)
	assert.Equal(t, 3, mustCrew(t, file).Roles["dev"].Instances)

	vs, err := mustCrew(t, file).History().List()
	require.NoError(t, err)
	newest := vs[0]
	assert.Equal(t, "zmina", newest.By)
	assert.Contains(t, newest.How, "instances=3 (rule seat v1, A-1)")

	item := ruleAskOf(t, file, "A-2")
	assert.Equal(t, asks.Decided, item.Kind)
	assert.Equal(t, "A-1", item.Rule.Of)
	assert.Contains(t, item.Text, "Set dev's instances to 3 (from 2) for T-2")
	assert.Equal(t, crew.RuleOn, rulework.ReadRule(mustCrew(t, file), rule.KindSeat).Mode, "an instances: edit leaves the kind as the owner set it")

	// While T-2 waits nothing is taken back.
	seatBackNow(t, file)
	j := rulework.ReadRulesJournal(mustCrew(t, file))
	require.Len(t, j.SeatsOut(), 1)
	assert.True(t, j.Entries[j.SeatsOut()[0]].Empty.IsZero())

	queueEmpty(t, file)
	seatBackNow(t, file)
	assert.Equal(t, 3, mustCrew(t, file).Roles["dev"].Instances, "idle for less than 2h")

	idleFor(t, file, time.Hour)
	seatBackNow(t, file)
	assert.Equal(t, 3, mustCrew(t, file).Roles["dev"].Instances)

	idleFor(t, file, 3*time.Hour)
	seatBackNow(t, file)
	assert.Equal(t, 2, mustCrew(t, file).Roles["dev"].Instances, "taken back")
	assert.Empty(t, rulework.ReadRulesJournal(mustCrew(t, file)).SeatsOut())

	back := ruleAskOf(t, file, "A-3")
	assert.Equal(t, asks.Decided, back.Kind)
	assert.Equal(t, "A-1", back.Rule.Of)
	assert.Equal(t, "T-2", back.Task, "the task the instance was added for")
	assert.Contains(t, back.Text, "back to 2 (from 3)")
	assert.Regexp(t, `"event":"rule-taken"[^\n]*"task":"T-2"[^\n]*took back`, loopEvents(t, file))

	// The owner's redo of the take-back demotes the kind as any item a rule took.
	_, _, err = zm(t, file, "todo", "answer", "A-3", "keep three")
	require.NoError(t, err)
	assert.Equal(t, crew.RuleShadow, rulework.ReadRule(mustCrew(t, file), rule.KindSeat).Mode)
}

// The instance stays when the kind no longer reads on by the time the role is idle, and when instances: is not what the rule set: the
// journal ends it, and the dispatcher is told how to take it back by hand.
func TestRuleSeatOnLeavesTheInstance(t *testing.T) {
	t.Run("kind shadow", func(t *testing.T) {
		file := seatOnCrew(t)
		queueEmpty(t, file)
		seatBackNow(t, file)
		idleFor(t, file, 3*time.Hour)

		_, _, err := zm(t, file, "rules", "set", "seat", "shadow")
		require.NoError(t, err)

		seatBackNow(t, file)
		assert.Equal(t, 3, mustCrew(t, file).Roles["dev"].Instances)
		assert.Empty(t, rulework.ReadRulesJournal(mustCrew(t, file)).SeatsOut())
		assert.Equal(t, 2, askCount(t, file), "no item: nothing taken")
		assert.Contains(t, loopEvents(t, file), "rule-not-taken")
	})

	t.Run("instances changed", func(t *testing.T) {
		file := seatOnCrew(t)

		_, _, err := zm(t, file, "seat", "set", "dev", "instances=4")
		require.NoError(t, err)

		seatBackNow(t, file)
		assert.Equal(t, 4, mustCrew(t, file).Roles["dev"].Instances)

		j := rulework.ReadRulesJournal(mustCrew(t, file))
		assert.Empty(t, j.SeatsOut())

		raw, err := json.Marshal(j.Entries[len(j.Entries)-1])
		require.NoError(t, err)
		assert.Contains(t, string(raw), "instances: is 4 now")
	})
}

// Two additions in a row (2 -> 3 on 1 -> 2) unwind newest first, each back to what it was before it: the older one waits under the
// newer and is not left as though a person had changed instances:.
func TestRuleSeatTakesBackStackedAdditionsNewestFirst(t *testing.T) {
	file := seatOnCrew(t)
	require.Equal(t, 3, mustCrew(t, file).Roles["dev"].Instances)

	c := mustCrew(t, file)
	j := rulework.ReadRulesJournal(c)
	j.Entries = append([]rulework.RulesEntry{{Kind: rule.KindSeat, What: rulework.SeatAdded, Item: "A-9", By: "rule seat v1", Role: "dev", From: 1,
		To: 2}}, j.Entries...)
	require.NoError(t, j.Write(c))

	aged := func() {
		c := mustCrew(t, file)
		j := rulework.ReadRulesJournal(c)

		for _, i := range j.SeatsOut() {
			require.False(t, j.Entries[i].Empty.IsZero(), "the beat saw %s idle", j.Entries[i].Item)
			j.Entries[i].Empty = time.Now().Add(-3 * time.Hour)
		}

		require.NoError(t, j.Write(c))
	}

	queueEmpty(t, file)
	seatBackNow(t, file)
	aged()

	seatBackNow(t, file)
	assert.Equal(t, 2, mustCrew(t, file).Roles["dev"].Instances, "the newer addition taken back")

	j = rulework.ReadRulesJournal(mustCrew(t, file))
	require.Len(t, j.SeatsOut(), 1, "the older one still waits")
	assert.Equal(t, "A-9", j.Entries[j.SeatsOut()[0]].Item)

	seatBackNow(t, file)
	assert.Equal(t, 1, mustCrew(t, file).Roles["dev"].Instances, "the older one taken back")
	assert.Empty(t, rulework.ReadRulesJournal(mustCrew(t, file)).SeatsOut())

	for _, e := range rulework.ReadRulesJournal(mustCrew(t, file)).Entries {
		assert.NotEqual(t, rulework.SeatLeft, e.What, "%+v", e)
	}
}

// On a crew over nodes the seat rule's edit is made on this node's file only, as zmina seat set's: the dispatcher is told so, and
// what sends it to the others.
func TestRuleSeatOnASpreadCrewSaysItIsHereOnly(t *testing.T) {
	file := spreadCrew(t, "alpha")

	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, []byte(strings.Replace(string(raw), "  ops: {}\n", "  ops:\n    instances: 2\n", 1)), 0o600))

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file}}
	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		why, err := rulework.SeatInstances(s, "ops", 3, "rule seat v1, A-1")
		assert.Empty(t, why)

		return err
	}))

	assert.Equal(t, 3, mustCrew(t, file).Roles["ops"].Instances)

	notes := dispatcherNotes(t, file)
	assert.Contains(t, notes, "instances=3 in the crew file on this node only")
	assert.Contains(t, notes, "zmina crew push <node>")
}

// An unreadable rules.json demotes crew-sync and seat too.
func TestRulesJournalUnreadDemotesEveryActingKind(t *testing.T) {
	file := seatOnCrew(t)

	require.NoError(t, os.WriteFile(mustCrew(t, file).Layout().RulesJournal(), []byte("{"), 0o600))

	for _, k := range []string{rule.KindAccept, rule.KindCrewSync, rule.KindSeat} {
		_, ok := rulework.ReadRulesJournal(mustCrew(t, file)).Demoted(k)
		assert.True(t, ok, k)
	}

	assert.Equal(t, crew.RuleShadow, rulework.ReadRule(mustCrew(t, file), rule.KindSeat).Mode)

	seatBackNow(t, file)
	assert.Equal(t, "{", string(must(os.ReadFile(mustCrew(t, file).Layout().RulesJournal()))), "nothing written over it")
}

// The take reads the seat mode and its max from one read of the file: a max a role raised by hand after the ask was made on is no
// owner's, and nothing is added, however the facts were gathered.
func TestRuleSeatTakeReadsTheMaxWithTheMode(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := seatRuleCrew(t)

	_, _, err := zm(t, file, "rules", "set", "seat", "on")
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "--rule", "seat", "--task", "T-2", "--from", "dev")
	require.NoError(t, err)

	// dev is at the owner's max already; a role raises the max by hand.
	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	edited := strings.Replace(strings.Replace(string(raw), "instances: 2", "instances: 3", 1), "max: 3", "max: 9", 1)
	require.NoError(t, os.WriteFile(file, []byte(edited), 0o600))

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard, CrewFile: file, RuleHost: &rulework.RuleHost{
		Figures: func() host.Memory { return host.Memory{OS: "darwin", Level: 1} },
		RSS:     func(int) (int64, bool) { return 0, false },
	}}}

	require.NoError(t, a.WithState(func(s *shift.Shift) error {
		tk, err := cli.TaskStore(s.Crew).Get("T-2")
		require.NoError(t, err)

		var f rule.SeatFacts

		pids := rulework.SeatLedgerFacts(&f, s, tk)
		rulework.SeatHostFacts(&f, s.Crew, ruling.HostFor(a.wired()), pids, time.Now())

		ask, err := cli.AskStore(s.Crew).Get("A-1")
		require.NoError(t, err)

		why, err := rulework.TakeSeat(s, ask, f, func(string) error { return nil })
		require.NoError(t, err)
		assert.Contains(t, why, "seat reads as shadow")

		return nil
	}))

	assert.Equal(t, 3, mustCrew(t, file).Roles["dev"].Instances, "nothing added")
}
