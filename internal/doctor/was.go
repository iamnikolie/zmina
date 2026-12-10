package doctor

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
)

// CheckOldSessions warns of a live session of this crew that still runs under a role's old name (was:): what reaches the old name
// now goes to the role, and the fold that carries the old name's conversation counts on its session being gone, so it is stopped
// by hand (the crew file's change does not stop it). The session is the one the old name's last start recorded, else the crew's
// prefix and the old name (an instance's with -N). Another crew's session on the server is not looked at.
func CheckOldSessions(c *crew.Crew, st *shift.State, list []tmux.SessionInfo, add func(name, level, format string, args ...any)) {
	was := c.Was()
	if len(was) == 0 {
		return
	}

	for _, old := range slices.Sorted(maps.Keys(was)) {
		title := ""
		if st != nil {
			if rs := st.Roles[old]; rs != nil {
				title = rs.Title
			}
		}

		for _, o := range list {
			if o.Foreign || !oldSession(o.Name, c.Prefix+old, title) {
				continue
			}

			// zmina attach takes a role, and the old name is none now: the session is reached on the crew's tmux server.
			add("was", "warn", "%s: a session of %s, now an old name of %s (was:), still runs: what reaches %s goes to %s, so stop "+
				"it by hand (tmux -L %s attach -t %s, end it there)", o.Name, old, was[old], old, was[old], c.Socket(),
				txt.QuoteArg("="+o.Name))
		}
	}
}

// oldSession reports whether session name is the old name's: the session its last start recorded (title), the default one
// (def), or an instance's of it (def-N).
func oldSession(name, def, title string) bool {
	if name == def || title != "" && name == title {
		return true
	}

	n, ok := strings.CutPrefix(name, def+"-")
	if !ok {
		return false
	}

	_, err := strconv.Atoi(n)

	return err == nil
}
