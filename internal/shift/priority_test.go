package shift

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/task"
)

// heldForMemory is a crew of rank 2 whose designer the beat held for the host being short of memory, with the priority rule in
// mode, and another crew of rank 1 holding a start while others says so.
func heldForMemory(t *testing.T, mode crew.RuleMode, others *[]rule.PriorityCrew) fix {
	t.Helper()

	f := crashed(t, "")
	f.s.Crew.Rank = 2
	f.s.Priority = &Priority{Mode: mode, Crew: "acme-office", Others: func(time.Time) ([]rule.PriorityCrew, []string) {
		return *others, nil
	}}

	f.s.MemoryLow = "low"
	require.False(t, startedIn(f.s.Tick(), "designer"))
	require.True(t, f.s.State.RecordNotified[memoryLowKey])

	f.s.MemoryLow = ""
	*f.now = f.now.Add(time.Minute)

	return f
}

func priorityWaits(st *State) bool {
	for key := range st.RecordNotified {
		if strings.HasPrefix(key, priorityWaitPrefix) {
			return true
		}
	}

	return false
}

// In shadow the rule is judged once memory is enough again and said in the log; the start goes as without it.
func TestPriorityInShadowStartsAsBefore(t *testing.T) {
	others := []rule.PriorityCrew{{Crew: "acme", Rank: 1}}
	f := heldForMemory(t, crew.RuleShadow, &others)

	assert.True(t, startedIn(f.s.Tick(), "designer"))
	assert.Equal(t, 1, f.ev.count("designer", "rule-shadow"))
	assert.Equal(t, 1, f.ev.count("designer", "start-held"), "the memory hold alone")
	assert.False(t, priorityWaits(f.s.State))
}

// On, the crew lets a crew of a lower rank holding a start go first: it starts nothing that beat, says it once and keeps saying it
// holds a start; the beat after that crew has started (it holds none any more), it starts.
func TestPriorityOnLetsTheLowerRankGoFirst(t *testing.T) {
	others := []rule.PriorityCrew{{Crew: "acme", Rank: 1}}
	f := heldForMemory(t, crew.RuleOn, &others)

	did := f.s.Tick()
	assert.False(t, startedIn(did, "designer"), "%v", did)
	assert.Equal(t, 2, f.ev.count("designer", "start-held"))
	assert.True(t, priorityWaits(f.s.State), "the others see it holds a start")
	assert.True(t, f.s.State.HoldsStart(*f.now))
	assert.True(t, slices.ContainsFunc(f.s.State.Notes, func(n string) bool {
		return strings.Contains(n, "designer: not started yet, rule priority v1 lets another crew start first: acme (rank 1, no task waiting) before acme-office (rank 2")
	}), "%v", f.s.State.Notes)

	*f.now = f.now.Add(time.Minute)
	assert.False(t, startedIn(f.s.Tick(), "designer"), "acme still holds its start")
	assert.Equal(t, 2, f.ev.count("designer", "start-held"), "said once a row")

	others = nil
	*f.now = f.now.Add(time.Minute)
	assert.True(t, startedIn(f.s.Tick(), "designer"))
	assert.False(t, priorityWaits(f.s.State), "the row ends")
}

// On, a crew that keeps holding a start holds this one back PriorityWaitMax at most.
func TestPriorityOnWaitsTenMinutesAtMost(t *testing.T) {
	others := []rule.PriorityCrew{{Crew: "acme", Rank: 1}}
	f := heldForMemory(t, crew.RuleOn, &others)

	began := *f.now
	for *f.now = began; f.now.Sub(began) < rule.PriorityWaitMax; *f.now = f.now.Add(time.Minute) {
		require.False(t, startedIn(f.s.Tick(), "designer"), "%s", f.now.Sub(began))
	}

	assert.True(t, startedIn(f.s.Tick(), "designer"))
	assert.False(t, priorityWaits(f.s.State))
}

// On, with no rank in this crew or the other, the crew of the higher rank number, or no other crew holding a start, it starts as
// without the rule.
func TestPriorityOnStartsWhenNothingGoesBefore(t *testing.T) {
	cases := map[string]struct {
		rank   crew.Rank
		others []rule.PriorityCrew
	}{
		"no rank anywhere":    {0, []rule.PriorityCrew{{Crew: "acme"}}},
		"this crew first":     {2, []rule.PriorityCrew{{Crew: "acme", Rank: 3}}},
		"no other crew holds": {2, nil},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := heldForMemory(t, crew.RuleOn, &c.others)
			f.s.Crew.Rank = c.rank

			assert.True(t, startedIn(f.s.Tick(), "designer"))
			assert.False(t, priorityWaits(f.s.State))
		})
	}
}

// A start the beat did not come into holding for memory is not judged: the rule is only for the start after a shortage.
func TestPriorityJudgesOnlyAfterAShortage(t *testing.T) {
	called := false
	f := crashed(t, "")
	f.s.Crew.Rank = 2
	f.s.Priority = &Priority{Mode: crew.RuleOn, Crew: "acme-office", Others: func(time.Time) ([]rule.PriorityCrew, []string) {
		called = true

		return []rule.PriorityCrew{{Crew: "acme", Rank: 1}}, nil
	}}

	assert.True(t, startedIn(f.s.Tick(), "designer"))
	assert.False(t, called)
}

func TestWaitingTask(t *testing.T) {
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	st := &State{Roles: map[string]*RoleState{"dev": {Up: true}, "designer": {}}}

	tasks := []task.Task{
		{ID: "T-1", Role: "dev", State: task.Open, Created: at.Add(-3 * time.Hour)},
		{ID: "T-2", Role: "designer", State: task.Open, Created: at.Add(-2 * time.Hour), StateAt: at.Add(-10 * time.Minute)},
		{ID: "T-3", Role: "designer#2", State: task.Open, Created: at.Add(-time.Hour)},
		{ID: "T-4", Role: "designer", State: task.Waiting, Created: at.Add(-5 * time.Hour)},
	}

	id, since := WaitingTask(tasks, st)
	assert.Equal(t, "T-3", id, "a role up holds no waiting task; a reopen counts from its last state change")
	assert.Equal(t, at.Add(-time.Hour), since)

	id, since = WaitingTask(tasks[:1], st)
	assert.Empty(t, id)
	assert.True(t, since.IsZero())
}

func TestHoldsStart(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	held := &State{LastTick: now.Add(-time.Minute), RecordNotified: map[string]bool{memoryLowKey: true}}
	assert.True(t, held.HoldsStart(now))

	waits := &State{LastTick: now.Add(-time.Minute), RecordNotified: map[string]bool{priorityWaitPrefix + "1780000000": true}}
	assert.True(t, waits.HoldsStart(now))

	stale := &State{LastTick: now.Add(-priorityFresh - time.Second), RecordNotified: map[string]bool{memoryLowKey: true}}
	assert.False(t, stale.HoldsStart(now), "a ticker that stood still holds nothing back")

	stopped := &State{LastTick: now, Stopped: now, RecordNotified: map[string]bool{memoryLowKey: true}}
	assert.False(t, stopped.HoldsStart(now))

	assert.False(t, (&State{LastTick: now}).HoldsStart(now))
}
