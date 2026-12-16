package cmd

import (
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every command's lock events name the command, never its arguments.
func TestLockEventsNameTheCommand(t *testing.T) {
	crewFile := testCrew(t, "")

	c, err := crew.Load(crewFile)
	require.NoError(t, err)

	was := shift.LockHeldNote
	shift.LockHeldNote = 0

	t.Cleanup(func() { shift.LockHeldNote = was })

	_, _, err = zm(t, crewFile, "todo", "add", "a secret text that must not reach the log")
	require.NoError(t, err)

	evs, err := cli.EventLog(c).Read(events.Filter{})
	require.NoError(t, err)

	var held []events.Event

	for _, e := range evs {
		if e.Event == "lock-held" {
			held = append(held, e)
		}
	}

	require.Len(t, held, 1)
	assert.Equal(t, "todo add", shift.ParseHoldEvent(held[0].Detail).Verb)
	assert.NotContains(t, held[0].Detail, "secret")
	assert.Contains(t, held[0].Detail, "phases=")
	assert.True(t, strings.Contains(held[0].Detail, "save:"), "the save is a phase of every command")
}
