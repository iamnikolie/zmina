package cmd

import (
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The beat uses the look it took before the lock while fresh; a stale one is refused, for another to be taken outside the
// lock, lookTries times; then one is taken under the lock.
func TestLookedLockTakesAStaleLookAgainOutsideTheLock(t *testing.T) {
	lt := &lazyTmux{socket: "zmina-test-look-" + time.Now().Format("150405.000000")}
	t.Cleanup(func() { tmux.KillServer(lt.socket) })

	fresh := &tmux.Look{At: time.Now(), Panes: map[string]tmux.Seen{}}
	s := &shift.Shift{}
	require.NoError(t, lookedLock(s, lt, fresh, 0))
	assert.Same(t, fresh, s.TmuxLook)

	stale := &tmux.Look{At: time.Now().Add(-shift.LookFresh - time.Second), Panes: map[string]tmux.Seen{}}

	for tries := range lookTries {
		s = &shift.Shift{}
		require.ErrorIs(t, lookedLock(s, lt, stale, tries), errLookStale)
		assert.Nil(t, s.TmuxLook)
	}

	s = &shift.Shift{}
	require.NoError(t, lookedLock(s, lt, stale, lookTries))
	assert.NotSame(t, stale, s.TmuxLook, "the last resort: a look taken now, or none when tmux cannot be asked")
}
