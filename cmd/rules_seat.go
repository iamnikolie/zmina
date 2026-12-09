package cmd

import (
	"fmt"
	"time"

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

// The seat rule's facts (one more instance of a role with instances:), gathered by zmina: the role and its instances: from the
// crew file, rules.seat.max, the tasks queued at its busy instances from the ledger, the host's memory (Linux: MemAvailable, full
// pressure and the resident memory of every live seat; macOS: the pressure level and the starts the start guard held), and the
// role's plan against its pace line and checkpoint share. Nothing is started: the rule only judges.

// ruleHost is the host as the seat rule reads it: its memory figures and the resident memory of a process and those under it.
type ruleHost struct {
	figures func() host.Memory
	rss     func(pid int) (int64, bool)
}

// hostForRules is the host the rules read (a.ruleHost, nil: this machine).
func (a *app) hostForRules() ruleHost {
	if a.ruleHost != nil {
		return *a.ruleHost
	}

	return ruleHost{figures: host.Figures, rss: host.RSS}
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

// seatLedgerFacts are the seat rule's facts zmina keeps itself, read under the state: the role of the ask's task and its
// instances:, rules.seat.max, the tasks queued at its busy instances, the pids of the crew's live seats, the role's plan and the
// starts held in the last day. pids are what the host is asked of afterwards, out of the state's lock.
func seatLedgerFacts(f *rule.SeatFacts, s *shift.Shift, t task.Task) (pids []int) {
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

	if evs, err := eventLog(s.Crew).Read(events.Filter{Since: now.Add(-rule.SeatHeldWindow)}); err == nil {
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

// seatHostFacts are the seat rule's facts from the host and the plan limits, read out of the state's lock: the memory figures, the
// resident memory of each live seat (pids) and the plan's pace, windows and checkpoint share.
func seatHostFacts(f *rule.SeatFacts, c *crew.Crew, h ruleHost, pids []int, now time.Time) {
	m := h.figures()
	f.Host, f.Avail, f.Full, f.Level = m.OS, m.Avail, m.Full, m.Level

	if f.Host == rule.HostLinux {
		for _, pid := range pids {
			if kb, ok := h.rss(pid); ok {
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
