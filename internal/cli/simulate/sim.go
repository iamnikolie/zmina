package simulate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/sim"
	"github.com/iamnikolie/zmina/internal/watch"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// DefaultRoles is the crew zmina sim runs when none is given: a dispatcher, a dev of three instances whose conversations fill
// fast, so the ticker compacts them often, a designer the ticker restarts fresh from its note, by its thresholds, and a
// reviewer the crew file calls of the other model family (the machine plays it as any seat: no Codex runs). The routes give
// design work to the designer, a continuation to the seat that held the task, a review to the reviewer and the rest to the
// pool; auto_review has the close of a worktree task reviewed.
const DefaultRoles = `roles:
  dispatcher:
    boot: sim boot
    context_max: 200k
    keep: always
  dev:
    boot: sim boot
    context_max: 60k
    keep: manual
    instances: 3
  designer:
    boot: sim boot
    restart_at: 120k
    restart_idle: 20m
    restart_done: 80k
    keep: always
  reviewer:
    boot: sim boot
    model: gpt-5
    context_max: 120k
    keep: manual
routes:
  - continuation: {fresh_over: 80}
  - kind: {design: designer}
  - review: {first: reviewer}
  - pool: {seats: [dev, designer], by: limits}
busy: copy-or-pool
auto_review: on
`

// Env is the environment a run takes over: nothing of the session it is called from (its role, crew, Claude or Codex
// session) reaches the commands it runs, and HOME is the run's own, so no file of a real crew is read or written.
var Env = []string{"HOME", "ZMINA_ROLE", "ZMINA_CREW", "ZMINA_PLUGIN", "ZMINA_UI_TOKEN", "CODEX_THREAD_ID", "CODEX_HOME",
	"CLAUDE_CODE_SESSION_ID", "CLAUDE_CONFIG_DIR", "XDG_CONFIG_HOME", "TMUX", "TMUX_PANE", "TMUX_TMPDIR",
	"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_AUTHOR_DATE", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "GIT_COMMITTER_DATE",
	"GIT_CONFIG_NOSYSTEM", "GIT_DIR", "GIT_WORK_TREE"}

// simGit is the git identity and clock of a run: a commit's id is of its date, so a replay makes the same ones.
var simGit = map[string]string{"GIT_AUTHOR_NAME": "sim", "GIT_AUTHOR_EMAIL": "sim@example.invalid", "GIT_COMMITTER_NAME": "sim",
	"GIT_COMMITTER_EMAIL": "sim@example.invalid", "GIT_AUTHOR_DATE": "2026-11-02T09:00:00Z", "GIT_COMMITTER_DATE": "2026-11-02T09:00:00Z",
	"GIT_CONFIG_NOSYSTEM": "1"}

func (a *area) simCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "sim",
		Short: "Run the shift against a made-up machine that breaks on purpose, and check what must never happen",
	}

	c.AddCommand(a.simRunCommand(), a.simProfileCommand(), a.simWhatifCommand(), a.simJobCommand())

	return c
}

func (a *area) simRunCommand() *cobra.Command {
	var (
		seed      uint64
		seeds     int
		steps     int
		duration  time.Duration
		faults    string
		trace     string
		keep      bool
		replay    bool
		crewFile  string
		lastShown int
	)

	c := &cobra.Command{
		Use:   "run",
		Short: "Run seeded shifts with faults; a broken invariant prints its seed, the steps before it and how to replay it",
		Long: `Runs zmina's own commands in this process against a made-up machine (no tmux, no claude, no network): seats take
lines and work tasks, by hand, by the routes and through the review loop, the ticker beats every simulated minute, and a
seeded schedule breaks things — the ticker killed mid-beat, a plan limit hit, a task file unreadable or half written,
state.json half written, a seat that dies mid-turn, a look that tells nothing, the clock jumping after a sleep, two lines on
one task crossing. After every step it checks: no queued line is lost, none is typed twice, no open task has no holder, a
continuation owed is paid or still owed, the state never goes back, one conversation runs in one place. The crew is a copy in a temp dir (--crew-file: the
roles, routes, review loop and thresholds of one; its programs, plugins, watches, schedules, notify commands and nodes
left out), HOME is that dir: no real crew is read or written.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("seed") {
				seed = rand.Uint64() % 1_000_000
			}

			if duration < 0 || (cmd.Flags().Changed("duration") && duration == 0) {
				return errors.New("use a positive duration")
			}
			if duration > 0 && !cmd.Flags().Changed("steps") {
				steps = 1000000
			}
			if steps < 1 {
				return errors.New("use a positive step limit")
			}
			kinds, err := simFaults(faults)
			if err != nil {
				return err
			}

			roles := DefaultRoles
			if crewFile != "" {
				if roles, err = simRoles(crewFile, a.Err); err != nil {
					return err
				}
			}

			failed := 0

			for i := range max(seeds, 1) {
				s := seed + uint64(i)

				r := simRun{base: Base(s), seed: s, steps: steps, faults: kinds, roles: roles, keep: keep, duration: duration}
				res, dir, err := a.runSimWith(r)
				if err != nil {
					return err
				}

				if replay {
					// Into the same dir: the files kept, when asked, are the replay's, the same byte for byte.
					again, _, err := a.runSimWith(r)
					if err != nil {
						return err
					}

					if at := Diverged(res, again); at != "" {
						fmt.Fprintf(a.Out, "seed %d: the replay diverged at %s\n", s, at)
						failed++

						continue
					}
				}

				if trace != "" {
					if err := simTrace(trace, res); err != nil {
						return err
					}
				}

				if res.Violation == nil {
					if duration > 0 {
						if len(res.Steps) == 0 || res.Steps[len(res.Steps)-1].At.Sub(res.Steps[0].At) < duration {
							return fmt.Errorf("seed %d: step limit before %s of simulated time", s, duration)
						}
						fmt.Fprintf(a.Out, "simulated span %s · ", res.Steps[len(res.Steps)-1].At.Sub(res.Steps[0].At))
					}
					fmt.Fprintf(a.Out, "seed %d: %d steps, every invariant held%s\n", s, len(res.Steps), simKept(dir))

					continue
				}

				failed++

				Report(a.Out, res, faults, crewFile, lastShown)

				if dir != "" {
					fmt.Fprintf(a.Out, "the crew's files: %s\n", dir)
				}
			}

			if failed > 0 {
				return &cli.ExitError{Code: 1, Msg: fmt.Sprintf("%d of %d seeds broke an invariant", failed, max(seeds, 1))}
			}

			return nil
		},
	}

	c.Flags().Uint64Var(&seed, "seed", 0, "the seed (default: a random one, printed)")
	c.Flags().IntVar(&seeds, "seeds", 1, "how many seeds to run, from --seed up")
	c.Flags().DurationVar(&duration, "duration", 0, "play at least this much simulated time, bounded by --steps")
	c.Flags().IntVar(&steps, "steps", 300, "steps per seed")
	c.Flags().StringVar(&faults, "faults", "all", "the kinds of fault, comma-separated: "+strings.Join(sim.Faults, ", ")+"; none for a run without")
	c.Flags().StringVar(&trace, "trace", "", "write each run's steps as JSON lines to this file")
	c.Flags().BoolVar(&keep, "keep", false, "keep the crew's temp dir (always kept when an invariant broke)")
	c.Flags().BoolVar(&replay, "replay-check", false, "run each seed twice and say where the second run diverged")
	c.Flags().StringVar(&crewFile, "crew-file", "", "simulate the roles of this crew file (default: a built-in crew)")
	c.Flags().IntVar(&lastShown, "last", 30, "how many steps before a broken invariant to print")

	return c
}

func simFaults(s string) ([]string, error) {
	switch s {
	case "", "all":
		return nil, nil
	case "none":
		return []string{}, nil
	}

	var out []string

	for _, k := range strings.Split(s, ",") {
		k = strings.TrimSpace(k)
		if !containsString(sim.Faults, k) {
			return nil, fmt.Errorf("no fault %q: %s", k, strings.Join(sim.Faults, ", "))
		}

		out = append(out, k)
	}

	return out, nil
}

func containsString(list []string, s string) bool {
	for _, l := range list {
		if l == s {
			return true
		}
	}

	return false
}

// Base is where a seed runs: always the same directory for one seed, since what zmina writes names its own paths (a
// task packet's id is the hash of its text) and a replay must write the same.
func Base(seed uint64) string {
	return filepath.Join(os.TempDir(), "zmina-sim", fmt.Sprintf("seed-%d", seed))
}

// Run runs one seed in a crew of its own under base, made anew (what an earlier run of the seed left there is
// removed), its command lines through run's root (cli.App.Root, which cmd sets). The dir is removed after, unless
// kept or an invariant broke (then it is returned, for a look). cmd's tests run whole shifts with it.
func Run(run *cli.App, base string, seed uint64, steps int, faults []string, roles string, keep bool) (sim.Result, string, error) {
	return (&area{run}).runSimWith(simRun{base: base, seed: seed, steps: steps, faults: faults, roles: roles, keep: keep})
}

// simRun is one run: a fault run (steps, faults) or, with a profile, a what-if or a replay of days.
type simRun struct {
	duration time.Duration
	base     string
	seed     uint64
	steps    int
	faults   []string
	roles    string
	keep     bool

	profile *sim.Profile
	replay  bool
	days    float64
}

func (a *area) runSimWith(r simRun) (sim.Result, string, error) {
	base, seed, steps, faults, roles, keep := r.base, r.seed, r.steps, r.faults, r.roles, r.keep

	if err := os.RemoveAll(base); err != nil {
		return sim.Result{}, "", err
	}

	restore := simIsolate(base)
	defer restore()

	noSync := fsx.NoSync
	fsx.NoSync = true

	defer func() { fsx.NoSync = noSync }()

	dir := filepath.Join(base, "crew")
	for _, d := range []string{dir, filepath.Join(base, "work"), filepath.Join(base, "ns")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return sim.Result{}, "", err
		}
	}

	if err := simRepo(filepath.Join(base, "work", "app")); err != nil {
		return sim.Result{}, "", err
	}

	self, err := simSelf(base)
	if err != nil {
		return sim.Result{}, "", err
	}

	file := filepath.Join(dir, "crew.yaml")
	body := fmt.Sprintf("name: sim\nnamespace: %s\ndir: %s\nclaude: claude\nremote_control: false\n%s",
		filepath.Join(base, "ns"), filepath.Join(base, "work"), roles)

	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		return sim.Result{}, "", err
	}

	c, err := (&cli.App{CrewFile: file}).LoadCrew()
	if err != nil {
		return sim.Result{}, "", fmt.Errorf("the sim's crew: %w", err)
	}

	// The seats tasks are made for by hand; a seat only the review rule names takes reviews alone.
	var seats, aside []string

	review, _ := c.ReviewRule()

	for _, name := range c.Names() {
		switch {
		case name == c.Dispatcher:
		case name == review.First || slices.Contains(review.Again, name):
			aside = append(aside, name)
		default:
			seats = append(seats, name)
		}
	}

	cfg := sim.Config{Seed: seed, Steps: steps, Dir: dir, Crew: file, Dispatcher: c.Dispatcher, Seats: seats,
		Start: time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC), Faults: faults, Routes: len(c.Routes) > 0,
		Aside: aside, Repo: "app"}

	if r.profile != nil {
		// A what-if or a replay: the profile's work, no fault, for its days (a replay at the history's own times).
		cfg.Profile, cfg.Replay, cfg.Faults = r.profile, r.replay, []string{}
		if r.replay {
			cfg.Start = r.profile.From
		}

		cfg.Until = cfg.Start.Add(time.Duration(r.days * float64(24*time.Hour)))
	}

	if r.duration > 0 {
		cfg.Until = cfg.Start.Add(r.duration)
	}
	e := sim.New(cfg)
	d := &simDriver{parent: a.App, file: file, self: self, w: e.World(), peer: e.Peer(), rnd: rand.New(rand.NewPCG(seed, 0x7a6d))}

	res := e.Run(d)

	if !keep && res.Violation == nil {
		_ = os.RemoveAll(base)

		return res, "", nil
	}

	return res, base, nil
}

// simSelf makes the zmina the sim's roles run their hooks of: a stub of the run's own dir, so that where the sim is
// run from never decides whether their hooks are there.
func simSelf(base string) (string, error) {
	dir := filepath.Join(base, "bin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}

	self := filepath.Join(dir, "zmina")

	return self, os.WriteFile(self, []byte("#!/bin/sh\n"), 0o700)
}

// simRepo makes the git repository the crew's worktree tasks are of: one commit on main.
func simRepo(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("sim\n"), 0o600); err != nil {
		return err
	}

	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "README"}, {"commit", "-q", "-m", "sim"}} {
		if err := simGitRun(dir, args...); err != nil {
			return err
		}
	}

	return nil
}

// simGitRun runs git in dir under serviceTimeout, as any program zmina waits for.
func simGitRun(dir string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), host.ServiceTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.WaitDelay = host.ToolWaitDelay

	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("the sim's repository: git %s: %w: %s", args[0], err, out)
	}

	return nil
}

// simIsolate points the environment at the run's own dir and gives back what it was.
func simIsolate(base string) func() {
	was := map[string]*string{}

	for _, k := range Env {
		if v, ok := os.LookupEnv(k); ok {
			was[k] = &v
		} else {
			was[k] = nil
		}

		_ = os.Unsetenv(k)
	}

	_ = os.Setenv("HOME", base)
	_ = os.Setenv("XDG_CONFIG_HOME", filepath.Join(base, ".config"))
	_ = os.Setenv("CODEX_HOME", filepath.Join(base, ".codex"))

	for k, v := range simGit {
		_ = os.Setenv(k, v)
	}

	return func() {
		for k, v := range was {
			if v == nil {
				_ = os.Unsetenv(k)
			} else {
				_ = os.Setenv(k, *v)
			}
		}
	}
}

// simKeys are what a made-up machine runs of a crew file: of the file, the routing and the thresholds; of each role, its model
// of work. Never a program, a node, a plugin, a watch, a schedule or a directory.
var (
	simKeys     = []string{"dispatcher", "routes", "busy", "auto_review", "context_max", "context_action", "restart_at", "restart_idle", "restart_done"}
	simRoleKeys = []string{"context_max", "context_action", "restart_at", "restart_idle", "restart_done", "keep", "instances"}
)

// simRoles is the part of a crew file a made-up machine can run (simKeys), as YAML to follow the sim's own head. The file
// is read as crew.Load reads it, with no write beside it (no history, no notice), its warnings to warn; the keys are taken
// from what the YAML means, its anchors, aliases and merge keys resolved, a role declared with nothing an empty role. A
// Codex role is played as any seat and keeps its model family: its model, else gpt-5, so that a review rule still finds it
// of the other family.
func simRoles(path string, warn io.Writer) (string, error) {
	c, err := crew.Load(path)
	if err != nil {
		return "", err
	}

	for _, w := range c.Warnings {
		fmt.Fprintln(warn, "zmina: warning:", w)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}

	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}

	out := map[string]any{}

	for _, k := range simKeys {
		if v, ok := doc[k]; ok {
			out[k] = v
		}
	}

	if roles, ok := doc["roles"].(map[string]any); ok {
		made := map[string]any{}
		for name, v := range roles {
			role, _ := v.(map[string]any)
			made[name] = simRole(role)
		}

		out["roles"] = made
	}

	b, err := yaml.Marshal(out)

	return string(b), err
}

// simRole is a role with only simRoleKeys, booted by a line the sim's seats know.
func simRole(role map[string]any) map[string]any {
	r := map[string]any{"boot": "sim boot"}

	for _, k := range simRoleKeys {
		if v, ok := role[k]; ok {
			r[k] = v
		}
	}

	model, _ := role["model"].(string)
	if rt, _ := role["runtime"].(string); rt == "codex" && model == "" {
		model = "gpt-5"
	}

	if model != "" {
		r["model"] = model
	}

	return r
}

// simDriver runs zmina in this process against the made-up machine.
type simDriver struct {
	// parent is the sim command's run: its Root and Wire build and compose each simulated command's own.
	parent *cli.App
	file   string
	// self is the sim's own zmina executable (a stub of its run's dir): the hooks check looks for it, and a bare word
	// would be looked for in the cwd.
	self string
	w    *sim.World
	peer *sim.Peer
	rnd  *rand.Rand
}

// random is the shift's random words, from the run's seed.
func (d *simDriver) random(n int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz234567"

	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[d.rnd.IntN(len(alphabet))]
	}

	return string(b)
}

func (d *simDriver) app(out, errb io.Writer) *cli.App {
	run := &cli.App{Out: out, Err: errb, CrewFile: d.file, ShiftSeams: func(s *shift.Shift) {
		s.Tmux, s.Reg, s.Peer, s.CodexInbox, s.AntigravityInbox = d.w, d.w, d.peer, nil, nil
		s.Now, s.Pause, s.Random = d.w.Now, func(time.Duration) {}, d.random
		s.ProcArgs, s.Parent, s.HasTranscript, s.OtherCrews, s.PeerHeld, s.ReconcileMessages, s.Admitted = nil, nil, nil, nil, nil, nil, nil
		s.Woke, s.Path, s.Self, s.Node = d.w.Woke(), "/usr/bin:/bin", d.self, ""
		// The sim's crew file lies in a temp dir, in no clone: its seats start as a committed file's would.
		s.SourceOf = nil
	}}
	d.parent.Wire(run)

	return run
}

// Hook runs a role's session-start hook (zmina pending --brief) with what Claude Code gives it on its stdin.
func (d *simDriver) Hook(role, sid, source string) (string, error) {
	return d.run(role, `{"session_id":"`+sid+`","source":"`+source+`"}`, "pending", "--brief")
}

// Run runs a command as a role ("" the owner's hand). A command that panics is an error that says so.
func (d *simDriver) Run(role string, args ...string) (string, error) {
	return d.run(role, "", args...)
}

// run runs a command as a role with stdin as its standard input.
func (d *simDriver) run(role, stdin string, args ...string) (out string, err error) {
	if role == "" {
		_ = os.Unsetenv("ZMINA_ROLE")
	} else {
		_ = os.Setenv("ZMINA_ROLE", role)
	}

	defer func() { _ = os.Unsetenv("ZMINA_ROLE") }()

	var o, e bytes.Buffer

	defer func() {
		if r := recover(); r != nil {
			out, err = o.String(), fmt.Errorf("panic: %v", r)
		}
	}()

	root := d.parent.Root(d.app(&o, &e))
	root.SetArgs(append([]string{"--crew", d.file}, args...))
	root.SetIn(strings.NewReader(stdin))
	root.SetOut(&o)
	root.SetErr(&e)
	root.SilenceUsage = true

	err = root.Execute()
	if err != nil && e.Len() > 0 {
		err = fmt.Errorf("%w (%s)", err, strings.TrimSpace(e.String()))
	}

	return o.String(), err
}

// Beat is the ticker's beat as zmina tick runs it, with the machine's wake and the beat's marks; a mark that kills the
// ticker ends it there.
func (d *simDriver) Beat(mark func(phase, detail string)) (died bool, out []string, err error) {
	_ = os.Unsetenv("ZMINA_ROLE")

	a := d.app(io.Discard, io.Discard)
	a.Verb = "tick"

	// How full the plan is, as the ticker reads it: a seat's status line taps it into the crew's limits file, the beat reads that.
	now := d.w.Now()
	if line := d.w.Statusline(); line != nil {
		if c, err := a.LoadCrew(); err == nil {
			_, _ = limits.Tap(c.Layout().Limits(), line, now)
		}
	}

	snap := budget.LimitsSnapshot(a, now)

	locked := func(fn func(s *shift.Shift) error) error {
		return a.WithState(func(s *shift.Shift) error {
			s.Limits = snap
			inner := s.Mark
			s.Mark = func(phase, detail string) {
				mark(phase, detail)

				if inner != nil {
					inner(phase, detail)
				}
			}

			return fn(s)
		})
	}

	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok && errors.Is(e, sim.ErrDied) {
				died = true

				return
			}

			err = fmt.Errorf("panic: %v", r)
		}
	}()

	err = shift.RunTick(locked, func(runs []shift.WatchRun) []watch.Result { return make([]watch.Result, len(runs)) }, nil,
		func(lines []string) { out = append(out, lines...) })

	return died, out, err
}

// Diverged says where a replay's steps differ from the first run's ("" when they match step for step).
func Diverged(a, b sim.Result) string {
	for i := range min(len(a.Steps), len(b.Steps)) {
		x, y := a.Steps[i], b.Steps[i]
		if x.Hash != y.Hash || x.Kind != y.Kind || x.Detail != y.Detail {
			return fmt.Sprintf("step %d (%s %s / %s %s)", x.N, x.Kind, x.Detail, y.Kind, y.Detail)
		}
	}

	if len(a.Steps) != len(b.Steps) {
		return fmt.Sprintf("its length: %d steps against %d", len(a.Steps), len(b.Steps))
	}

	return ""
}

func simKept(dir string) string {
	if dir == "" {
		return ""
	}

	return " (files: " + dir + ")"
}

func simTrace(path string, res sim.Result) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}

	defer func() { _ = f.Close() }()

	enc := json.NewEncoder(f)

	for _, st := range res.Steps {
		if err := enc.Encode(struct {
			Seed uint64 `json:"seed"`
			sim.Step
		}{res.Seed, st}); err != nil {
			return err
		}
	}

	return nil
}

// Report prints a broken invariant: the seed, the step, what broke, the steps before it, and the command that replays it.
func Report(w io.Writer, res sim.Result, faults, crewFile string, last int) {
	v := res.Violation
	fmt.Fprintf(w, "seed %d: step %d: %s\n  %s\n", res.Seed, v.Step, v.Invariant, v.What)

	if len(v.InForce) > 0 {
		fmt.Fprintf(w, "  faults in force: %s\n", strings.Join(v.InForce, "; "))
	}

	replay := fmt.Sprintf("zmina sys sim run --seed %d --steps %d", res.Seed, v.Step)
	if faults != "" && faults != "all" {
		replay += " --faults " + faults
	}

	if crewFile != "" {
		replay += " --crew-file " + crewFile
	}

	fmt.Fprintf(w, "replay: %s\nthe steps before it:\n", replay)

	from := max(0, len(res.Steps)-last)
	for _, st := range res.Steps[from:] {
		fmt.Fprintf(w, "  %4d %s %-26s %-12s %s", st.N, st.At.Format("01-02 15:04:05"), st.Kind, st.Role, clipLine(st.Detail, 90))

		if st.Err != "" {
			fmt.Fprintf(w, " · error: %s", clipLine(st.Err, 120))
		}

		fmt.Fprintln(w)

		for _, t := range st.Typed {
			fmt.Fprintf(w, "         → %s: %s\n", t.Role, clipLine(t.Text, 110))
		}
	}
}

func clipLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}

	return s
}
