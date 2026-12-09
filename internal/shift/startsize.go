package shift

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/registry"
)

const (
	// startAskBy is who files the todo item about heavy fresh starts.
	startAskBy = "start-size"
	// startClosed ends the answer of such an item zmina closed because the starts came under start_max: an item
	// closed so is opened again the next time a start is over it, one the owner closed (or that lapsed) only once a
	// start is a tenth heavier than the item said.
	startClosed = "zmina closed it"
)

// starter is a registry that reads a session's fresh start (registry.Registry does; a test's fake may not).
type starter interface {
	Start(sessionID string) (registry.Start, error)
}

// roleStart is the fresh start of the conversation a role is in now.
type roleStart struct {
	name  string
	start registry.Start
}

// roleStart reads the fresh start of the conversation a role is in: a Claude role's transcript through its registry,
// a Codex role's thread rollout under its CODEX_HOME (codex_home, else ~/.codex). false when there is none yet.
func (s *Shift) roleStart(name string, r *crew.Role, id string) (registry.Start, bool) {
	// The beat's look read it before the lock (TakeLook).
	if lr, ok := s.Reg.(*lookRegistry); ok {
		if st, ok := lr.startOf(name, id); ok {
			return st, st.Context > 0
		}
	}

	return readStart(r, s.registryFor(name), id)
}

// readStart reads the fresh start of a role's conversation from its registry reg (roleStart).
func readStart(r *crew.Role, reg Registry, id string) (registry.Start, bool) {
	var (
		st  registry.Start
		err error
	)

	if r.IsPass() {
		return registry.Start{}, false
	}

	if r.IsCodex() {
		home := r.CodexHome
		if home == "" {
			home = crew.ExpandHome("~/.codex")
		}

		path := registry.CodexRollout(home, id)
		if path == "" {
			return registry.Start{}, false
		}

		st, err = registry.CodexStartIn(path)
	} else {
		sr, ok := reg.(starter)
		if !ok {
			return registry.Start{}, false
		}

		st, err = sr.Start(id)
	}

	return st, err == nil && st.Context > 0
}

// startSize measures how full the first request of each up role's conversation was (Claude's and Codex's alike), and keeps one item on
// the owner's todo while any is over start_max: a look (nothing to answer) that names the roles and what fills their
// starts most, and that zmina closes once every start it measures is under the limit again. Every turn of a
// conversation reads its start again, so a heavy start is paid on every turn of every role, and once more on every
// restart. An item the owner closed, or that lapsed, is not opened again until a start is a tenth heavier than it
// said. It returns a line for the log.
func (s *Shift) startSize(now time.Time) []string {
	limit := s.Crew.StartLimit()
	if limit == 0 || s.Asks == nil {
		return nil
	}

	var measured []roleStart

	for _, name := range s.Names() {
		r, err := s.Role(name)
		if err != nil || !s.Crew.PlacedHere(r) {
			continue
		}

		sess := s.session(name)
		if sess == nil || sess.SessionID == "" {
			continue
		}

		if st, ok := s.roleStart(name, r, sess.SessionID); ok {
			measured = append(measured, roleStart{name: name, start: st})
		}
	}

	if len(measured) == 0 {
		return nil
	}

	var over []roleStart

	most := 0

	for _, m := range measured {
		most = max(most, m.start.Context)
		if m.start.Context > limit {
			over = append(over, m)
		}
	}

	var open *asks.Ask

	for _, a := range s.Asks.Pending() {
		if a.By == startAskBy {
			open = &a

			break
		}
	}

	if len(over) == 0 {
		if open == nil {
			return nil
		}

		answer := fmt.Sprintf("fresh starts are at %s at most now, under start_max %s; %s", Tokens(most), Tokens(limit),
			startClosed)
		if _, err := s.Asks.Close(open.ID, asks.Done, answer, now); err != nil {
			return nil
		}

		s.log("", "start-size-closed", "", open.ID+": "+answer)

		return []string{fmt.Sprintf("fresh starts under start_max %s again: %s closed", Tokens(limit), open.ID)}
	}

	if open != nil {
		return nil
	}

	slices.SortStableFunc(over, func(a, b roleStart) int { return b.start.Context - a.start.Context })
	worst := over[0].start

	if told := s.startTold(); told > 0 && worst.Context <= told*11/10 {
		return nil
	}

	roles := make([]string, 0, len(over))
	for _, m := range over {
		roles = append(roles, m.name+" "+Tokens(m.start.Context))
	}

	title := fmt.Sprintf("fresh sessions start at %s tokens, start_max %s", Tokens(worst.Context), Tokens(limit))
	text := fmt.Sprintf("%s: a fresh session holds this much before its first word, and every turn of it reads it "+
		"again. Largest: %s. zmina doctor says what to cut. Nothing to answer: zmina closes this once fresh starts are "+
		"under %s (start_max in the crew file).", strings.Join(roles, ", "), StartLargest(worst, 3), Tokens(limit))

	ask, err := s.Asks.Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Role: "ticker", By: startAskBy, Title: title,
		Text: text}, now)
	if err != nil {
		if s.Warn != nil {
			s.Warn(fmt.Errorf("start size: the todo item was not written: %w", err))
		}

		return nil
	}

	s.log("", "start-size", "", ask.ID+": "+title+"; "+strings.Join(roles, ", "))

	return []string{fmt.Sprintf("%s: on the owner's todo (%s)", title, ask.ID)}
}

// startToldMark reads the size an item about heavy starts said, from its title.
var startToldMark = regexp.MustCompile(`start at (\d+)k tokens`)

// startTold is the size, in tokens, of the newest item about heavy starts that the owner closed or that lapsed: a start
// no heavier than a tenth over it is not told again. 0 when the newest such item was closed by zmina, or there is none.
func (s *Shift) startTold() int {
	all, _, err := s.Asks.Scan()
	if err != nil {
		return 0
	}

	var newest *asks.Ask

	for i := range all {
		a := &all[i]
		if a.By == startAskBy && !a.Open() && (newest == nil || a.Updated.After(newest.Updated)) {
			newest = a
		}
	}

	if newest == nil || strings.HasSuffix(newest.Answer, startClosed) {
		return 0
	}

	m := startToldMark.FindStringSubmatch(newest.Title)
	if m == nil {
		return 0
	}

	n, _ := strconv.Atoi(m[1])

	return n * 1000
}

// StartLargest names the n largest parts of a fresh start with their size: `MEMORY.md 11k, the skill list 10k`.
func StartLargest(st registry.Start, n int) string {
	var out []string

	for _, p := range st.Parts {
		if len(out) == n {
			break
		}

		out = append(out, StartLabel(p)+" "+Tokens(p.Tokens))
	}

	if len(out) == 0 {
		return "Claude Code's own prompt and tools " + Tokens(st.Rest)
	}

	return strings.Join(out, ", ")
}

// StartLabel is a part's label for a line: a path under the home directory with ~.
func StartLabel(p registry.StartPart) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, ok := strings.CutPrefix(p.Label, home+string(filepath.Separator)); ok {
			return "~/" + rel
		}
	}

	return p.Label
}

// StartAdvice says, for each part of a fresh start large enough to be worth it, what takes it down. skillsTrimmed says
// whether the crew file trims the skill list (skills:) for the role.
func StartAdvice(st registry.Start, skillsTrimmed bool) []string {
	var out []string

	for _, p := range st.Parts {
		size, label := Tokens(p.Tokens), StartLabel(p)

		switch {
		case st.Codex && p.Kind == registry.StartSkills && p.Tokens > 4000:
			out = append(out, fmt.Sprintf("the Codex skill list (%s): every skill under the role's CODEX_HOME skills "+
				"and ~/.agents/skills is listed; move the ones these roles never use out, or give them a codex_home of "+
				"their own", size))
		case st.Codex && p.Kind == registry.StartTools && p.Tokens > 4000:
			out = append(out, fmt.Sprintf("the tool definitions (%s): MCP servers and plugins of the role's Codex "+
				"config it never uses; turn them off in its profile", size))
		case st.Codex && p.Kind == registry.StartInstructions && p.Label == "AGENTS.md" && p.Tokens > 3000:
			out = append(out, fmt.Sprintf("AGENTS.md (%s): read in every thread; what only some tasks need belongs in a "+
				"skill", size))
		case st.Codex:
			// Codex's own instructions are not the crew's to cut; the boot is advised on below as for Claude.
			if p.Kind == registry.StartPrompt && p.Tokens > 4000 {
				out = append(out, fmt.Sprintf("the role's boot (%s): a few lines that name files to read, not the "+
					"files' text", size))
			}
		case p.Kind == registry.StartMemory && p.Tokens > 3000:
			out = append(out, fmt.Sprintf("%s (%s): the memory index is loaded whole into every session; zmina "+
				"memory tidy has a model merge and drop what is stale (memory: in the crew file runs it by itself)", label, size))
		case p.Kind == registry.StartInstructions && p.Tokens > 3000:
			out = append(out, fmt.Sprintf("%s (%s): read in every session; what only some tasks need belongs in a "+
				"skill", label, size))
		case p.Kind == registry.StartSkills && p.Tokens > 4000 && !skillsTrimmed:
			out = append(out, fmt.Sprintf("the skill list (%s): skills: {listing: 9k} in the crew file, and off: "+
				"for the skills these roles never use", size))
		case p.Kind == registry.StartSkills && p.Tokens > 4000:
			out = append(out, fmt.Sprintf("the skill list (%s), trimmed and still large: off: for the skills these "+
				"roles never use", size))
		case p.Kind == registry.StartHook && p.Tokens > 1000:
			out = append(out, fmt.Sprintf("a session-start %s adds %s: turn its plugin or hook off for roles that "+
				"do not use it", label, size))
		case p.Kind == registry.StartLists && p.Tokens > 3000:
			out = append(out, fmt.Sprintf("the tool, agent and MCP lists (%s): drop_tools for the tools and MCP "+
				"servers these roles never use", size))
		case p.Kind == registry.StartPrompt && p.Tokens > 4000:
			out = append(out, fmt.Sprintf("the role's boot (%s): a few lines that name files to read, not the "+
				"files' text", size))
		}
	}

	return out
}
