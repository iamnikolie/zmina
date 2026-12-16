package cmd

import (
	"os"
	"strings"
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
func TestSeatRemoteRefusesACopy(t *testing.T) {
	file := testCrew(t, "  dev:\n    remote_control: false\n")
	before := mustRead(t, file)
	_, _, err := zm(t, file, "seat", "remote", "dev#2", "on")
	assert.Error(t, err, "a copy name must not silently opt its whole role family in")
	assert.Equal(t, string(before), string(mustRead(t, file)))
}
func TestSeatRemoteKeepsCommentsAndWritesNothingOnError(t *testing.T) {
	file := testCrew(t, "  dev: # role comment\n    boot: hi # boot comment\n    remote_control: false # remote comment\n  cx:\n    runtime: codex\n")
	before := string(mustRead(t, file))
	_, _, err := zm(t, file, "seat", "remote", "dev", "on")
	require.NoError(t, err)
	after := string(mustRead(t, file))
	assert.Equal(t, strings.Replace(before, "remote_control: false # remote comment", "remote_control: true # remote comment", 1), after)
	_, _, err = zm(t, file, "seat", "remote", "dev", "on")
	require.NoError(t, err)
	assert.Equal(t, after, string(mustRead(t, file)))
	for _, args := range [][]string{{"missing", "on"}, {"cx", "on"}, {"dev", "wrong"}, {"dev#10", "on"}} {
		_, _, err = zm(t, file, append([]string{"seat", "remote"}, args...)...)
		require.Error(t, err)
		assert.Equal(t, after, string(mustRead(t, file)))
	}
	// Strict validation must refuse a crew containing an absent role working directory without writing any bytes.
	bad := strings.Replace(after, "    boot: hi # boot comment", "    boot: hi # boot comment\n    dir: "+t.TempDir()+"/absent", 1)
	require.NoError(t, os.WriteFile(file, []byte(bad), 0600))
	_, _, err = zm(t, file, "seat", "remote", "dev", "off")
	require.Error(t, err)
	assert.Equal(t, bad, string(mustRead(t, file)))
}
