// Package sim is zmina's shift simulator: the real shift code, run by a driver (internal/cli/simulate runs zmina's own
// commands in process), against a made-up machine (World) whose seats take lines and work tasks, under a seeded
// schedule that breaks things on purpose — the ticker killed mid-beat, a task file unreadable or half written, a seat
// that dies mid-turn, a look that tells nothing, the clock jumping after a sleep. After every step it checks what must
// never happen (check.go). Every choice comes from one seeded generator and the world's own clock, so a seed is the
// whole input: a failing seed replays exactly. No model, no tmux, no network.
package sim

import (
	"cmp"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
)

// Driver runs zmina against the world: one beat of the ticker, or one command as a role would run it.
type Driver interface {
	// Beat runs one whole beat (shift.RunTick). mark is called at every step the beat notes (Shift.Mark); a mark that
	// panics with ErrDied is the ticker killed there: the driver recovers and reports died, nothing more of the beat runs.
	Beat(mark func(phase, detail string)) (died bool, out []string, err error)
	// Run runs `zmina <args>` as role ("" the owner's hand).
	Run(role string, args ...string) (string, error)
	// Hook runs role's session-start hook as Claude Code does in session sid, for source (startup, clear, compact): it
	// tells the session its start's tag, and until it has, no line of zmina's goes to the role.
	Hook(role, sid, source string) (string, error)
}

// ErrDied is the ticker killed at a mark.
var ErrDied = errors.New("sim: the ticker died here")

// Config is one run.
type Config struct {
	Seed  uint64
	Steps int
	// Dir is the crew's directory (its files, state.json, tasks/); Crew the crew file in it.
	Dir  string
	Crew string
	// Dispatcher and Seats are the roles the engine plays.
	Dispatcher string
	Seats      []string
	// Start is the world's clock at the first step.
	Start time.Time
	// Faults are the kinds of fault the schedule draws from (Faults: all of them when nil).
	Faults []string
	// Routes is set when the crew file has routes: half the tasks then arrive by them (task new --route), a design task,
	// a continuation of an earlier one or plain work, and go to the seat, or the copy of one, they pick.
	Routes bool
	// Repo is a git repository the crew's work is in (a name under the crew's dir): a third of the tasks made by hand
	// then have a worktree of it, whose close the crew file's auto_review may have reviewed.
	Repo string
	// Aside are seats the engine plays that get no task by hand (a reviewer the routes alone give work).
	Aside []string
	// Profile, when set, is what the seats do and what work comes, from a crew's history (a what-if, or with Replay its
	// past arrivals made again at their own times). Such a run ends at Until, checks no invariant, hashes nothing and
	// keeps no steps: it counts (Metrics).
	Profile *Profile
	Replay  bool
	Until   time.Time
}

// The kinds of fault.
const (
	FaultTickerDies   = "ticker-dies"
	FaultTaskUnread   = "task-unreadable"
	FaultTaskHalf     = "task-half-written"
	FaultSeatDies     = "seat-dies"
	FaultBlind        = "look-tells-nothing"
	FaultClockJump    = "clock-jump"
	FaultStateHalf    = "state-half-written"
	FaultLineCrossing = "line-crossing"
	FaultPlanLimit    = "plan-limit"
)

// Faults is every kind of fault, in the order they are drawn.
var Faults = []string{FaultTickerDies, FaultTaskUnread, FaultTaskHalf, FaultSeatDies, FaultBlind, FaultClockJump,
	FaultStateHalf, FaultLineCrossing, FaultPlanLimit}

// Step is one step of a run, as the trace keeps it.
type Step struct {
	N      int       `json:"n"`
	At     time.Time `json:"at"`
	Kind   string    `json:"kind"`
	Role   string    `json:"role,omitempty"`
	Detail string    `json:"detail,omitempty"`
	Out    string    `json:"out,omitempty"`
	Err    string    `json:"err,omitempty"`
	// Typed are the lines that reached a role's input in the step.
	Typed []Delivery `json:"typed,omitempty"`
	// Hash is of the crew's files after the step: a replay matches it step for step.
	Hash string `json:"hash"`
}

// Result is how a run ended.
type Result struct {
	Seed  uint64
	Steps []Step
	// Violation is the first invariant broken, nil when none was.
	Violation *Violation
	// Played is how many steps a profile run played (it keeps none); Metrics what it counted.
	Played  int
	Metrics *Metrics
}

// Violation is an invariant broken at a step.
type Violation struct {
	Step      int
	Invariant string
	What      string
	// InForce are the faults still in force at the step: a file broken, a look that tells nothing.
	InForce []string
}

func (v *Violation) Error() string {
	return fmt.Sprintf("step %d: %s: %s", v.Step, v.Invariant, v.What)
}

// event is what happens next in the world, at its time; seq orders events of one moment as they were made.
type event struct {
	at   time.Time
	seq  int
	kind string
	role string
	gen  int
	arg  string
}

// Engine is one run.
type Engine struct {
	cfg   Config
	rng   *rand.Rand
	world *World
	seats map[string]*seat
	queue []event
	seq   int
	tasks int
	// made are the tasks recorded, in order.
	made  []string
	steps []Step
	check *checker
	fault *faults
	// marks counts the marks of the beat in progress; dieAt is the mark the ticker dies at (0: it does not).
	marks, dieAt int
	snap         *snapshot
	// metrics are a profile run's counts; roleOf the seat each task was made for.
	metrics *Metrics
	roleOf  map[string]string
}

// New makes a run over a crew in cfg.Dir. The world is the driver's to wire into the shift (World).
func New(cfg Config) *Engine {
	if cfg.Faults == nil {
		cfg.Faults = Faults
	}

	e := &Engine{
		cfg:   cfg,
		rng:   rand.New(rand.NewPCG(cfg.Seed, cfg.Seed^0x5a17)),
		world: newWorld(cfg.Start),
		seats: map[string]*seat{},
	}

	for _, r := range slices.Concat([]string{cfg.Dispatcher}, cfg.Seats, cfg.Aside) {
		e.seats[r] = &seat{role: r, dispatcher: r == cfg.Dispatcher}
	}

	e.roleOf = map[string]string{}

	if cfg.Profile != nil {
		e.metrics = newMetrics()
	}

	e.world.onLine = e.took
	e.world.onStart = e.started
	e.check = newChecker(e)
	e.fault = newFaults(e)

	return e
}

// World is the machine the driver wires into the shift as its Tmux and Registry.
func (e *Engine) World() *World { return e.world }

// Peer is the roles' own channel (Claude Code's inbox socket), for the driver to wire in as the shift's Peer.
func (e *Engine) Peer() *Peer { return &Peer{w: e.world} }

// Run plays the steps. It stops at the first invariant broken.
func (e *Engine) Run(d Driver) Result {
	if e.cfg.Profile != nil {
		return e.runProfile(d)
	}

	e.at(e.world.now, "beat", "", 0, "")
	e.at(e.world.now.Add(e.gap(2*time.Minute, 10*time.Minute)), "arrival", "", 0, "")
	e.at(e.world.now.Add(e.gap(5*time.Minute, 20*time.Minute)), "fault", "", 0, "")

	e.check.start()

	for n := 1; n <= e.cfg.Steps && len(e.queue) > 0; n++ {
		ev := e.next()
		if ev.at.After(e.world.now) {
			e.world.now = ev.at
		}

		st := Step{N: n, At: e.world.now, Kind: ev.kind, Role: ev.role, Detail: ev.arg}
		e.do(d, ev, &st)

		st.Typed, e.world.typed = e.world.typed, nil

		st.Hash = e.check.hash()
		e.steps = append(e.steps, st)

		if v := e.check.after(n, st); v != nil {
			v.InForce = e.fault.inForce()

			return Result{Seed: e.cfg.Seed, Steps: e.steps, Violation: v}
		}
		if !e.cfg.Until.IsZero() && !st.At.Before(e.cfg.Until) {
			break
		}
	}

	return Result{Seed: e.cfg.Seed, Steps: e.steps}
}

func (e *Engine) do(d Driver, ev event, st *Step) {
	switch ev.kind {
	case "beat":
		e.beat(d, st)
		e.at(e.world.now.Add(time.Minute), "beat", "", 0, "")
	case "arrival":
		if e.cfg.Profile != nil {
			e.arriveProfile(d, ev, st)

			return
		}

		e.arrive(d, st)
		e.at(e.world.now.Add(e.gap(5*time.Minute, 40*time.Minute)), "arrival", "", 0, "")
	case "fault":
		e.fault.begin(d, st)
		e.at(e.world.now.Add(e.gap(2*time.Minute, 25*time.Minute)), "fault", "", 0, "")
	case "mend":
		e.fault.end(ev, st)
	case "turn-end":
		e.turnEnd(ev, st)
	case "wake":
		e.wake(ev, st)
	case "act":
		e.act(d, ev, st)
	case "hook":
		e.hook(d, ev, st)
	}
}

// beat runs the ticker's beat; a fault may kill it at one of its marks.
func (e *Engine) beat(d Driver, st *Step) {
	e.marks, e.dieAt = 0, 0
	if e.fault.on(FaultTickerDies) && e.rng.IntN(6) == 0 {
		e.dieAt = 1 + e.rng.IntN(24)
	}

	died, out, err := d.Beat(e.mark)
	st.Out = strings.Join(out, "\n")

	if err != nil {
		st.Err = err.Error()
	}

	if died {
		st.Kind, st.Detail = "beat", fmt.Sprintf("the ticker died at mark %d", e.dieAt)
		e.snap.restore()
		e.snap = nil
	}
}

// mark is the beat's Mark: at the dieAt-th, the crew's files are taken as they are (what a process killed now leaves) and
// the ticker dies.
func (e *Engine) mark(string, string) {
	e.marks++
	if e.dieAt == 0 || e.marks != e.dieAt {
		return
	}

	e.snap = takeSnapshot(e.cfg.Dir)

	panic(ErrDied)
}

// arrive records a new task for a seat, as the owner's hand would, or by the crew file's routes.
func (e *Engine) arrive(d Driver, st *Step) {
	e.tasks++
	what := fmt.Sprintf("sim work %d", e.tasks)
	args := []string{"task", "new", e.cfg.Seats[e.rng.IntN(len(e.cfg.Seats))], what}

	if e.cfg.Repo != "" && e.rng.IntN(3) == 0 {
		args = []string{"task", "new", e.cfg.Seats[e.rng.IntN(len(e.cfg.Seats))], "--worktree", "--repo", e.cfg.Repo, what}
	}

	if e.cfg.Routes && e.rng.IntN(2) == 0 {
		args = []string{"task", "new", "--route"}

		switch k := e.rng.IntN(3); {
		case k == 0:
			args = append(args, "--kind", "design")
		case k == 1 && len(e.made) > 0:
			args = append(args, "--after", e.made[e.rng.IntN(len(e.made))])
		}

		args = append(args, what)
	}

	e.make(d, args, st)
}

// make runs a task new and starts the seat it went to when that one is down.
func (e *Engine) make(d Driver, args []string, st *Step) {
	out, err := d.Run("", args...)
	st.Out = out
	st.Detail = strings.Join(args[2:len(args)-1], " ")

	if err != nil {
		st.Err = err.Error()

		return
	}

	// "T-15 · dev#2 (rule 6: …)": the task and the seat that has it.
	f := strings.Fields(out)
	if len(f) < 3 || !strings.HasPrefix(f[0], "T-") || f[1] != "·" {
		return
	}

	id, role := f[0], f[2]
	e.made = append(e.made, id)
	e.roleOf[id] = role
	st.Role = role

	if e.metrics != nil {
		e.metrics.arrived(id, e.world.now)
	}

	// A seat that is down is started on the task, as the dispatcher does with the command task new names.
	if _, up := e.world.up(role); !up {
		base, n, isCopy := strings.Cut(role, "#")
		if isCopy {
			base += " --as " + n
		}

		e.at(e.world.now.Add(30*time.Second), "act", e.cfg.Dispatcher, 0, "up "+base+" --task "+id)
	}
}

// at schedules an event.
func (e *Engine) at(t time.Time, kind, role string, gen int, arg string) {
	e.seq++
	e.queue = append(e.queue, event{at: t, seq: e.seq, kind: kind, role: role, gen: gen, arg: arg})
}

// next takes the earliest event.
func (e *Engine) next() event {
	i := 0
	for j := range e.queue {
		if c := e.queue[j].at.Compare(e.queue[i].at); c < 0 || (c == 0 && e.queue[j].seq < e.queue[i].seq) {
			i = j
		}
	}

	ev := e.queue[i]
	e.queue = slices.Delete(e.queue, i, i+1)

	return ev
}

// gap is a random length of time in [lo, hi).
func (e *Engine) gap(lo, hi time.Duration) time.Duration {
	return lo + time.Duration(e.rng.Int64N(int64(hi-lo)))
}

// sleep moves every event by d: the machine slept, nothing ran, and everything resumes as it was.
func (e *Engine) sleep(d time.Duration) {
	for i := range e.queue {
		e.queue[i].at = e.queue[i].at.Add(d)
	}

	e.world.now = e.world.now.Add(d)
	e.world.woke = e.world.now
}

// sortedSeats are the roles the engine plays, in a fixed order.
func (e *Engine) sortedSeats() []*seat {
	out := make([]*seat, 0, len(e.seats))
	for _, s := range e.seats {
		out = append(out, s)
	}

	slices.SortFunc(out, func(a, b *seat) int { return cmp.Compare(a.role, b.role) })

	return out
}
