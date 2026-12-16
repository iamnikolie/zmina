package checkup

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/iamnikolie/zmina/internal/doctor"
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

	doctor.CheckOldSessions(c, st, list, add)

	// The way given reaches the session itself on the crew's tmux server: zmina attach takes a role, and the old name is none.
	reach := func(session string) string { return "tmux -L " + c.Socket() + " attach -t '=" + session + "'" }

	assert.Equal(t, []string{
		"was warn " + p + "analyst-beta: a session of analyst-beta, now an old name of analyst (was:), still runs: what reaches " +
			"analyst-beta goes to analyst, so stop it by hand (" + reach(p+"analyst-beta") + ", end it there)",
		"was warn " + p + "analyst-beta-2: a session of analyst-beta, now an old name of analyst (was:), still runs: what reaches " +
			"analyst-beta goes to analyst, so stop it by hand (" + reach(p+"analyst-beta-2") + ", end it there)",
		"was warn custom-old: a session of analyst-beta, now an old name of analyst (was:), still runs: what reaches " +
			"analyst-beta goes to analyst, so stop it by hand (" + reach("custom-old") + ", end it there)",
	}, got)

	for _, line := range got {
		assert.NotContains(t, line, "zmina attach", "no role answers to an old session's name")
	}

	got = nil

	doctor.CheckOldSessions(mustCrew(t, testCrew(t, "  analyst: {}\n  analyst-beta: {}\n")), nil, list, add)
	assert.Empty(t, got, "no old names: nothing")
}
