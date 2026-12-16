package simulate

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/sim"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/spf13/cobra"
)

// simTurnGap is the longest pause within one turn: replies further apart are two turns. simWaitCap is the longest wait
// between two turns taken for work waited on; a longer one is a seat with nothing to do.
const (
	simTurnGap = 2 * time.Minute
	simWaitCap = 2 * time.Hour
)

func (a *area) simProfileCommand() *cobra.Command {
	var (
		since  string
		asJSON bool
	)

	c := &cobra.Command{
		Use:   "profile",
		Short: "What this crew's history says of each role's work: the seats a what-if runs (read-only, no model)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := txt.ParseAge(since)
			if err != nil {
				return err
			}

			p, err := a.simProfile(time.Now().Add(-d), time.Now())
			if err != nil {
				return err
			}

			if asJSON {
				enc := json.NewEncoder(a.Out)
				enc.SetIndent("", "  ")

				return enc.Encode(p)
			}

			printSimProfile(a.Out, p)

			return nil
		},
	}

	c.Flags().StringVar(&since, "since", "14d", "how far back the history goes: 7d, 14d, 30d")
	c.Flags().BoolVar(&asJSON, "json", false, "the profile as JSON (what sim whatif --profile reads)")

	return c
}

// simProfile reads the crew's history between from and to: its sessions' replies as zmina usage reads them, its tasks,
// reviews and owner asks, and the plan's last reading.
func (a *area) simProfile(from, to time.Time) (*sim.Profile, error) {
	c, err := a.LoadCrew()
	if err != nil {
		return nil, err
	}

	prices, err := cost.Load(budget.PricesPath())
	if err != nil {
		return nil, err
	}

	p := &sim.Profile{From: from, To: to, Roles: map[string]*sim.RoleProfile{}}

	// The plan's windows reach back a week: the replies are read from the earlier of that and from.
	reading, _ := limits.ReadClaude(c.Layout().Limits())
	readFrom := from

	if reading != nil && reading.SevenDay != nil && reading.SevenDay.Resets != nil {
		if week := reading.SevenDay.Resets.Add(-7 * 24 * time.Hour); week.Before(readFrom) {
			readFrom = week
		}
	}

	sessions, ledgers, _, _, problems := usage.Sessions([]usage.Crew{{Key: a.CrewKey(), Path: a.CrewPath()}}, "", readFrom, nil, nil, false)
	p.Notes = append(p.Notes, problems...)

	tasks, err := cli.TaskStore(c).All()
	if err != nil {
		p.Notes = append(p.Notes, "tasks: "+err.Error())
	}

	byID := map[string]task.Task{}
	for _, t := range tasks {
		byID[t.ID] = t
	}

	type samples struct{ replies, turnReplies, turnSeconds, gaps, growth, askWaits []float64 }

	all := &samples{}
	per := map[string]*samples{}
	role := func(name string) (*sim.RoleProfile, *samples) {
		base, _, _ := strings.Cut(name, "#")
		if p.Roles[base] == nil {
			p.Roles[base], per[base] = &sim.RoleProfile{}, &samples{}
		}

		return p.Roles[base], per[base]
	}

	// The shape of the work: turns, waits, growth, from each session's own replies in the span.
	for _, s := range simSeatSessions(sessions) {
		ms := slices.DeleteFunc(slices.Clone(s.Messages), func(m registry.Message) bool {
			return m.Sub || m.At.Before(from) || m.At.After(to)
		})
		if len(ms) == 0 {
			continue
		}

		sort.SliceStable(ms, func(i, j int) bool { return ms[i].At.Before(ms[j].At) })

		_, sm := role(s.Group)
		start, n := ms[0].At, 1

		endTurn := func(last time.Time) {
			for _, x := range []*samples{sm, all} {
				x.turnReplies = append(x.turnReplies, float64(n))
				x.turnSeconds = append(x.turnSeconds, max(20, last.Sub(start).Seconds()))
			}
		}

		for i := 1; i < len(ms); i++ {
			prev, m := ms[i-1], ms[i]

			if gap := m.At.Sub(prev.At); gap > simTurnGap {
				endTurn(prev.At)

				if gap <= simWaitCap {
					sm.gaps, all.gaps = append(sm.gaps, gap.Seconds()), append(all.gaps, gap.Seconds())
				}

				start, n = m.At, 0
			}

			n++

			if g := m.Prompt() - prev.Prompt(); g > 0 && !m.Compacted {
				sm.growth, all.growth = append(sm.growth, float64(g)), append(all.growth, float64(g))
			}
		}

		endTurn(ms[len(ms)-1].At)
	}

	// The replies of each task, and what a reply costs, priced as zmina usage prices it.
	inSpan := make([]cost.Session, 0, len(sessions))
	for _, s := range sessions {
		s.Messages = slices.DeleteFunc(slices.Clone(s.Messages), func(m registry.Message) bool { return m.At.Before(from) || m.At.After(to) })
		inSpan = append(inSpan, s)
	}

	cells := cost.Cells(inSpan, ledgers, prices, nil)

	for _, row := range cost.Group(cells, "task") {
		t, ok := byID[row.Key]
		if !ok || t.Review != nil {
			continue
		}

		_, sm := role(t.Role)
		sm.replies, all.replies = append(sm.replies, float64(row.Turns)), append(all.replies, float64(row.Turns))
	}

	turns, dollars := 0, 0.0

	for _, row := range cost.Group(cells, "role") {
		if row.Turns == 0 || row.Key == "" {
			continue
		}

		r, _ := role(row.Key)
		r.Dollars = row.Cost / float64(row.Turns)
		turns, dollars = turns+row.Turns, dollars+row.Cost
	}

	if turns > 0 {
		p.Crew.Dollars = dollars / float64(turns)
	}

	// The work that came, and how it fared in review.
	for _, t := range tasks {
		if t.Created.Before(from) || t.Created.After(to) {
			continue
		}

		if rv := t.Review; rv != nil {
			if of, ok := byID[rv.Of]; ok {
				r, _ := role(of.Role)

				switch rv.Verdict {
				case task.VerdictAccept:
					r.Accepted++
					p.Crew.Accepted++
				case task.VerdictReject:
					r.Rejected++
					p.Crew.Rejected++
				}
			}

			continue
		}

		base, _, _ := strings.Cut(t.Role, "#")
		r, _ := role(base)
		r.Tasks++
		p.Crew.Tasks++
		p.Arrivals = append(p.Arrivals, sim.Arrival{At: t.Created, Role: base, Pool: t.Route != nil && t.Route.Rule == 6,
			Worktree: t.Worktree != "", Project: t.Project})
	}

	sort.SliceStable(p.Arrivals, func(i, j int) bool { return p.Arrivals[i].At.Before(p.Arrivals[j].At) })

	// What the owner was asked, and how long each waited for him.
	items, _, err := (&asks.Store{Dir: c.Layout().Asks()}).Scan()
	if err != nil {
		p.Notes = append(p.Notes, "asks: "+err.Error())
	}

	for _, it := range items {
		// A decision a role took and carried on with waits on nobody.
		t, ok := byID[it.Task]
		if !ok || it.Kind == asks.Decided || it.Created.Before(from) || it.Created.After(to) {
			continue
		}

		r, sm := role(t.Role)
		r.Asks++
		p.Crew.Asks++

		if it.State != asks.Open && it.Updated.After(it.Created) {
			w := it.Updated.Sub(it.Created).Seconds()
			sm.askWaits, all.askWaits = append(sm.askWaits, w), append(all.askWaits, w)
		}
	}

	fill := func(r *sim.RoleProfile, x *samples) {
		r.Replies, r.TurnReplies, r.TurnSeconds = sim.DistOf(x.replies), sim.DistOf(x.turnReplies), sim.DistOf(x.turnSeconds)
		r.GapSeconds, r.Growth, r.AskSeconds = sim.DistOf(x.gaps), sim.DistOf(x.growth), sim.DistOf(x.askWaits)
	}

	for name, r := range p.Roles {
		fill(r, per[name])
	}

	fill(&p.Crew, all)

	p.FivePerDollar, p.WeekPerDollar = planPerDollar(reading, sessions, ledgers, prices, to)
	if p.WeekPerDollar == 0 {
		p.Notes = append(p.Notes, "the Claude plan's reading is missing or stale: the runs do not spend the plan")
	}

	return p, nil
}

// simSeatSessions are the sessions as one seat's replies in order: a Codex role's turns come each as a session of one
// reply (its usage records), joined here by the role that ran them.
func simSeatSessions(sessions []cost.Session) []cost.Session {
	var out []cost.Session

	joined := map[string]int{}

	for _, s := range sessions {
		if len(s.Messages) != 1 {
			out = append(out, s)

			continue
		}

		i, ok := joined[s.Crew+"\x00"+s.Role]
		if !ok {
			i = len(out)
			joined[s.Crew+"\x00"+s.Role] = i
			s.Messages = slices.Clone(s.Messages)
			out = append(out, s)

			continue
		}

		out[i].Messages = append(out[i].Messages, s.Messages...)
	}

	return out
}

// planPerDollar is the percent of each Claude window one API dollar spent: each window's percent now over the dollars of
// the replies since the window began (0 when the window is not known or no dollar was spent in it).
func planPerDollar(c *limits.Claude, sessions []cost.Session, ledgers map[string]cost.Ledger, prices cost.Table, now time.Time) (five, week float64) {
	if c == nil {
		return 0, 0
	}

	c.Judge(now)

	per := func(w *limits.Window, span time.Duration) float64 {
		if w == nil || w.Stale || w.Resets == nil {
			return 0
		}

		since := w.Resets.Add(-span)
		in := make([]cost.Session, 0, len(sessions))

		for _, s := range sessions {
			s.Messages = slices.DeleteFunc(slices.Clone(s.Messages), func(m registry.Message) bool {
				// The plan is Claude's: a Codex reply bills another one.
				return m.At.Before(since) || !strings.HasPrefix(m.Model, "claude")
			})
			in = append(in, s)
		}

		if spent := cost.Total(cost.Cells(in, ledgers, prices, nil)).Cost; spent > 0 {
			return w.Used / spent
		}

		return 0
	}

	return per(c.FiveHour, 5*time.Hour), per(c.SevenDay, 7*24*time.Hour)
}

// printSimProfile prints a profile as a table, a row a role.
func printSimProfile(out io.Writer, p *sim.Profile) {
	fmt.Fprintf(out, "history %s – %s: %d tasks\n", p.From.Format(time.DateOnly), p.To.Format(time.DateOnly), len(p.Arrivals))

	if p.WeekPerDollar > 0 {
		fmt.Fprintf(out, "plan: a dollar spends %.3f%% of the 5h window, %.3f%% of the 7d window\n", p.FivePerDollar, p.WeekPerDollar)
	}

	fmt.Fprintf(out, "%-14s %5s %9s %12s %9s %9s %10s %8s %7s %5s\n", "ROLE", "TASKS", "REPLIES", "TURN", "TURN-LEN", "WAIT", "GROWTH",
		"$/REPLY", "REJECT", "ASKS")

	names := make([]string, 0, len(p.Roles))
	for n := range p.Roles {
		names = append(names, n)
	}

	slices.Sort(names)

	row := func(name string, r *sim.RoleProfile) {
		fmt.Fprintf(out, "%-14s %5d %9.0f %12.1f %9s %9s %10.0f %8.3f %6.0f%% %5d\n", name, r.Tasks, r.Replies.Mean(),
			r.TurnReplies.Mean(), simSecs(r.TurnSeconds.Mean()), simSecs(r.GapSeconds.Mean()), r.Growth.Mean(), r.Dollars,
			100*r.RejectRate(), r.Asks)
	}

	for _, n := range names {
		row(n, p.Roles[n])
	}

	row("(crew)", &p.Crew)

	for _, n := range p.Notes {
		fmt.Fprintln(out, "note:", n)
	}
}

func simSecs(s float64) string { return (time.Duration(s) * time.Second).Round(time.Second).String() }
