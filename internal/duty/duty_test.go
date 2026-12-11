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
		assert.Equal(t, want.held, got, "%d: %s asks for %s", i, want.who, want.key)
	}
}

// A holder that falls silent loses the duty after the time-to-live, to whoever asks next; one that keeps asking never does.
func TestASilentHolderLosesTheDuty(t *testing.T) {
	dir := t.TempDir()

	ok, err := Hold(dir, "login/ns", "alpha", t0, ttl)
	require.NoError(t, err)
	require.True(t, ok)

	ok, _ = Hold(dir, "login/ns", "beta", t0.Add(ttl-time.Minute), ttl)
	assert.False(t, ok, "within the time-to-live it is alpha's")

	ok, _ = Hold(dir, "login/ns", "beta", t0.Add(ttl+time.Minute), ttl)
	assert.True(t, ok, "alpha said nothing for longer: beta takes it over")

	ok, _ = Hold(dir, "login/ns", "alpha", t0.Add(ttl+2*time.Minute), ttl)
	assert.False(t, ok, "and alpha, back, finds it beta's")
}

// A file that does not read, or a clock that went back, holds nobody; a dir that cannot be written is an error the caller reads as
// "unknown".
func TestAWornFileHoldsNobody(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "claims.json"), []byte("{not json"), 0o600))

	ok, err := Hold(dir, "k", "alpha", t0, ttl)
	require.NoError(t, err)
	assert.True(t, ok)

	// beta asks in a time long before alpha's word: that hold is from the future, not alpha's to keep.
	ok, err = Hold(dir, "k", "beta", t0.Add(-24*time.Hour), ttl)
	require.NoError(t, err)
	assert.True(t, ok)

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

			ok, err := Hold(dir, "mesh/certificates", who, t0, ttl)
			assert.NoError(t, err)

			if ok {
				mu.Lock()
				wins = append(wins, who)
				mu.Unlock()
			}
		}()
	}

	wg.Wait()
	assert.Len(t, wins, 1)
}
