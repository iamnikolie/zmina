package pass

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/stretchr/testify/require"
)

func TestOrdersReplayRespectsOnceLadderAndRealBatchBoundary(t *testing.T) {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	var evs []events.Event
	add := func(m int, kind, detail string) {
		evs = append(evs, events.Event{TS: at.Add(time.Duration(m) * time.Minute), Role: "dispatcher", Event: kind, Detail: detail})
	}
	add(-5, "told", "[zmina] dev: idle for 16m, holds T-1 open, waiting on nothing")
	add(1, "told", "[zmina] dev: idle for 20m, holds T-1 open, waiting on nothing")
	add(2, "told", "[zmina] dev: repeated tool failure (3 identical calls and errors) on T-1")
	add(3, "told", "[zmina] dev: repeated tool failure (3 identical calls and errors) on T-1")
	add(4, "told", "[zmina] dev: idle for 16m, holds T-2 open, waiting on nothing")
	add(5, "told", "[zmina] remote dev: idle for 16m, holds T-1 open, waiting on nothing")
	add(6, "pass-step", "model: tell dev: private content")
	add(7, "pass-step", "order unknown: something new")
	add(8, "pass-step", "model: owner A-1: question")
	add(9, "seen", "[zmina] dev: ended")
	base := Rules{Roles: []string{"dispatcher", "dev"}}
	candidate := base
	candidate.Dispatch = &crew.Dispatch{Orders: []crew.Order{
		{ID: "idle", When: crew.OrderWhen{Notice: "idle-holding"}, Do: crew.OrderDo{Tell: "Check {task}", OncePer: "task"}},
		{ID: "loop", When: crew.OrderWhen{Notice: "loop"}, Do: crew.OrderDo{Restart: true}},
	}}
	original := slices.Clone(evs)
	result := Replay(evs, "dispatcher", base, &candidate, at, at.Add(time.Hour))
	require.Equal(t, 5, result.Batches)
	require.Equal(t, 5, result.Current.NeedsModel)
	require.Equal(t, 1, result.Candidate.Suppressed)
	require.Equal(t, 1, result.Candidate.Steps[OpRestart])
	require.Equal(t, 2, result.Candidate.Refused)
	require.Equal(t, 1, result.Candidate.NeedsModel)
	require.Equal(t, 4, result.Changed)
	require.Equal(t, map[string]int{OpTell: 1, OpOwner: 1}, result.Recorded)
	require.Equal(t, 1, result.Unparsed)
	require.Equal(t, original, evs)
	slices.Reverse(evs)
	require.Equal(t, result, Replay(evs, "dispatcher", base, &candidate, at, at.Add(time.Hour)))
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "private content")
	require.NotContains(t, string(raw), "waiting on nothing")
}
