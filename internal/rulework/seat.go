package rulework

import (
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// RuleHost is the host as the seat rule reads it: its memory figures and the resident memory of a process and those under it.
type RuleHost struct {
	Figures func() host.Memory
	RSS     func(pid int) (int64, bool)
}

// seatRuleText is what a typed seat ask says when it is given no words, and its recommendation.
func seatRuleText(ask *asks.Ask, role string, noText bool) {
	switch {
	case ask.Kind == asks.Decided && noText:
		ask.Text = "Added an instance of " + role + " for " + ask.Task + ", queued at a busy one"
	case ask.Kind == asks.Decided:
	case noText:
		ask.Text = "One more instance of " + role + " for " + ask.Task + ", queued at a busy one?"
	}

	if ask.Rec == "" && ask.Kind != asks.Decided {
		ask.Rec = "add one instance of " + role
	}
}

// SeatLedgerFacts are the seat rule's facts zmina keeps itself, read under the state: the role of the ask's task and its
// instances:, rules.seat.max, the tasks queued at its busy instances, the pids of the crew's live seats, the role's plan and the
// starts held in the last day. pids are what the host is asked of afterwards, out of the state's lock.
func SeatLedgerFacts(f *rule.SeatFacts, s *shift.Shift, t task.Task) (pids []int) {
	base, _, _ := shift.SplitInstance(t.Role)
	f.Role, f.Max = base, ruleSeatMax(s.Crew)

	r, ok := s.Crew.Roles[base]
	if !ok {
		return nil
	}

	f.Instances = r.Instances
	f.Plan = string(shift.PlanOf(r))

	now := s.Now()
	for _, q := range s.Queued(base) {
		f.Queued = append(f.Queued, rule.SeatQueued{Task: q.Task.ID, Instance: q.Instance, Waited: now.Sub(q.Since)})
	}

	for name, rs := range s.State.Roles {
		if !rs.Up {
			continue
		}

		if p, err := s.Tmux.Probe(name); err == nil && p.State == tmux.Up && p.PID > 0 {
			pids = append(pids, p.PID)
		}
	}

	if evs, err := (&events.Log{Path: s.Crew.Layout().Events()}).Read(events.Filter{Since: now.Add(-rule.SeatHeldWindow)}); err == nil {
		n := 0

		for _, e := range evs {
			if e.Event == "start-held" {
				n++
			}
		}

		f.Held = &n
	}

	return pids
}

// SeatHostFacts are the seat rule's facts from the host and the plan limits, read out of the state's lock: the memory figures, the
// resident memory of each live seat (pids) and the plan's pace, windows and checkpoint share.
func SeatHostFacts(f *rule.SeatFacts, c *crew.Crew, h RuleHost, pids []int, now time.Time) {
	m := h.Figures()
	f.Host, f.Avail, f.Full, f.Level = m.OS, m.Avail, m.Full, m.Level

	if f.Host == rule.HostLinux {
		for _, pid := range pids {
			if kb, ok := h.RSS(pid); ok {
				f.Seats = append(f.Seats, kb)
			}
		}
	}

	if f.Plan == "" {
		return
	}

	rep, _ := limits.Collect(c.Layout().Limits(), c.CodexHomes(), c.LimitsPolicy(), now)
	plan := limits.Plan(f.Plan)

	if plan.IsAntigravity() {
		_ = rep.AddAntigravity(c.Layout().Limits(), c.AgyBin(), false, now)
	}

	if p, ok := rep.PaceOf(plan); ok {
		f.Pace = &rule.SeatPace{Used: p.Used, Line: p.Line, Estimated: p.Estimated}
	}

	shares := c.LimitsThresholds()

	switch plan {
	case limits.PlanClaude:
		f.Checkpoint = int(shares.Claude.Checkpoint)

		if cl := rep.Claude; cl != nil {
			f.Windows = seatWindows(map[string]*limits.Window{limits.WindowFiveHour: cl.FiveHour, limits.WindowSevenDay: cl.SevenDay},
				limits.WindowFiveHour, limits.WindowSevenDay)
		}
	case limits.PlanCodex:
		f.Checkpoint = int(shares.Codex.Checkpoint)

		if cx := rep.Codex; cx != nil {
			f.Windows = seatWindows(map[string]*limits.Window{limits.WindowWeek: cx.Week}, limits.WindowWeek)
		}
	case limits.PlanAntigravityGemini, limits.PlanAntigravity3P:
		f.Checkpoint = int(shares.For(plan).Checkpoint)

		a := rep.AntigravityGemini
		if plan == limits.PlanAntigravity3P {
			a = rep.Antigravity3P
		}

		if a != nil {
			f.Windows = seatWindows(map[string]*limits.Window{limits.WindowFiveHour: a.FiveHour, limits.WindowWeek: a.Week},
				limits.WindowFiveHour, limits.WindowWeek)
		}
	}
}

// seatWindows are the plan's windows in order, each read or not; a window the plan never reported is left out.
func seatWindows(ws map[string]*limits.Window, order ...string) []rule.SeatWindow {
	var out []rule.SeatWindow

	for _, name := range order {
		if w := ws[name]; w != nil {
			out = append(out, rule.SeatWindow{Name: name, Used: w.Used, Fresh: !w.Stale})
		}
	}

	return out
}

// seatAskRole is the role a typed seat ask is about: the base of the task's role, which must have instances:.
func seatAskRole(c *crew.Crew, t task.Task) (string, error) {
	base, _, _ := shift.SplitInstance(t.Role)
	if r, ok := c.Roles[base]; !ok || r.Instances == 0 {
		return "", fmt.Errorf("--rule seat: %s's role %s has no instances: (one more instance is asked of a role with them)", t.ID, base)
	}

	return base, nil
}

// SeatSetByRule reports whether the crew history's newest change of e's role's instances: is the seat rule's edit for e's ask (by
// zmina, the note seatInstances writes), to e.To. A history that does not read tells nothing, and nothing is the rule's then.
func SeatSetByRule(c *crew.Crew, e RulesEntry, by string) bool {
	h := c.History()

	vs, err := h.List()
	if err != nil {
		return false
	}

	at := func(i int) (int, bool) {
		raw, err := h.Bytes(vs[i])
		if err != nil {
			return 0, false
		}

		var top struct {
			Roles map[string]struct {
				Instances int `yaml:"instances"`
			} `yaml:"roles"`
		}

		if yaml.Unmarshal(raw, &top) != nil {
			return 0, false
		}

		return top.Roles[e.Role].Instances, true
	}

	for i := range vs {
		n, ok := at(i)
		if !ok || n != e.To {
			return false
		}

		if i+1 < len(vs) {
			if before, ok := at(i + 1); ok && before == e.To {
				continue
			}
		}

		return vs[i].By == "zmina" && strings.Contains(vs[i].How, fmt.Sprintf("instances=%d (%s, %s)", e.To, by, e.Item))
	}

	return false
}
