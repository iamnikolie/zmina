package doctor

import (
	"os"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/usage"
)

// startWindow is how far back doctor looks for a role's newest conversation to measure its fresh start.
const startWindow = 7 * 24 * time.Hour

// measuredStart is the fresh start of a role's newest conversation in the namespace.
type measuredStart struct {
	role  string
	start registry.Start
}

// newestStarts measures the fresh start of each Claude role's newest conversation of the last startWindow (a copy's
// counts for its role), largest first.
func newestStarts(c *crew.Crew, now time.Time) []measuredStart {
	ts, err := (&registry.Registry{Namespace: c.Namespace}).Transcripts(now.Add(-startWindow))
	if err != nil {
		return nil
	}

	names := usage.CrewSessions(c)
	newest := map[string]registry.Transcript{}
	at := map[string]time.Time{}

	for _, t := range ts {
		who, ok := names[t.Name]
		if !ok {
			continue
		}

		if r := c.Roles[who[1]]; r == nil || r.IsBridge() {
			continue
		}

		st, err := os.Stat(t.Path)
		if err != nil {
			continue
		}

		if st.ModTime().After(at[who[1]]) {
			newest[who[1]], at[who[1]] = t, st.ModTime()
		}
	}

	var out []measuredStart

	for role, t := range newest {
		if st, err := registry.StartIn(t.Path); err == nil && st.Context > 0 {
			out = append(out, measuredStart{role: role, start: st})
		}
	}

	slices.SortFunc(out, func(a, b measuredStart) int {
		if d := b.start.Context - a.start.Context; d != 0 {
			return d
		}

		return strings.Compare(a.role, b.role)
	})

	return out
}

// CheckStart measures how full the first request of each Claude role's newest conversation was against start_max
// (`start`): a warning naming the roles over it and the largest parts of the heaviest start, then a line for each part
// worth cutting with what takes it down; else one ok line with the heaviest start. Nothing when start_max is off or no
// role has a conversation of the last week.
func CheckStart(c *crew.Crew, now time.Time, add func(name, level, format string, args ...any)) {
	limit := c.StartLimit()
	if limit == 0 {
		return
	}

	starts := newestStarts(c, now)
	if len(starts) == 0 {
		return
	}

	worst := starts[0]
	if worst.start.Context <= limit {
		add("start", "ok", "fresh starts at most %s tokens (%s), under start_max %s", shift.Tokens(worst.start.Context),
			worst.role, shift.Tokens(limit))

		return
	}

	var over []string

	for _, s := range starts {
		if s.start.Context > limit {
			over = append(over, s.role+" "+shift.Tokens(s.start.Context))
		}
	}

	add("start", "warn", "fresh sessions over start_max %s, read again with every turn: %s; largest in %s's: %s, "+
		"Claude Code's own prompt and tools %s", shift.Tokens(limit), strings.Join(over, ", "), worst.role,
		shift.StartLargest(worst.start, 4), shift.Tokens(worst.start.Rest))

	r := c.Roles[worst.role]
	for _, line := range shift.StartAdvice(worst.start, r != nil && !r.SkillList().Empty()) {
		add("start", "warn", "%s", line)
	}
}
