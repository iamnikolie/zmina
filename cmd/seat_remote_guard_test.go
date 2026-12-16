package cmd

import (
	"sync"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/clitest"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeatRemoteConcurrentOnQueuesOne(t *testing.T) {
	file, pane, session := clitest.OwnCrew(t, zm)
	session(pane(), "busy")
	start := make(chan struct{})
	failures := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { <-start; _, _, err := zm(t, file, "seat", "remote", "dev", "on"); failures <- err })
	}
	close(start)
	wg.Wait()
	close(failures)
	for err := range failures {
		require.NoError(t, err)
	}
	a := &app{App: &cli.App{CrewFile: file}}
	require.NoError(t, a.ReadState(func(s *shift.Shift) error {
		assert.Len(t, s.State.Role("dev").Inbox, 1, "concurrent commands must coalesce into one activation")
		return nil
	}))
	_, _, err := zm(t, file, "seat", "remote", "dev", "off")
	require.NoError(t, err)
	c, err := crew.Load(file)
	require.NoError(t, err)
	require.NotNil(t, c.Roles["dev"].RemoteControl)
	assert.False(t, *c.Roles["dev"].RemoteControl)
	require.NoError(t, a.ReadState(func(s *shift.Shift) error {
		assert.Empty(t, s.State.Role("dev").Inbox, "off must remove pending activation before it opens the live session")
		return nil
	}))
}
