package task

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCleanRefsTrimsKeepsOrderAndDropsRepeats(t *testing.T) {
	got, err := CleanRefs([]string{" acme/shop!12 ", "ISS-7", "acme/shop!12", "Q-3"})
	require.NoError(t, err)
	assert.Equal(t, []string{"acme/shop!12", "ISS-7", "Q-3"}, got)

	got, err = CleanRefs(nil)
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestCleanRefsRefusesWhatIsNoOneWord(t *testing.T) {
	for name, v := range map[string]string{
		"empty":     "  ",
		"space":     "ISS 7",
		"tab":       "ISS\t7",
		"line":      "ISS-7\nISS-8",
		"too long":  strings.Repeat("x", RefMax+1),
		"control":   "ISS-\x007",
		"wide line": "ISS-7\u2028ISS-8",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := CleanRefs([]string{"ok", v})
			require.Error(t, err)
		})
	}

	_, err := CleanRefs([]string{strings.Repeat("я", RefMax)})
	require.NoError(t, err, "the limit counts characters, not bytes")
}

func TestHoldsMatchesARefOrTheURLExactly(t *testing.T) {
	tk := Task{URL: "https://git.example/acme/shop/-/merge_requests/12", Refs: []string{"ISS-7"}}

	assert.True(t, tk.Holds("ISS-7"))
	assert.True(t, tk.Holds("https://git.example/acme/shop/-/merge_requests/12"))
	assert.False(t, tk.Holds("iss-7"), "exact: a ref is spelled one way")
	assert.False(t, tk.Holds("ISS-70"))
	assert.False(t, tk.Holds(""), "an empty ref is held by no task, not by every task without a URL")
	assert.False(t, Task{}.Holds(""))
}

func TestHolderPrefersActiveThenLatestThenHighest(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	ref := []string{"acme/shop!12"}

	doneLate := Task{ID: "T-9", State: Done, Refs: ref, Updated: at.Add(3 * time.Hour)}
	openEarly := Task{ID: "T-4", State: Open, Refs: ref, Updated: at}
	waitingLater := Task{ID: "T-5", State: Waiting, Refs: ref, Updated: at.Add(time.Hour)}
	other := Task{ID: "T-10", State: Open, Refs: []string{"ISS-7"}, Updated: at.Add(5 * time.Hour)}

	got, ok := Holder([]Task{doneLate, openEarly, other, waitingLater}, "acme/shop!12")
	require.True(t, ok)
	assert.Equal(t, "T-5", got.ID, "an active task over a closed one changed later; the later of two active")

	got, ok = Holder([]Task{doneLate, {ID: "T-2", State: Parked, Refs: ref, Updated: at}}, "acme/shop!12")
	require.True(t, ok)
	assert.Equal(t, "T-9", got.ID, "with none active, the closed one changed last")

	tie := Task{ID: "T-6", State: Open, Refs: ref, Updated: at}
	got, ok = Holder([]Task{tie, openEarly}, "acme/shop!12")
	require.True(t, ok)
	assert.Equal(t, "T-6", got.ID, "a tie goes to the higher number, whatever the order read")

	got, ok = Holder([]Task{openEarly, tie}, "acme/shop!12")
	require.True(t, ok)
	assert.Equal(t, "T-6", got.ID)

	_, ok = Holder([]Task{other}, "acme/shop!12")
	assert.False(t, ok)
}
