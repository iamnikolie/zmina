package shift

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/registry"
)

// heavyStart is a fresh start of a size whose largest part is the memory index.
func heavyStart(context int) registry.Start {
	return registry.Start{Context: context, Rest: 17_000, Parts: []registry.StartPart{
		{Kind: registry.StartMemory, Label: "/ns/projects/p/memory/MEMORY.md", Tokens: 11_000},
		{Kind: registry.StartSkills, Label: "the skill list", Tokens: 10_000},
	}}
}

// startItems are the open todo items about heavy starts.
func startItems(store *asks.Store) []asks.Ask {
	var out []asks.Ask

	for _, a := range store.Pending() {
		if a.By == startAskBy {
			out = append(out, a)
		}
	}

	return out
}

// A fresh start over start_max puts one look on the owner's todo that names the role, its size and the largest parts;
// zmina closes it once the starts are under the limit, and opens it again when one is over once more.
func TestHeavyStartIsOnTheOwnersTodoOnceAndClosesItself(t *testing.T) {
	f := restarting(t, "", 100_000, time.Minute)
	store := &asks.Store{Dir: f.s.Crew.Layout().Asks()}
	f.s.Asks = store
	f.rg.starts = map[string]registry.Start{"sid-designer": heavyStart(54_000)}

	did := f.s.startSize(*f.now)
	require.Len(t, did, 1)
	assert.Contains(t, did[0], "fresh sessions start at 54k tokens, start_max 40k")

	items := startItems(store)
	require.Len(t, items, 1)
	assert.Equal(t, asks.Look, items[0].Class, "nothing to answer")
	assert.Equal(t, asks.Check, items[0].Kind)
	assert.Contains(t, items[0].Text, "designer 54k")
	assert.Contains(t, items[0].Text, "Largest: /ns/projects/p/memory/MEMORY.md 11k, the skill list 10k.")
	assert.Contains(t, items[0].Text, "zmina doctor")

	assert.Empty(t, f.s.startSize(*f.now), "told once")
	assert.Len(t, startItems(store), 1)

	// The start came under the limit: zmina closes the item.
	f.rg.starts["sid-designer"] = heavyStart(30_000)
	did = f.s.startSize(*f.now)
	require.Len(t, did, 1)
	assert.Contains(t, did[0], "under start_max 40k again")
	assert.Empty(t, startItems(store))

	all, _, err := store.Scan()
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.True(t, strings.HasSuffix(all[0].Answer, startClosed), all[0].Answer)

	// Over again: told again.
	f.rg.starts["sid-designer"] = heavyStart(54_000)
	require.Len(t, f.s.startSize(*f.now), 1)
	require.Len(t, startItems(store), 1)
}

// An item the owner closed is not opened again for a start that is no more than a tenth heavier than it said.
func TestHeavyStartTheOwnerClosedWaitsUntilItGrows(t *testing.T) {
	f := restarting(t, "", 100_000, time.Minute)
	store := &asks.Store{Dir: f.s.Crew.Layout().Asks()}
	f.s.Asks = store
	f.rg.starts = map[string]registry.Start{"sid-designer": heavyStart(54_000)}

	require.Len(t, f.s.startSize(*f.now), 1)
	id := startItems(store)[0].ID
	_, err := store.CloseBy(id, asks.Done, "known, leave it", "owner", *f.now)
	require.NoError(t, err)

	f.rg.starts["sid-designer"] = heavyStart(59_000)
	assert.Empty(t, f.s.startSize(*f.now), "within a tenth of what the owner saw")
	assert.Empty(t, startItems(store))

	f.rg.starts["sid-designer"] = heavyStart(60_000)
	require.Len(t, f.s.startSize(*f.now), 1)
	assert.Contains(t, startItems(store)[0].Title, "start at 60k tokens")
}

// start_max off measures nothing; a role whose session has no reply yet is not measured.
func TestStartSizeOffAndUnmeasured(t *testing.T) {
	f := restarting(t, "start_max: \"off\"\n", 100_000, time.Minute)
	store := &asks.Store{Dir: f.s.Crew.Layout().Asks()}
	f.s.Asks = store
	f.rg.starts = map[string]registry.Start{"sid-designer": heavyStart(90_000)}
	assert.Empty(t, f.s.startSize(*f.now))
	assert.Empty(t, store.Pending())

	g := restarting(t, "start_max: 60k\n", 100_000, time.Minute)
	g.s.Asks = &asks.Store{Dir: g.s.Crew.Layout().Asks()}
	g.rg.starts = map[string]registry.Start{"sid-designer": heavyStart(54_000)}
	assert.Empty(t, g.s.startSize(*g.now), "under its own start_max")

	g.rg.starts = map[string]registry.Start{}
	assert.Empty(t, g.s.startSize(*g.now), "no reply yet")
}

// The advice names what takes each large part down, and the skill list's by whether the crew file trims it.
func TestStartAdvice(t *testing.T) {
	st := heavyStart(54_000)
	st.Parts = append(st.Parts,
		registry.StartPart{Kind: registry.StartHook, Label: "hook plugin.sh", Tokens: 1500},
		registry.StartPart{Kind: registry.StartInstructions, Label: "/repo/CLAUDE.md", Tokens: 1200})

	advice := StartAdvice(st, false)
	require.Len(t, advice, 3, "the small CLAUDE.md is left alone")
	assert.Contains(t, advice[0], "MEMORY.md (11k): the memory index")
	assert.Contains(t, advice[1], "skills: {listing: 9k}")
	assert.Contains(t, advice[2], "hook plugin.sh adds 1k")
	assert.Contains(t, StartAdvice(st, true)[1], "trimmed and still large")
	assert.Equal(t, "Claude Code's own prompt and tools 17k", StartLargest(registry.Start{Rest: 17_000}, 3))
}
