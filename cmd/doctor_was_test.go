package cmd

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// A session still running under a role's old name (was:) is a warning, whatever orphans says: under its default name, an
// instance's, or the name its last start recorded. The role's own session, another crew's and a crew with no old names are not.
func TestDoctorWarnsOfASessionUnderAnOldName(t *testing.T) {
	c := mustCrew(t, testCrew(t, "  analyst: {was: [analyst-beta]}\n  dev: {}\n"))
	p := c.Prefix

	list := []tmux.SessionInfo{{Name: p + "analyst", Tagged: true}, {Name: p + "analyst-beta", Tagged: true},
		{Name: p + "analyst-beta-2", Tagged: true}, {Name: p + "analyst-beta-x", Tagged: true}, {Name: "custom-old", Tagged: true},
		{Name: p + "analyst-beta-3", Foreign: true}}

	var got []string

	add := func(name, level, format string, args ...any) {
		got = append(got, name+" "+level+" "+fmt.Sprintf(format, args...))
	}

	st := shift.NewState()
	st.Role("analyst-beta").Title = "custom-old"

	checkOldSessions(c, st, list, add)
	assert.Equal(t, []string{
		"was warn " + p + "analyst-beta: a session of analyst-beta, now an old name of analyst (was:), still runs: what reaches " +
			"analyst-beta goes to analyst, so stop it by hand (zmina attach " + p + "analyst-beta, end it there)",
		"was warn " + p + "analyst-beta-2: a session of analyst-beta, now an old name of analyst (was:), still runs: what reaches " +
			"analyst-beta goes to analyst, so stop it by hand (zmina attach " + p + "analyst-beta-2, end it there)",
		"was warn custom-old: a session of analyst-beta, now an old name of analyst (was:), still runs: what reaches " +
			"analyst-beta goes to analyst, so stop it by hand (zmina attach custom-old, end it there)",
	}, got)

	got = nil

	checkOldSessions(mustCrew(t, testCrew(t, "  analyst: {}\n  analyst-beta: {}\n")), nil, list, add)
	assert.Empty(t, got, "no old names: nothing")
}
