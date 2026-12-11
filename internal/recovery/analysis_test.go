package recovery

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/events"
	"github.com/stretchr/testify/require"
)

func TestInterventionNeedsFreshEvidenceForTheSameTaskAndSeat(t *testing.T) {
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	var evs []events.Event
	add := func(minute int, event, role, id, detail string) {
		evs = append(evs, events.Event{TS: start.Add(time.Duration(minute) * time.Minute), Event: event, Role: role, Task: id, Detail: detail})
	}
	old, newRev := strings.Repeat("a", 64), strings.Repeat("b", 64)
	add(-3, "task", "dev", "T-1", "new: example")
	add(-2, "accepted", "dev", "T-1", "packet")
	add(-1, "checkpoint", "dev", "T-1", old)
	add(1, "pass-step", "dispatcher", "", "model: tell dev: try another approach")
	add(2, "checkpoint", "dev", "T-1", old+" (worker-reported)")
	add(3, "result", "dev#2", "T-1", newRev)
	add(4, "result", "dev", "T-2", newRev)
	add(5, "accepted", "dev", "T-1", "packet")
	add(6, "restarted", "dev", "T-1", "context threshold")
	add(8, "checkpoint", "dev", "T-1", newRev)
	add(9, "restarted", "dev", "T-4", "task done: T-4, context high")
	add(10, "task", "dev#2", "T-1", "role dev#2, note: next")
	add(11, "pass-step", "dispatcher", "", "model: reassign T-1 from dev to dev#2 (blocked)")
	add(12, "accepted", "dev#2", "T-1", "second packet")
	add(13, "task", "dev", "T-1", "done")
	add(14, "task", "dev#2", "T-1", "done")
	add(16, "pass-step", "dispatcher", "", "model: tell dev: check T-2")
	add(17, "go-on", "dev", "T-5", "compacted")
	add(105, "recovery-resume", "dev", "T-6", "generation 1")
	add(120, "task", "dev", "T-6", "done")
	slices.Reverse(evs)
	r := Analyze(evs, start, start.Add(2*time.Hour), time.Hour)
	require.Len(t, r.Interventions, 6)
	require.Equal(t, "superseded", r.Interventions[0].Outcome)
	require.Equal(t, "checkpoint", r.Interventions[1].Evidence)
	require.EqualValues(t, 120, r.Interventions[1].Seconds)
	require.Equal(t, "reassign", r.Interventions[2].Kind)
	require.Equal(t, "pass-step", r.Interventions[2].Source)
	require.Equal(t, "superseded", r.Interventions[2].Outcome, "a close by a different seat is not progress")
	require.Equal(t, "unbound", r.Interventions[3].Outcome)
	require.Equal(t, "no-progress", r.Interventions[4].Outcome)
	require.Equal(t, "pending", r.Interventions[5].Outcome)
}

func TestReassignmentUsesDestinationAndAmbiguousTellStaysUnbound(t *testing.T) {
	at := time.Now().UTC()
	evs := []events.Event{
		{TS: at, Event: "accepted", Role: "dev", Task: "T-1"},
		{TS: at, Event: "accepted", Role: "dev", Task: "T-2"},
		{TS: at, Event: "pass-step", Detail: "order idle: tell dev: check T-1"},
		{TS: at, Event: "task", Role: "lead", Task: "T-1", Detail: "role lead, note: reviewed"},
		{TS: at.Add(time.Minute), Event: "task", Role: "lead", Task: "T-1", Detail: "done, note: confirmed"},
	}
	r := Analyze(evs, at, at.Add(2*time.Hour), time.Hour)
	require.Equal(t, []Tally{{Kind: "nudge", Unbound: 1}, {Kind: "reassign", Progress: 1}}, r.Totals)
	require.Equal(t, "done", r.Interventions[1].Evidence)
}

func TestClustersSeparateReopensAndAckIDs(t *testing.T) {
	at := time.Now().UTC()
	var evs []events.Event
	for _, e := range []events.Event{
		{Event: "renoted", Role: "dev", Detail: "S-1 same"},
		{Event: "renoted", Role: "dev", Detail: "S-1 changed"},
		{Event: "renoted", Role: "dev", Detail: "S-2 same"},
		{Event: "renoted", Role: "dev", Detail: "unknown id"},
		{Event: "tool-loop", Role: "dev", Task: "T-1"},
		{Event: "tool-loop", Role: "dev", Task: "T-1"},
		{Event: "task", Role: "dev", Task: "T-1", Detail: "done"},
		{Event: "task", Role: "dev", Task: "T-1", Detail: "open"},
		{Event: "tool-loop", Role: "dev", Task: "T-1"},
		{Event: "stuck", Role: "dev", Task: "T-1,T-2"},
	} {
		e.TS = at
		evs = append(evs, e)
	}
	r := Analyze(evs, at, at.Add(time.Hour), time.Hour)
	require.Equal(t, []Cluster{
		{Cause: "busy-timeout", Events: 1, Unbound: 1},
		{Cause: "identical-tool-errors", Events: 3, Cases: 2},
		{Cause: "unacknowledged-line", Events: 4, Cases: 2, Unbound: 1},
	}, r.Causes)
}

func TestClustersLinkOnlySameTaskEpisodeWithConcreteEvidence(t *testing.T) {
	at := time.Now().UTC()
	evs := []events.Event{
		{TS: at, Event: "tool-loop", Role: "dev", Task: "T-1"},
		{TS: at.Add(time.Minute), Event: "stuck", Role: "dev", Task: "T-1"},
		{TS: at.Add(2 * time.Minute), Event: "stuck", Role: "dev#2", Task: "T-1"},
		{TS: at.Add(3 * time.Minute), Event: "checkpoint", Role: "dev", Task: "T-1", Detail: strings.Repeat("a", 64)},
		{TS: at.Add(4 * time.Minute), Event: "stuck", Role: "dev", Task: "T-1"},
		{TS: at.Add(5 * time.Minute), Event: "recovery-held", Role: "dev", Task: "T-1", Detail: "no current readable checkpoint"},
	}
	r := Analyze(evs, at, at.Add(2*time.Hour), time.Hour)
	require.Equal(t, []Cluster{
		{Cause: "busy-timeout", Events: 2, Cases: 2},
		{Cause: "checkpoint-unavailable", Events: 1, Cases: 1},
		{Cause: "identical-tool-errors", Events: 2, Cases: 1, Linked: 1},
	}, r.Causes)
}

// A week of local incidents contained seven idle notices but four distinct
// work episodes. The exact task text and the original crews are immaterial.
func TestIdleIncidentCountSeparatesWorkEpisodesFromRepeatedNotices(t *testing.T) {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	var evs []events.Event
	add := func(id, kind, detail string) {
		evs = append(evs, events.Event{Role: "dev", Task: id, Event: kind, TS: at, Detail: detail})
		at = at.Add(time.Minute)
	}
	start := at
	for _, id := range []string{"T-1", "T-2"} {
		add(id, "idle-holding", "")
		add(id, "idle-holding", "")
		add(id, "checkpoint", strings.Repeat("a", 64))
		add(id, "idle-holding", "")
	}
	add("T-2", "idle-holding", "")
	r := Analyze(evs, start, at, time.Hour)
	require.Equal(t, []Cluster{{Cause: "idle-with-open-task", Events: 7, Cases: 4}}, r.Causes)
}
