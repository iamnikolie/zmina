package doctor

import (
	"strconv"

	"github.com/iamnikolie/zmina/internal/antigravity"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/peer"
	"github.com/iamnikolie/zmina/internal/shift"
)

// CheckBoot shows what zmina adds to every fresh role session's prefix: its standing rules, by what the crew file
// turns on, and whether the skill list (Claude Code's own, usually larger) is trimmed.
func CheckBoot(c *crew.Crew, add func(name, level, format string, args ...any)) {
	s := &shift.Shift{Crew: c, Peer: peer.Inbox{}, CodexInbox: codex.Inbox{}, AntigravityInbox: antigravity.Inbox{}, Self: self(), State: shift.NewState()}

	most, mostRole, total, n := 0, "", 0, 0
	for _, name := range c.Names() {
		size := s.RulesSize(c.Roles[name])
		total += size
		n++

		if size > most {
			most, mostRole = size, name
		}
	}

	if n == 0 {
		return
	}

	add("boot", "ok", "zmina's rules at a fresh start: %s characters a role on average (about %s tokens), %s most "+
		"(%s); they stay in every request of the session", kChars(total/n), kChars(total/n/4), mostRole, kChars(most))

	trimmed := c.Skills != nil
	for _, r := range c.Roles {
		trimmed = trimmed || r.Skills != nil
	}

	for _, r := range c.Roles {
		if r.IsClaude() && !trimmed {
			add("boot", "ok", "skill list not trimmed: every Claude role is sent Claude Code's whole list with every "+
				"request, often several thousand tokens (skills: — zmina skill, The crew file)")

			break
		}
	}
}

// kChars is a count as 4.4k, or the number below a thousand.
func kChars(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}

	return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + "k"
}
