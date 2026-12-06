package crew

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Who last set a kind's mode is the newest version that changed it: the owner's hand only when a zmina command from his shell made
// that version. An edit zmina only noticed, one not recorded yet, a role's command, and a change older than the history are not.
func TestRuleWriter(t *testing.T) {
	path, h := historyFixture(t)
	base, _ := os.ReadFile(path)
	on := []byte("rules: {accept: on}\n" + string(base))

	writer := func() RuleWriter {
		t.Helper()

		raw, err := os.ReadFile(path)
		require.NoError(t, err)

		w, err := h.RuleWriter(raw, "accept")
		require.NoError(t, err)

		return w
	}

	// An edit zmina has not recorded yet.
	require.NoError(t, os.WriteFile(path, on, 0o600))
	assert.True(t, writer().Unseen)
	assert.False(t, writer().ByOwner())
	assert.Contains(t, writer().Says(), "not recorded yet")

	// The first look: the change is older than the history.
	_, err := h.Notice(on)
	require.NoError(t, err)
	assert.False(t, writer().Found)
	assert.Contains(t, writer().Says(), "before the oldest version")

	// Back to none by the owner's hand, then on by a role's command: a role's.
	_, err = h.Commit(path, base, ByHand, "zmina rules set accept off")
	require.NoError(t, err)
	_, err = h.Commit(path, on, "dev", "zmina crew pull node1")
	require.NoError(t, err)
	assert.Equal(t, "dev", writer().By)
	assert.False(t, writer().ByOwner())
	assert.Contains(t, writer().Says(), "by dev (zmina crew pull node1)")

	// A later change of something else keeps the writer of the kind's mode.
	_, err = h.Commit(path, []byte(string(on)+"  dev:\n"), ByHand, "zmina seat add dev")
	require.NoError(t, err)
	assert.Equal(t, "dev", writer().By)

	// An edit by hand zmina noticed: nobody it can name.
	shadow := []byte(strings.Replace(string(on), "accept: on", "accept: shadow", 1) + "  dev:\n")
	require.NoError(t, os.WriteFile(path, shadow, 0o600))
	_, err = h.Notice(shadow)
	require.NoError(t, err)
	assert.False(t, writer().ByOwner())
	assert.Contains(t, writer().Says(), "by nobody zmina can name ("+HowHand+")")

	// The owner's command.
	_, err = h.Commit(path, []byte(string(on)+"  dev:\n"), ByHand, "zmina rules set accept on")
	require.NoError(t, err)
	assert.True(t, writer().ByOwner())
}

// SetRule writes a kind's mode into rules:, keeping the rest of the file; off takes the kind out and an empty block goes.
func TestEditSetRule(t *testing.T) {
	path := write(t, "# the crew\nrules: off # none yet\n"+loopRoles)

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.SetRule("accept", RuleOn))
	require.NoError(t, e.SaveCrewKeys())

	c, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, RuleOn, c.Rules.Mode("accept"))

	raw, _ := os.ReadFile(path)
	assert.Contains(t, string(raw), "# the crew")
	assert.Contains(t, string(raw), "# none yet")

	require.NoError(t, e.SetRule("seat", RuleShadow))
	require.NoError(t, e.SetRule("accept", RuleOff))
	require.NoError(t, e.SaveCrewKeys())

	c, err = Load(path)
	require.NoError(t, err)
	assert.Equal(t, []string{"seat shadow"}, c.Rules.Set())

	require.NoError(t, e.SetRule("seat", RuleOff))
	require.NoError(t, e.SaveCrewKeys())

	raw, _ = os.ReadFile(path)
	assert.NotContains(t, string(raw), "rules:")

	// seat's block keeps its max.
	path = write(t, "rules: {seat: {mode: shadow, max: 3}}\n"+loopRoles)
	e2, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e2.SetRule("seat", RuleOn))
	require.NoError(t, e2.SaveCrewKeys())

	c, err = Load(path)
	require.NoError(t, err)
	assert.Equal(t, RuleOn, c.Rules.Mode("seat"))
	assert.Equal(t, 3, c.Rules.SeatMax())

	assert.Error(t, e.SetRule("deploy", RuleOn))
	assert.Error(t, e.SetRule("accept", "maybe"))
}

// SetRule writes a kind read by meaning into rules.criteria, SetPings rules.pings; off and 0 take them out, and what is left
// empty goes.
func TestEditSetRuleCriteriaAndPings(t *testing.T) {
	path := write(t, "rules: {accept: shadow}\n"+loopRoles)

	e, err := Open(path)
	require.NoError(t, err)
	require.NoError(t, e.SetRule("criteria:card", RuleOn))
	require.NoError(t, e.SetPings(2))
	require.NoError(t, e.SaveCrewKeys())

	c, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, RuleOn, c.Rules.Mode("criteria:card"))
	assert.Equal(t, 2, c.Rules.Pings())
	assert.Equal(t, RuleShadow, c.Rules.Mode("accept"))

	raw, _ := os.ReadFile(path)
	assert.Contains(t, string(raw), "pings: 2", "pings is a number, not a quoted word")

	require.NoError(t, e.SetRule("criteria:card", RuleOff))
	require.NoError(t, e.SetPings(0))
	require.NoError(t, e.SetRule("accept", RuleOff))
	require.NoError(t, e.SaveCrewKeys())

	raw, _ = os.ReadFile(path)
	assert.NotContains(t, string(raw), "rules:")

	assert.ErrorContains(t, e.SetRule("criteria:Card", RuleOn), `rules has no kind "criteria:Card"`)
	assert.ErrorContains(t, e.SetPings(51), "0 to 50")
}

// A bound beside a kind's mode is the owner's too: a seat max or rules.pings raised by a role's command reads as no owner's, though
// the mode stayed as he wrote it.
func TestRuleWriterSeesABoundRaised(t *testing.T) {
	path, h := historyFixture(t)
	base, _ := os.ReadFile(path)

	writer := func(kind string) RuleWriter {
		t.Helper()

		raw, err := os.ReadFile(path)
		require.NoError(t, err)

		w, err := h.RuleWriter(raw, kind)
		require.NoError(t, err)

		return w
	}

	_, err := h.Notice(base)
	require.NoError(t, err)
	_, err = h.Commit(path, []byte("rules: {seat: {mode: on, max: 3}, pings: 1}\n"+string(base)), ByHand, "zmina rules set seat on")
	require.NoError(t, err)
	assert.True(t, writer("seat").ByOwner())
	assert.True(t, writer(RulePings).ByOwner())

	_, err = h.Commit(path, []byte("rules: {seat: {mode: on, max: 9}, pings: 1}\n"+string(base)), "dev", "zmina crew pull node1")
	require.NoError(t, err)
	assert.False(t, writer("seat").ByOwner(), "a max raised by a role")
	assert.Equal(t, "dev", writer("seat").By)
	assert.True(t, writer(RulePings).ByOwner(), "pings untouched")

	_, err = h.Commit(path, []byte("rules: {seat: {mode: on, max: 9}, pings: 9}\n"+string(base)), "dev", "zmina crew pull node1")
	require.NoError(t, err)
	assert.False(t, writer(RulePings).ByOwner(), "pings raised by a role")
}

// The owner's newest write of a kind's value outlives the ring: however many versions come after it, it stays (with the version
// before it) and RuleWriter still finds his hand. Once it is no longer the kind's value it goes as any other.
func TestRuleWriterOwnersSetOutlivesTheRing(t *testing.T) {
	path, h := historyFixture(t)
	h.Keep = 5
	base, _ := os.ReadFile(path)
	on := "rules: {accept: on}\n" + string(base)

	commit := func(raw, by, how string) {
		t.Helper()

		_, err := h.Commit(path, []byte(raw), by, how)
		require.NoError(t, err)
	}

	writer := func() RuleWriter {
		t.Helper()

		raw, err := os.ReadFile(path)
		require.NoError(t, err)

		w, err := h.RuleWriter(raw, "accept")
		require.NoError(t, err)

		return w
	}

	kept := func() int {
		t.Helper()

		v, err := h.List()
		require.NoError(t, err)

		return len(v)
	}

	_, err := h.Notice(base)
	require.NoError(t, err)
	commit(on, ByHand, "zmina rules set accept on")

	for i := range 12 {
		commit(on+"  dev"+strconv.Itoa(i)+":\n", "dev", "zmina seat add dev")
	}

	assert.True(t, writer().ByOwner())
	assert.Equal(t, "zmina rules set accept on", writer().How)
	assert.Equal(t, 5+2, kept(), "the ring, and his set with the version before it")

	shadow := strings.Replace(on, "accept: on", "accept: shadow", 1)
	for i := range 8 {
		commit(shadow+"  dev"+strconv.Itoa(i)+":\n", "dev", "zmina seat add dev")
	}

	assert.False(t, writer().ByOwner())
	assert.Equal(t, 5, kept(), "a set that is no longer the value is pruned")
}
