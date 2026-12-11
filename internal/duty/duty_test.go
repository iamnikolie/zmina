package duty

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var t0 = time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

const ttl = 10 * time.Minute

// The first crew to ask holds a duty and keeps it by asking again; another is told no. A duty is its own: another key has its own holder.
func TestTheFirstToAskHoldsTheDuty(t *testing.T) {
	dir := t.TempDir()

	for i, want := range []struct {
		key, who string
		held     bool
	}{
		{"clone/acme", "alpha", true},
		{"clone/acme", "beta", false},
		{"clone/acme", "alpha", true},
		{"clone/other", "beta", true},
		{"clone/acme", "beta", false},
	} {
		got, err := Hold(dir, want.key, want.who, t0.Add(time.Duration(i)*time.Minute), ttl)
		require.NoError(t, err)
		assert.Equal(t, want.held, got.Kept, "%d: %s asks for %s", i, want.who, want.key)
	}
}

// A holder that falls silent loses the duty after the time-to-live, to whoever asks next; one that keeps asking never does.
func TestASilentHolderLosesTheDuty(t *testing.T) {
	dir := t.TempDir()

	got, err := Hold(dir, "login/ns", "alpha", t0, ttl)
	require.NoError(t, err)
	require.True(t, got.Kept)
	assert.True(t, got.Took, "the first to ask takes it")

	got, _ = Hold(dir, "login/ns", "alpha", t0.Add(time.Minute), ttl)
	assert.True(t, got.Kept)
	assert.False(t, got.Took, "asking again is keeping it, not taking it")

	got, _ = Hold(dir, "login/ns", "beta", t0.Add(ttl-time.Minute), ttl)
	assert.False(t, got.Kept, "within the time-to-live it is alpha's")

	got, _ = Hold(dir, "login/ns", "beta", t0.Add(ttl+2*time.Minute), ttl)
	assert.True(t, got.Kept, "alpha said nothing for longer: beta takes it over")
	assert.True(t, got.Took)

	got, _ = Hold(dir, "login/ns", "alpha", t0.Add(ttl+3*time.Minute), ttl)
	assert.False(t, got.Kept, "and alpha, back, finds it beta's")
}

// A file that does not read, or a clock that went back, holds nobody; a dir that cannot be written is an error the caller reads as
// "unknown".
func TestAWornFileHoldsNobody(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "claims.json"), []byte("{not json"), 0o600))

	got, err := Hold(dir, "k", "alpha", t0, ttl)
	require.NoError(t, err)
	assert.True(t, got.Kept)

	// beta asks in a time long before alpha's word: that hold is from the future, not alpha's to keep.
	got, err = Hold(dir, "k", "beta", t0.Add(-24*time.Hour), ttl)
	require.NoError(t, err)
	assert.True(t, got.Kept)

	_, err = Hold(filepath.Join(dir, "claims.lock", "sub"), "k", "alpha", t0, ttl)
	assert.Error(t, err)

	_, err = Hold(dir, "", "alpha", t0, ttl)
	assert.Error(t, err)
}

// Crews asking at once get one holder.
func TestOneHolderWhateverTheCrewsDoAtOnce(t *testing.T) {
	dir := t.TempDir()

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		wins []string
	)

	for _, who := range []string{"a", "b", "c", "d", "e", "f"} {
		wg.Add(1)

		go func() {
			defer wg.Done()

			got, err := Hold(dir, "mesh/certificates", who, t0, ttl)
			assert.NoError(t, err)

			if got.Kept {
				mu.Lock()
				wins = append(wins, who)
				mu.Unlock()
			}
		}()
	}

	wg.Wait()
	assert.Len(t, wins, 1)
}

// That the owner closed an item is kept for the condition, whoever holds the duty, and forgotten once the condition clears; a
// condition nobody notes again is forgotten after a week, and the file does not grow.
func TestTheOwnersCloseOutlastsTheHolderUntilTheConditionClears(t *testing.T) {
	dir := t.TempDir()

	got, err := Closed(dir, "source/clone/acme/behind/origin/main", t0)
	require.NoError(t, err)
	assert.False(t, got)

	require.NoError(t, NoteClosed(dir, "source/clone/acme/behind/origin/main", t0))

	// alpha falls silent, beta takes the duty over after the time-to-live: the note is still there.
	_, _ = Hold(dir, "clone/acme", "alpha", t0, ttl)
	got2, _ := Hold(dir, "clone/acme", "beta", t0.Add(ttl+time.Minute), ttl)
	require.True(t, got2.Took)

	got, err = Closed(dir, "source/clone/acme/behind/origin/main", t0.Add(ttl+time.Minute))
	require.NoError(t, err)
	assert.True(t, got, "beta respects what the owner did")

	got, _ = Closed(dir, "source/clone/other/behind/origin/main", t0.Add(ttl+time.Minute))
	assert.False(t, got, "another condition is its own")

	require.NoError(t, Reopen(dir, "source/clone/acme/behind/origin/main", t0.Add(ttl+2*time.Minute)))
	got, _ = Closed(dir, "source/clone/acme/behind/origin/main", t0.Add(ttl+2*time.Minute))
	assert.False(t, got, "the condition cleared: a new one is a new item")

	// Not noted again for longer than a week: forgotten, with the silent holder.
	require.NoError(t, NoteClosed(dir, "stale-cond", t0))

	_, err = Hold(dir, "clone/new", "beta", t0.Add(8*24*time.Hour), ttl)
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(dir, "claims.json"))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "stale-cond")
	assert.NotContains(t, string(raw), "clone/acme")
	assert.Contains(t, string(raw), "clone/new")
}

// A holder that notes the same close at each beat writes the file once a day, not at every beat.
func TestNotingTheSameCloseAgainWritesNothing(t *testing.T) {
	dir := t.TempDir()

	require.NoError(t, NoteClosed(dir, "c", t0))

	before, err := os.Stat(filepath.Join(dir, "claims.json"))
	require.NoError(t, err)

	require.NoError(t, os.Chtimes(filepath.Join(dir, "claims.json"), t0, t0))
	require.NoError(t, NoteClosed(dir, "c", t0.Add(time.Hour)))

	after, err := os.Stat(filepath.Join(dir, "claims.json"))
	require.NoError(t, err)
	assert.Equal(t, t0.Unix(), after.ModTime().Unix(), "untouched within a day")
	_ = before

	require.NoError(t, NoteClosed(dir, "c", t0.Add(25*time.Hour)))

	after, err = os.Stat(filepath.Join(dir, "claims.json"))
	require.NoError(t, err)
	assert.NotEqual(t, t0.Unix(), after.ModTime().Unix(), "written again after a day")
}
