package shift

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
)

// sourceAs makes the shift read its crew file's source as src, and counts the reads.
func sourceAs(f fix, src *crew.Source) *int {
	n := 0
	f.s.SourceOf = func() crew.Source { n++; return *src }

	return &n
}

// A crew file not committed in git starts nothing, by any way that starts a role: the refusal names why, nothing is started or
// recorded. Committed, the same starts go.
func TestNothingStartsFromACrewFileNotCommitted(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	src := &crew.Source{File: "/office/crew.yaml", Repo: "/office", Rel: "crew.yaml", State: crew.SourceModified}
	sourceAs(f, src)

	for _, c := range []struct {
		name  string
		start func(role string) error
	}{
		{"up", f.s.Up},
		{"upWith", func(r string) error { return f.s.UpWith(r, UpOptions{Fresh: true}) }},
		{"upFor", func(r string) error { return f.s.upFor(r, UpOptions{}) }},
		{"a hand's up with its tasks", func(r string) error { return f.s.UpHanding(r, UpOptions{}) }},
	} {
		err := c.start("designer")
		require.Error(t, err, c.name)
		assert.Contains(t, err.Error(), "designer: not started: the crew file (crew.yaml in /office) has changes not committed", c.name)
	}

	assert.Empty(t, f.tm.starts)
	assert.True(t, f.s.State.Role("designer").Started.IsZero())

	f.s.sourceRead = nil
	src.State = crew.SourceClean
	require.NoError(t, f.s.Up("designer"))
	assert.Equal(t, []string{"designer"}, f.tm.starts)
}

// A restart is refused before it ends anything: the session would not start again.
func TestARestartIsRefusedWhileTheCrewFileIsNotCommitted(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	require.NoError(t, f.s.Up("designer"))

	sourceAs(f, &crew.Source{File: "/crew.yaml", State: crew.SourceNoRepo})
	f.s.sourceRead = nil

	_, err := f.s.RestartOptions("designer", false, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "designer: not restarted, it would not start again: the crew file /crew.yaml is in no git repository")
	assert.True(t, f.tm.Has("designer"), "nothing was ended")
}

// The ticker starts no seat from a crew file not committed, counts no failed try (no seat is marked broken however many beats),
// and tells the dispatcher once; committed, the seats come up, and the same trouble later is told again.
func TestTheBeatWaitsForACommittedCrewFileAndTellsOnce(t *testing.T) {
	f, _ := placedFixture(t, spreadYAML, "alpha")
	src := &crew.Source{File: "/office/crew.yaml", Repo: "/office", Rel: "crew.yaml", State: crew.SourceUntracked,
		Branch: "main", Upstream: "origin/main"}
	reads := sourceAs(f, src)

	for range 8 {
		*f.now = f.now.Add(5 * time.Minute)
		f.s.Tick()
	}

	assert.Empty(t, f.tm.starts, "neither the dispatcher nor a keep: always seat")
	assert.False(t, f.s.State.Role("ops").Broken)
	assert.Zero(t, f.s.State.Role("ops").QuickEnds)
	assert.Equal(t, 1, eventsOf(f, "source"), "one note however many beats")
	assert.Contains(t, eventDetails(f, "source"), "crew file: no role starts: the crew file (crew.yaml in /office) is not committed")
	assert.Equal(t, 8, *reads, "read once a beat")

	src.State = crew.SourceClean
	*f.now = f.now.Add(5 * time.Minute)
	f.s.Tick()
	assert.ElementsMatch(t, []string{"dispatcher", "ops"}, f.tm.starts)

	for k := range f.s.State.RecordNotified {
		assert.False(t, strings.HasPrefix(k, sourcePrefix), "a trouble gone is forgotten: %s", k)
	}

	src.State = crew.SourceModified
	*f.now = f.now.Add(5 * time.Minute)
	f.s.Tick()
	assert.Equal(t, 2, eventsOf(f, "source"))
}

// A clone behind its remote, or with commits not pushed, still runs what it holds; each is one note while it lasts.
func TestTheBeatTellsADriftOnce(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	src := &crew.Source{File: "/office/crew.yaml", Repo: "/office", Rel: "crew.yaml", State: crew.SourceClean,
		Branch: "main", Upstream: "origin/main", Head: "0123456789", Behind: 2}
	sourceAs(f, src)

	f.s.Tick()
	f.s.Tick()
	assert.Equal(t, 1, eventsOf(f, "source"))
	assert.Contains(t, eventDetails(f, "source"), "2 commits behind origin/main")

	src.Behind, src.Ahead = 0, 1
	f.s.Tick()
	assert.Equal(t, 2, eventsOf(f, "source"))
	assert.Contains(t, eventDetails(f, "source"), "1 commit not pushed")
}

// One seat per role: a role another node of the crew lately told up is not started here, by hand or by the beat, unless the file
// runs a copy of it on each node.
func TestARoleUpOnAnotherNodeIsNotStartedHere(t *testing.T) {
	f, _ := placedFixture(t, spreadYAML, "alpha")
	f.s.PeerHeld = func() map[string][]string { return map[string][]string{"ops": {"beta"}, "docs": {"beta"}} }

	err := f.s.Up("docs")
	require.Error(t, err)
	assert.Equal(t, "docs: not started: it is up on beta, and a role has one seat (the crew file places it on alpha): "+
		"zmina down docs there first, or work through it there", err.Error())

	for range 6 {
		*f.now = f.now.Add(5 * time.Minute)
		f.s.Tick()
	}

	assert.Equal(t, []string{"dispatcher"}, f.tm.starts, "ops, keep: always, waits while beta holds it")
	assert.False(t, f.s.State.Role("ops").Broken)

	// A role whose place lists both nodes runs a copy on each.
	g, _ := placedFixture(t, strings.Replace(spreadYAML, "  docs: {}", "  docs: {place: [alpha, beta]}", 1), "alpha")
	g.s.PeerHeld = func() map[string][]string { return map[string][]string{"docs": {"beta"}} }
	require.NoError(t, g.s.Up("docs"))
}
