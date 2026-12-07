package sim

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/events"
)

// Metrics are what a profile run (a what-if, a replay) counts of its shift.
type Metrics struct {
	Days     float64 `json:"days"`
	Arrived  int     `json:"arrived"`
	Accepted int     `json:"accepted"`
	Done     int     `json:"done"`
	// AcceptWait and DoneWait are the minutes from a task's arrival to its accept and to its close, of the tasks that got
	// there.
	AcceptWait Dist `json:"accept_wait,omitempty"`
	DoneWait   Dist `json:"done_wait,omitempty"`
	// BusyHours are the hours each role (its copies with it) spent in turns.
	BusyHours map[string]float64 `json:"busy_hours"`
	// Replies, Reread (millions of tokens: the context every reply read again) and Dollars are the work's size and cost.
	Replies int     `json:"replies"`
	Reread  float64 `json:"reread_m"`
	Dollars float64 `json:"dollars"`
	// Compactions, Restarts and Holds count the ticker's acts; HeldHours the hours a plan was held.
	Compactions int     `json:"compactions"`
	Restarts    int     `json:"restarts"`
	Holds       int     `json:"holds"`
	HeldHours   float64 `json:"held_hours"`
	// Refused counts the tasks a task new did not make, Refusals the first of its errors.
	Refused  int      `json:"refused,omitempty"`
	Refusals []string `json:"refusals,omitempty"`
	// Five and Week are the Claude plan's windows at the end, in percent.
	Five float64 `json:"five"`
	Week float64 `json:"week"`

	arrivedAt, acceptedAt, doneAt map[string]time.Time
}

func newMetrics() *Metrics {
	return &Metrics{BusyHours: map[string]float64{}, arrivedAt: map[string]time.Time{}, acceptedAt: map[string]time.Time{},
		doneAt: map[string]time.Time{}}
}

func (m *Metrics) arrived(id string, at time.Time) {
	if m != nil {
		m.arrivedAt[id] = at
	}
}

// accepted and done mark the first accept and close of a task this run made.
func (m *Metrics) accepted(id string, at time.Time) { m.mark(m.acceptedAt0(), id, at) }

func (m *Metrics) done(id string, at time.Time) { m.mark(m.doneAt0(), id, at) }

func (m *Metrics) mark(seen map[string]time.Time, id string, at time.Time) {
	if m == nil {
		return
	}

	if _, made := m.arrivedAt[id]; !made {
		return
	}

	if _, ok := seen[id]; !ok {
		seen[id] = at
	}
}

func (m *Metrics) acceptedAt0() map[string]time.Time {
	if m == nil {
		return nil
	}

	return m.acceptedAt
}

func (m *Metrics) doneAt0() map[string]time.Time {
	if m == nil {
		return nil
	}

	return m.doneAt
}

func (m *Metrics) busy(role string, d time.Duration) {
	if m == nil || d <= 0 {
		return
	}

	base, _, _ := strings.Cut(role, "#")
	m.BusyHours[base] += d.Hours()
}

// finish adds what the crew's files say: the ticker's acts from its events, the waits, the plan at the end.
func (m *Metrics) finish(e *Engine, end time.Time) {
	m.Days = end.Sub(e.cfg.Start).Hours() / 24
	m.Arrived, m.Accepted, m.Done = len(m.arrivedAt), len(m.acceptedAt), len(m.doneAt)

	var acc, done []float64

	for id, at := range m.arrivedAt {
		if a, ok := m.acceptedAt[id]; ok {
			acc = append(acc, a.Sub(at).Minutes())
		}

		if d, ok := m.doneAt[id]; ok {
			done = append(done, d.Sub(at).Minutes())
		}
	}

	m.AcceptWait, m.DoneWait = DistOf(acc), DistOf(done)

	e.world.roll()
	m.Five, m.Week = e.world.plan.five, e.world.plan.week

	evs, _ := (&events.Log{Path: filepath.Join(e.cfg.Dir, "events.jsonl")}).Read(events.Filter{})

	var held time.Time

	for _, ev := range evs {
		switch ev.Event {
		case "compacted":
			m.Compactions++
		case "restarted":
			m.Restarts++
		case "limit-hold":
			m.Holds++

			if held.IsZero() {
				held = ev.TS
			}
		case "limit-release":
			if !held.IsZero() {
				m.HeldHours += ev.TS.Sub(held).Hours()
				held = time.Time{}
			}
		}
	}

	if !held.IsZero() {
		m.HeldHours += end.Sub(held).Hours()
	}
}

// runProfile plays a what-if or a replay until cfg.Until: the work from the profile, no fault, no check.
func (e *Engine) runProfile(d Driver) Result {
	p := e.cfg.Profile
	e.at(e.world.now, "beat", "", 0, "")

	switch {
	case e.cfg.Replay:
		for i, a := range p.Arrivals {
			if at := e.cfg.Start.Add(a.At.Sub(p.From)); at.Before(e.cfg.Until) {
				e.at(at, "arrival", "", 0, strconv.Itoa(i))
			}
		}
	case len(p.Arrivals) > 0:
		// The work comes from a generator of its own, drawn whole at the start: two crew files run with one seed meet the
		// same tasks at the same times, whatever their seats do.
		rng := rand.New(rand.NewPCG(e.cfg.Seed, 0xa441))
		perSecond := float64(len(p.Arrivals)) / max(1, p.Span().Seconds())

		for at := e.cfg.Start; ; {
			at = at.Add(time.Duration(-math.Log(1-rng.Float64()) / perSecond * float64(time.Second)))
			if !at.Before(e.cfg.Until) {
				break
			}

			e.at(at, "arrival", "", 0, strconv.Itoa(rng.IntN(len(p.Arrivals))))
		}
	}

	n := 0

	for len(e.queue) > 0 {
		ev := e.next()
		if !ev.at.Before(e.cfg.Until) {
			break
		}

		if ev.at.After(e.world.now) {
			e.world.now = ev.at
		}

		st := Step{N: n + 1, At: e.world.now, Kind: ev.kind, Role: ev.role, Detail: ev.arg}
		e.do(d, ev, &st)
		e.world.typed = nil
		n++
	}

	e.world.now = e.cfg.Until
	e.metrics.finish(e, e.cfg.Until)

	return Result{Seed: e.cfg.Seed, Played: n, Metrics: e.metrics}
}

// arriveProfile makes a task like a recorded one (ev.arg is its index): in a replay that one, in a what-if one drawn at
// random.
func (e *Engine) arriveProfile(d Driver, ev event, st *Step) {
	p := e.cfg.Profile

	i, _ := strconv.Atoi(ev.arg)
	a := p.Arrivals[i]

	e.tasks++
	made := len(e.made)
	e.make(d, e.argsFor(a, fmt.Sprintf("sim work %d", e.tasks)), st)

	if st.Err == "" && len(e.made) == made {
		st.Err = "no task in what it printed: " + st.Out
	}

	if st.Err != "" {
		e.metrics.Refused++

		if why := strings.TrimSpace(st.Err); len(e.metrics.Refusals) < 3 && !slices.Contains(e.metrics.Refusals, why) {
			e.metrics.Refusals = append(e.metrics.Refusals, why)
		}
	}
}

// argsFor is the task new that makes work like a recorded arrival: by the routes when the pool placed it or its role is
// not in this crew file, for its role when it is, else for a seat drawn at random.
func (e *Engine) argsFor(a Arrival, what string) []string {
	known := slices.Contains(e.cfg.Seats, a.Role) || slices.Contains(e.cfg.Aside, a.Role)

	var args []string

	switch {
	case e.cfg.Routes && (a.Pool || !known):
		args = []string{"task", "new", "--route"}
		if a.Project != "" {
			args = append(args, "--project", a.Project)
		}
	case known:
		args = []string{"task", "new", a.Role}
	default:
		args = []string{"task", "new", e.cfg.Seats[e.rng.IntN(len(e.cfg.Seats))]}
	}

	if a.Worktree && e.cfg.Repo != "" {
		args = append(args, "--worktree", "--repo", e.cfg.Repo)
	}

	return append(args, what)
}

// turnLength is how long a seat's turn takes.
func (e *Engine) turnLength(s *seat) time.Duration {
	if p := e.cfg.Profile; p != nil {
		if r := p.Of(s.role); len(r.TurnSeconds) > 0 {
			return clampDur(time.Duration(r.TurnSeconds.Draw(e.rng)*float64(time.Second)), 20*time.Second, 2*time.Hour)
		}
	}

	return e.gap(time.Minute, 12*time.Minute)
}

// workGap is the wait between two turns of a seat's work (a build, a run it waits on).
func (e *Engine) workGap(s *seat) time.Duration {
	if p := e.cfg.Profile; p != nil {
		if r := p.Of(s.role); len(r.GapSeconds) > 0 {
			return clampDur(time.Duration(r.GapSeconds.Draw(e.rng)*float64(time.Second)), 30*time.Second, 2*time.Hour)
		}
	}

	return e.gap(time.Minute, 15*time.Minute)
}

// turnCost ends a working turn: its conversation grows, the plan is spent, and a profile run counts the replies, what they
// read again and what they cost.
func (e *Engine) turnCost(s *seat) {
	p := e.cfg.Profile
	if p == nil {
		grow := 8_000 + e.rng.IntN(30_000)
		e.world.end(s.role, grow, false)
		// A turn's cost follows what it read: some 0.2 to 1 percent of the five-hour window.
		e.world.spend(float64(grow)/40_000, float64(grow)/400_000)

		return
	}

	r := p.Of(s.role)
	replies := max(1, int(math.Round(r.TurnReplies.Draw(e.rng))))
	grow := 0.0

	for range replies {
		grow += max(0, r.Growth.Draw(e.rng))
	}

	start := 0
	if sess := e.world.session(s.role); sess != nil {
		start = sess.context
	}

	e.world.end(s.role, int(grow), false)

	dollars := float64(replies) * r.Dollars
	e.world.spend(dollars*p.FivePerDollar, dollars*p.WeekPerDollar)

	m := e.metrics
	m.Replies += replies
	m.Reread += (float64(replies)*float64(start) + grow*float64(replies-1)/2) / 1e6
	m.Dollars += dollars
}

// newWork is a task a seat accepted: the turns it takes, and what it asks the owner.
func (e *Engine) newWork(s *seat, id string) work {
	p := e.cfg.Profile
	if p == nil {
		return work{id: id, turns: 1 + e.rng.IntN(4)}
	}

	r := p.Of(s.role)
	perTurn := max(1, r.TurnReplies.Mean())
	w := work{id: id, turns: min(200, max(1, int(math.Round(r.Replies.Draw(e.rng)/perTurn))))}

	if e.rng.Float64() < r.AskRate() {
		w.ask = clampDur(time.Duration(r.AskSeconds.Draw(e.rng)*float64(time.Second)), time.Minute, 24*time.Hour)
	}

	return w
}

// rejects is a reviewer's verdict on the review task id: a reject one time in three, or in a profile run as often as the
// author's role's work was rejected.
func (e *Engine) rejects(d Driver, id string) bool {
	p := e.cfg.Profile
	if p == nil {
		return e.rng.IntN(3) == 0
	}

	out, err := d.Run("", "task", "show", id, "--json")
	if err != nil {
		return false
	}

	var t struct {
		Review *struct {
			Of string `json:"of"`
		} `json:"review"`
	}

	if json.Unmarshal([]byte(out), &t) != nil || t.Review == nil {
		return false
	}

	return e.rng.Float64() < p.Of(e.roleOf[t.Review.Of]).RejectRate()
}

func clampDur(d, lo, hi time.Duration) time.Duration { return min(hi, max(lo, d)) }
