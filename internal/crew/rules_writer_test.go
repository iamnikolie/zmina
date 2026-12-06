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
	assert.Equal(t, "dev", writer().By, "the change to shadow is kept past the ring too")
	assert.Equal(t, 5+2, kept(), "his set, no longer the value, is pruned; the change to the value now and the one before stay")
}

// A carried value keeps its writer however many edits come after it: pruning never drops it and walks over the gap to an older set
// on by the owner's hand.
func TestRuleWriterCarriedValueStaysCarriedPastTheRing(t *testing.T) {
	path, h := historyFixture(t)
	base, err := os.ReadFile(path)
	require.NoError(t, err)

	commit := func(rules, by, how string) {
		t.Helper()

		saved, err := h.Commit(path, []byte("rules: {"+rules+"}\n"+string(base)), by, how)
		require.NoError(t, err)
		require.NoError(t, saved.HistoryErr)
	}

	writer := func() RuleWriter {
		t.Helper()

		raw, err := os.ReadFile(path)
		require.NoError(t, err)

		w, err := h.RuleWriter(raw, "accept")
		require.NoError(t, err)

		return w
	}

	commit("seat: on", ByHand, "zmina rules set seat on")
	commit("seat: on, accept: on", ByHand, "zmina rules set accept on")
	commit("seat: on, accept: on, crew-sync: on", ByHand, "zmina rules set crew-sync on")
	commit("seat: on, accept: off, crew-sync: on", ByHand, "zmina rules set accept off")
	commit("seat: on, accept: on, crew-sync: on", ByCarried, "zmina crew history --restore 2")
	require.False(t, writer().ByOwner(), "a carried on is no owner's until he sets it")

	for i := range HistoryKeep + 10 {
		raw := []byte("rules: {seat: on, accept: on, crew-sync: on}\n# edit " + strconv.Itoa(i) + "\n" + string(base))
		saved, err := h.Commit(path, raw, "dev", "zmina seat set dev about")
		require.NoError(t, err)
		require.NoError(t, saved.HistoryErr)
		require.False(t, writer().ByOwner(), "edit %d: %+v", i, writer())
	}
}

// With several kinds, a restore and a seat's edits past the ring, each kind's value keeps its own writer: the owner's hand where he
// wrote it, carried where a restore brought it, the seat where it changed it; and the pins stay bounded by the kinds, not the edits.
func TestRuleWriterEachKindKeepsItsWriterPastTheRing(t *testing.T) {
	path, h := historyFixture(t)
	base, err := os.ReadFile(path)
	require.NoError(t, err)

	file := func(rules string, edit int) []byte {
		return []byte("rules: {" + rules + "}\n# edit " + strconv.Itoa(edit) + "\n" + string(base))
	}

	commit := func(raw []byte, by, how string) {
		t.Helper()

		saved, err := h.Commit(path, raw, by, how)
		require.NoError(t, err)
		require.NoError(t, saved.HistoryErr)
	}

	commit(file("seat: on", 0), ByHand, "zmina rules set seat on")
	commit(file("seat: on, accept: on", 0), ByHand, "zmina rules set accept on")
	commit(file("seat: on, accept: on, crew-sync: on", 0), ByHand, "zmina rules set crew-sync on")
	commit(file("seat: on, accept: on, crew-sync: on, pings: 2", 0), ByHand, "zmina rules set pings 2")
	commit(file("seat: on, accept: off, crew-sync: shadow, pings: 2", 0), ByHand, "zmina rules set accept off")
	commit(file("seat: on, accept: on, crew-sync: on, pings: 2", 0), ByCarried, "zmina crew history --restore 1")

	now := "seat: on, accept: on, crew-sync: on, pings: 2"
	for i := range HistoryKeep + 10 {
		if i == 5 {
			now = "seat: on, accept: on, crew-sync: on, pings: 3"
		}

		commit(file(now, i+1), "dev", "zmina seat set dev about")
	}

	raw, err := os.ReadFile(path)
	require.NoError(t, err)

	for kind, want := range map[string]string{"seat": ByHand, "accept": ByCarried, "crew-sync": ByCarried, RulePings: "dev"} {
		w, err := h.RuleWriter(raw, kind)
		require.NoError(t, err)
		assert.True(t, w.Found, kind)
		assert.Equal(t, want, w.By, kind)
	}

	versions, err := h.List()
	require.NoError(t, err)
	assert.LessOrEqual(t, len(versions), HistoryKeep+2*(len(RuleKinds)+1))
}

// A version that does not read is no proof the value changed after it: reached before any change, the writer is not known (an
// error, so the kind reads as shadow), inside the ring and past it; it stays pinned so the walk never goes over it to an older
// writer; a change between two versions that read still names its writer, and the owner's fresh set names him again.
func TestRuleWriterUnreadableVersionNamesNoWriter(t *testing.T) {
	type fixture struct {
		path string
		h    *History
		base string
	}

	setup := func(t *testing.T) fixture {
		t.Helper()

		path, h := historyFixture(t)
		base, err := os.ReadFile(path)
		require.NoError(t, err)

		return fixture{path, h, string(base)}
	}

	commit := func(t *testing.T, f fixture, rules, by string) Version {
		t.Helper()

		saved, err := f.h.Commit(f.path, []byte("rules: {"+rules+"}\n"+f.base), by, "zmina rules set")
		require.NoError(t, err)
		require.NoError(t, saved.HistoryErr)

		return saved.Versions[len(saved.Versions)-1].Version
	}

	damage := func(t *testing.T, f fixture, stem string) {
		t.Helper()
		require.NoError(t, os.WriteFile(f.h.file(stem, ".yaml"), []byte("rules: ["), 0o600))
	}

	writer := func(t *testing.T, f fixture) (RuleWriter, error) {
		t.Helper()

		raw, err := os.ReadFile(f.path)
		require.NoError(t, err)

		return f.h.RuleWriter(raw, "accept")
	}

	for _, edits := range []int{5, HistoryKeep + 50} {
		t.Run("middle/"+strconv.Itoa(edits), func(t *testing.T) {
			f := setup(t)
			commit(t, f, "accept: on", ByHand)
			commit(t, f, "accept: off", ByHand)
			damage(t, f, commit(t, f, "accept: on", ByCarried).Stem)

			for i := range edits {
				saved, err := f.h.Commit(f.path, []byte("rules: {accept: on}\n# edit "+strconv.Itoa(i)+"\n"+f.base), "dev", "zmina seat set")
				require.NoError(t, err)
				require.NoError(t, saved.HistoryErr)

				w, err := writer(t, f)
				require.ErrorContains(t, err, "does not read", "edit %d: %+v", i, w)
				require.False(t, w.ByOwner())
			}

			vs, err := f.h.List()
			require.NoError(t, err)
			require.LessOrEqual(t, len(vs), HistoryKeep+2*(len(RuleKinds)+1))

			// His fresh set writes a change between two versions that read.
			commit(t, f, "accept: shadow", ByHand)
			commit(t, f, "accept: on", ByHand)

			w, err := writer(t, f)
			require.NoError(t, err)
			assert.True(t, w.ByOwner(), "%+v", w)
		})
	}

	t.Run("oldest", func(t *testing.T) {
		f := setup(t)
		commit(t, f, "accept: on", ByHand)

		vs, err := f.h.List()
		require.NoError(t, err)
		damage(t, f, vs[len(vs)-1].Stem)

		w, err := writer(t, f)
		require.ErrorContains(t, err, "does not read", "%+v", w)

		// Older than the change, it does not matter.
		commit(t, f, "accept: off", ByHand)
		commit(t, f, "accept: on", ByHand)

		w, err = writer(t, f)
		require.NoError(t, err)
		assert.True(t, w.ByOwner(), "%+v", w)
	})

	t.Run("newest", func(t *testing.T) {
		f := setup(t)
		commit(t, f, "accept: off", ByHand)
		damage(t, f, commit(t, f, "accept: on", ByHand).Stem)

		stems, err := f.h.stems()
		require.NoError(t, err)
		require.Empty(t, f.h.pinned(stems))

		w, err := writer(t, f)
		require.NoError(t, err)
		assert.True(t, w.Unseen, "%+v", w)
		assert.False(t, w.ByOwner())
	})
}
