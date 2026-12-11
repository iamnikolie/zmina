// Package usage reads what the crews' sessions did from their transcripts and records: the replies, priced and given
// to tasks (package cost does the pricing and the attribution), the tools' results in the roles' context, the
// stretches they were at work, and the restarts, lessons runs, review findings, asks and planted reviews that
// `zmina usage` tells beside them. It reads each crew's files and returns the rows; `zmina usage` and the other
// commands that want them print them.
package usage

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/iamnikolie/zmina/internal/antigravity"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/inbox"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/task"
)

// Crew is one crew the page shows: Key names it in the page's calls (default, or its ~/.zmina/<key>/ config).
type Crew struct {
	Key, Path string
}

// OutsideRole is the row of sessions that are no crew's role but ran in a task's worktree: the owner's own, a
// headless claude -p a role started there.
const OutsideRole = "(outside)"

// Cells reads, prices and attributes the crews' sessions since a time. A crew that cannot be read is a
// problem, not a failure: the others still count.
func Cells(crews []Crew, node string, since time.Time, prices cost.Table) ([]cost.Cell, []string) {
	cells, _, _, problems := Read(crews, node, since, prices, nil, nil)

	return cells, problems
}

// Fill is what one tool kind put into one role's context (usage --by tool).
type Fill struct {
	Node string `json:"node,omitempty"`
	Crew string `json:"crew,omitempty"`
	Role string `json:"role"`
	registry.Fill
}

// Stretch is the stretches (cost.Stretch) in which a role's sessions replied: the wall-clock time it was at
// work, which no sum of cells gives.
type Stretch struct {
	Node      string  `json:"node,omitempty"`
	Crew      string  `json:"crew,omitempty"`
	Role      string  `json:"role"`
	Stretches []int64 `json:"stretches"`
}

// Read is Cells, the roles' stretches, and with fills what the tools put into the roles' context up to
// *fills (zero: up to now). loc is the clock the cells' days are counted in; nil: each crew's own, its timezone when
// its file sets one, else this machine's.
func Read(crews []Crew, node string, since time.Time, prices cost.Table, fills *time.Time,
	loc *time.Location) ([]cost.Cell, []Fill, []Stretch, []string) {
	return usageReadMatching(crews, node, since, prices, fills, loc, false)
}

// ReadForMorning leaves notice replies out of the day's work; ordinary usage still accounts for their cost.
func ReadForMorning(crews []Crew, since time.Time, prices cost.Table, fills *time.Time,
	loc *time.Location) ([]cost.Cell, []Fill, []Stretch, []string) {
	return usageReadMatching(crews, "", since, prices, fills, loc, true)
}

func usageReadMatching(crews []Crew, node string, since time.Time, prices cost.Table, fills *time.Time,
	loc *time.Location, workOnly bool) ([]cost.Cell, []Fill, []Stretch, []string) {
	sessions, ledgers, filled, stretches, problems := Sessions(crews, node, since, fills, loc, workOnly)

	return cost.Cells(sessions, ledgers, prices, loc), filled, stretches, problems
}

// Sessions reads the crews' sessions since a time, unpriced, with each crew's task ledger: what usageReadMatching
// prices and gives to tasks, and what zmina sim profile reads a role's turns from.
func Sessions(crews []Crew, node string, since time.Time, fills *time.Time, loc *time.Location,
	workOnly bool) ([]cost.Session, map[string]cost.Ledger, []Fill, []Stretch, []string) {
	var (
		filled   []Fill
		problems []string
		loaded   []*crew.Crew
		keys     []string
	)

	for _, uc := range crews {
		c, err := crew.Load(uc.Path)
		if err != nil {
			problems = append(problems, fmt.Sprintf("crew %s: %v", uc.Key, err))

			continue
		}

		loaded = append(loaded, c)
		keys = append(keys, uc.Key)
	}

	// Every crew's session names, so one crew's role is never another's outside session.
	roleOf := map[string]bool{}
	for _, c := range loaded {
		for s := range CrewSessions(c) {
			roleOf[s] = true
		}
	}

	transcripts := map[string][]registry.Transcript{}
	ledgers := map[string]cost.Ledger{}

	var sessions []cost.Session

	for i, c := range loaded {
		key := keys[i]

		clock := loc
		if clock == nil {
			clock = c.Location()
		}

		ts, ok := transcripts[c.Namespace]
		if !ok {
			var err error
			if ts, err = (&registry.Registry{Namespace: c.Namespace}).Transcripts(since); err != nil {
				problems = append(problems, fmt.Sprintf("crew %s: %v", key, err))
			}

			transcripts[c.Namespace] = ts
		}

		tasks, err := (&task.Store{Dir: c.Layout().Tasks(), Rename: c.Canonical}).All()
		if err != nil {
			problems = append(problems, fmt.Sprintf("crew %s: tasks: %v", key, err))
		}

		evs, _ := (&events.Log{Path: c.Layout().Events()}).Read(events.Filter{})
		ledgers[key] = cost.NewLedger(tasks, evs)
		former := formerHolds(c, node, tasks, ledgers[key])
		noticeOnly := noticeReplies(c)
		// A bridge's turns (Codex, Antigravity) come from its own usage journal, one reply each.
		bridged := func(engine, role, group string, m registry.Message) {
			if workOnly && noticeOnly(m) {
				return
			}
			if m.UnpricedReason != "" {
				problem := fmt.Sprintf("crew %s: %s role %s: %s", key, engine, role, m.UnpricedReason)
				if !slices.Contains(problems, problem) {
					problems = append(problems, problem)
				}
			}
			sessions = append(sessions, cost.Session{Node: node, Crew: key, Role: role, Group: group,
				Dispatcher: dispatcherSession(c), Loc: clock, Messages: []registry.Message{m}})
		}
		us, usageErr := (&codex.Registry{Dir: filepath.Join(c.StateDir(), "codex")}).UsageSessions(since)
		if usageErr != nil {
			problems = append(problems, fmt.Sprintf("crew %s: Codex usage: %v", key, usageErr))
		}
		for _, u := range us {
			bridged("Codex", u.Role, u.Group, u.Message)
		}
		ag, usageErr := (antigravity.Registry{Dir: filepath.Join(c.StateDir(), "antigravity")}).UsageSessions(since)
		if usageErr != nil {
			problems = append(problems, fmt.Sprintf("crew %s: Antigravity usage: %v", key, usageErr))
		}
		for _, u := range ag {
			bridged("Antigravity", u.Role, u.Group, u.Message)
		}

		names := CrewSessions(c)
		outside := worktreeDirs(c, tasks)

		// One session can lie in two files (a conversation resumed from another directory is copied there): each reply
		// and tool call of the crew is counted once.
		replies, calls := map[string]bool{}, map[string]bool{}

		for _, t := range ts {
			who, mine := names[t.Name]
			if !mine {
				if roleOf[t.Name] || !outside[filepath.Dir(t.Path)] && !outside[realDir(filepath.Dir(t.Path))] {
					continue
				}

				who = [2]string{OutsideRole, OutsideRole}
			}

			ms, err := registry.MessagesOnce(t, since, replies)
			if err != nil {
				problems = append(problems, fmt.Sprintf("crew %s: %s: %v", key, t.ID, err))

				continue
			}

			if workOnly {
				ms = slices.DeleteFunc(ms, noticeOnly)
				if len(ms) == 0 {
					continue
				}
			}

			if fills != nil {
				var fs map[string]registry.Fill
				var err error
				if workOnly {
					fs, err = registry.WorkFillsOnce(t, since, *fills, calls, noticeOnly)
				} else {
					fs, err = registry.FillsOnce(t, since, *fills, calls)
				}
				if err != nil {
					problems = append(problems, fmt.Sprintf("crew %s: %s: %v", key, t.ID, err))
				}

				for _, f := range fs {
					filled = append(filled, Fill{Node: node, Crew: key, Role: who[1], Fill: f})
				}
			}

			sessions = append(sessions, cost.Session{Node: node, Crew: key, Role: who[0], Group: who[1], Former: former[formerKey{who[1], t.ID}],
				Dispatcher: dispatcherSession(c), Loc: clock, Messages: ms})
		}
	}

	byRole := map[[2]string][]cost.Session{}
	for _, s := range sessions {
		k := [2]string{s.Crew, s.Group}
		byRole[k] = append(byRole[k], s)
	}

	var stretches []Stretch
	for k, ss := range byRole {
		stretches = append(stretches, Stretch{Node: node, Crew: k[0], Role: k[1], Stretches: cost.Stretches(ss)})
	}

	return sessions, ledgers, filled, stretches, problems
}

// noticeReplies resolves doorbells through this crew's stored bodies. Missing or unreadable bodies stay
// work: a transport envelope alone is no evidence that its contents were notices. Cache each lookup for this read.
func noticeReplies(c *crew.Crew) func(registry.Message) bool {
	store := inbox.Store{Dir: c.Layout().Inbox()}
	bodies := map[string]bool{}
	return func(m registry.Message) bool {
		if m.Trigger == registry.TriggerNotice {
			return true
		}
		if m.Trigger != registry.TriggerDelivery || m.DeliveryBody == "" {
			return false
		}
		if notice, ok := bodies[m.DeliveryBody]; ok {
			return notice
		}
		e, err := store.Get(m.DeliveryBody)
		notice := false
		if err == nil && !e.Remote && e.Role != "" {
			trigger, _ := registry.TextTrigger(e.Body)
			notice = trigger == registry.TriggerNotice
		}
		bodies[m.DeliveryBody] = notice
		return notice
	}
}

func dispatcherSession(c *crew.Crew) string {
	if r := c.Roles[c.Dispatcher]; r != nil {
		return r.Session
	}

	return ""
}

// CrewSessions maps the crew's session names to the role or instance each runs and the row it is counted under:
// zm-dev to dev, zm-dev-2 to dev#2 under dev. A temporary role removed past its expires is still the crew's, by its tombstone
// (crew.GoneTemp), unless a role of the crew runs under its session now.
func CrewSessions(c *crew.Crew) map[string][2]string {
	out := map[string][2]string{}

	for _, g := range c.GoneTemp() {
		if g.Session != "" {
			out[g.Session] = [2]string{g.Role, g.Role}
		}
	}

	for _, name := range c.Names() {
		r := c.Roles[name]
		out[r.Session] = [2]string{name, name}

		for n := 2; n <= crew.MaxInstance; n++ {
			out[r.Session+"-"+strconv.Itoa(n)] = [2]string{name + "#" + strconv.Itoa(n), name}
		}
	}

	return out
}

// worktreeDirs are the transcript directories of sessions started in one of the crew's task worktrees, by the name
// they are reached under and by the directory that name leads to.
func worktreeDirs(c *crew.Crew, tasks []task.Task) map[string]bool {
	reg := &registry.Registry{Namespace: c.Namespace}
	out := map[string]bool{}

	for _, t := range tasks {
		if t.Worktree != "" {
			dir := reg.ProjectDir(filepath.Clean(t.Worktree))
			out[dir], out[realDir(dir)] = true, true
		}
	}

	return out
}

// realDir is a directory with its links followed, as it is when they cannot be.
func realDir(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}

	return dir
}

// GroupFills sums the fills by tool kind across roles and crews, the most characters first.
func GroupFills(fills []Fill) []registry.Fill {
	by := map[string]*registry.Fill{}

	for _, f := range fills {
		r := by[f.Tool]
		if r == nil {
			r = &registry.Fill{Tool: f.Tool}
			by[f.Tool] = r
		}

		r.Add(f.Fill)
	}

	out := make([]registry.Fill, 0, len(by))
	for _, r := range by {
		out = append(out, *r)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Chars != out[j].Chars {
			return out[i].Chars > out[j].Chars
		}

		return out[i].Tool < out[j].Tool
	})

	return out
}

// StretchHours is n stretches in hours.
func StretchHours(n int) float64 { return float64(n) * cost.Stretch.Hours() }

// WallHours is the time any of the roles was at work: their stretches together, each once.
func WallHours(ss []Stretch) float64 {
	seen := map[int64]bool{}
	for _, s := range ss {
		for _, st := range s.Stretches {
			seen[st] = true
		}
	}

	return StretchHours(len(seen))
}
