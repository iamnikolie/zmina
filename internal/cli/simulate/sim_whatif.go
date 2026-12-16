package simulate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/host"
	"github.com/iamnikolie/zmina/internal/sim"
	"github.com/iamnikolie/zmina/internal/txt"
)

// simJob is one profile run, as a child process gets it on its stdin.
type simJob struct {
	Base    string       `json:"base"`
	Seed    uint64       `json:"seed"`
	Roles   string       `json:"roles"`
	Days    float64      `json:"days"`
	Replay  bool         `json:"replay,omitempty"`
	Profile *sim.Profile `json:"profile"`
}

// simJobCommand runs one profile run and prints its metrics as JSON: what sim whatif and sim replay run in a process
// each (the commands a run plays share the process's environment, so two runs never share a process).
func (a *area) simJobCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "_job",
		Short:  "Run one what-if or replay run read from stdin and print its metrics (sim whatif runs it)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var j simJob
			if err := json.NewDecoder(cmd.InOrStdin()).Decode(&j); err != nil {
				return err
			}

			m, err := a.runSimJob(j)
			if err != nil {
				return err
			}

			return json.NewEncoder(a.Out).Encode(m)
		},
	}
}

func (a *area) runSimJob(j simJob) (*sim.Metrics, error) {
	res, _, err := a.runSimWith(simRun{base: j.Base, seed: j.Seed, roles: j.Roles, profile: j.Profile, replay: j.Replay, days: j.Days})
	if err != nil {
		return nil, err
	}

	_ = os.RemoveAll(j.Base)

	return res.Metrics, nil
}

// simJobTimeout is how long one child run of sim whatif may take before it is killed: far over a run's minutes, so only
// a run that never ends hits it.
const simJobTimeout = time.Hour

// runSimJobs runs the jobs, parallel ones in child processes of this zmina; one at a time in this process when parallel
// is 1 (or this is a test binary, which is no zmina).
func (a *area) runSimJobs(jobs []simJob, parallel int) ([]*sim.Metrics, error) {
	out := make([]*sim.Metrics, len(jobs))

	exe, err := os.Executable()
	if parallel <= 1 || err != nil || strings.HasSuffix(exe, ".test") {
		for i, j := range jobs {
			if out[i], err = a.runSimJob(j); err != nil {
				return nil, err
			}
		}

		return out, nil
	}

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
		sem  = make(chan struct{}, parallel)
	)

	for i, j := range jobs {
		wg.Add(1)

		go func() {
			defer wg.Done()

			sem <- struct{}{}
			defer func() { <-sem }()

			in, _ := json.Marshal(j)

			ctx, cancel := context.WithTimeout(context.Background(), simJobTimeout)
			defer cancel()

			c := exec.CommandContext(ctx, exe, "sim", "_job")
			c.WaitDelay = host.ToolWaitDelay
			c.Stdin = bytes.NewReader(in)

			var stderr bytes.Buffer
			c.Stderr = &stderr

			raw, err := c.Output()
			if err == nil {
				var m sim.Metrics
				if err = json.Unmarshal(raw, &m); err == nil {
					out[i] = &m

					return
				}
			}

			mu.Lock()
			errs = append(errs, fmt.Errorf("run %d: %w: %s", j.Seed, err, strings.TrimSpace(stderr.String())))
			mu.Unlock()
		}()
	}

	wg.Wait()

	if len(errs) > 0 {
		return nil, errs[0]
	}

	return out, nil
}

func (a *area) simWhatifCommand() *cobra.Command {
	var (
		crewFile, vs, profileFile, since string
		days                             float64
		runs, parallel                   int
		seed                             uint64
		asJSON                           bool
	)

	c := &cobra.Command{
		Use:   "whatif",
		Short: "Run a crew file (and a second, --vs) against this crew's history: tasks done, waits, restarts, tokens, plan",
		Long: `Runs the shift on a made-up machine whose seats work as this crew's history says (zmina sim profile): the
same rate and kind of work, turns of the same length and size, conversations that grow as they grew, reviews that
reject as often, the owner answering as fast, the plan spent per dollar as its last reading says. No model runs and
no fault is made. Each run is a seed; the runs go in parallel, a process each. It prints, for each crew file, the mean
and spread over the runs.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := a.simLoadProfile(profileFile, since)
			if err != nil {
				return err
			}

			if len(p.Arrivals) == 0 {
				return fmt.Errorf("the history from %s holds no task: nothing to run", p.From.Format(time.DateOnly))
			}

			files := []string{crewFile}
			if files[0] == "" {
				files[0] = a.CrewPath()
			}

			if vs != "" {
				files = append(files, vs)
			}

			res, err := a.simCompare(files, p, seed, runs, days, false, parallel, a.Err)
			if err != nil {
				return err
			}

			if asJSON {
				return json.NewEncoder(a.Out).Encode(res)
			}

			fmt.Fprintf(a.Out, "what-if: %d runs of %g days, history %s – %s (%d tasks)\n", runs, days,
				p.From.Format(time.DateOnly), p.To.Format(time.DateOnly), len(p.Arrivals))
			printSimCompare(a.Out, res, days)

			return nil
		},
	}

	c.Flags().StringVar(&crewFile, "crew-file", "", "the crew file to run (default: this crew's)")
	c.Flags().StringVar(&vs, "vs", "", "a second crew file, run against the same work")
	c.Flags().StringVar(&profileFile, "profile", "", "a profile saved with zmina sim profile --json (default: read the history)")
	c.Flags().StringVar(&since, "since", "14d", "how far back the history goes, without --profile")
	c.Flags().Float64Var(&days, "days", 7, "how long each run is, in days")
	c.Flags().IntVar(&runs, "runs", 10, "runs for each crew file, a seed each")
	c.Flags().Uint64Var(&seed, "seed", 1, "the first run's seed")
	c.Flags().IntVar(&parallel, "parallel", max(1, runtime.NumCPU()/2), "runs at once, a process each")
	c.Flags().BoolVar(&asJSON, "json", false, "every run's metrics as JSON")

	return c
}

// simLoadProfile is a saved profile, or this crew's history since.
func (a *area) simLoadProfile(file, since string) (*sim.Profile, error) {
	if file != "" {
		raw, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}

		var p sim.Profile
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}

		return &p, nil
	}

	d, err := txt.ParseAge(since)
	if err != nil {
		return nil, err
	}

	return a.simProfile(time.Now().Add(-d), time.Now())
}

// simSide is one crew file's runs.
type simSide struct {
	File string         `json:"file"`
	Runs []*sim.Metrics `json:"runs"`
}

// simCompare runs each crew file runs times, the same seeds for each, so that the files meet the same work.
func (a *area) simCompare(files []string, p *sim.Profile, seed uint64, runs int, days float64, replay bool, parallel int, warn io.Writer) ([]simSide, error) {
	var jobs []simJob

	for i, f := range files {
		roles, err := simRoles(f, warn)
		if err != nil {
			return nil, err
		}

		for k := range runs {
			s := seed + uint64(k)
			jobs = append(jobs, simJob{Base: filepath.Join(os.TempDir(), "zmina-sim", fmt.Sprintf("whatif-%d-%d", i, s)), Seed: s,
				Roles: roles, Days: days, Replay: replay, Profile: p})
		}
	}

	got, err := a.runSimJobs(jobs, parallel)
	if err != nil {
		return nil, err
	}

	out := make([]simSide, len(files))
	for i, f := range files {
		out[i] = simSide{File: f, Runs: got[i*runs : (i+1)*runs]}
	}

	return out, nil
}

// printSimCompare prints a row a measure, a column a crew file: the mean over its runs, ± their spread.
func printSimCompare(out io.Writer, sides []simSide, days float64) {
	head := []string{""}
	for _, s := range sides {
		head = append(head, filepath.Base(s.File))
	}

	rows := [][]string{head}
	row := func(name string, f func(m *sim.Metrics) float64, unit func(float64) string) {
		r := []string{name}
		for _, s := range sides {
			r = append(r, spread(s.Runs, f, unit))
		}

		rows = append(rows, r)
	}

	n := func(v float64) string { return fmt.Sprintf("%.0f", v) }
	mins := func(v float64) string { return (time.Duration(v) * time.Minute).Round(time.Minute).String() }
	q := func(d sim.Dist, i int) float64 {
		if len(d) <= i {
			return 0
		}

		return d[i]
	}

	row("tasks arrived", func(m *sim.Metrics) float64 { return float64(m.Arrived) }, n)
	row("tasks done", func(m *sim.Metrics) float64 { return float64(m.Done) }, n)
	row("to accept, p50", func(m *sim.Metrics) float64 { return q(m.AcceptWait, 10) }, mins)
	row("to accept, p90", func(m *sim.Metrics) float64 { return q(m.AcceptWait, 18) }, mins)
	row("to done, p50", func(m *sim.Metrics) float64 { return q(m.DoneWait, 10) }, mins)
	row("to done, p90", func(m *sim.Metrics) float64 { return q(m.DoneWait, 18) }, mins)

	var roles []string

	for _, s := range sides {
		for _, m := range s.Runs {
			for r := range m.BusyHours {
				if !slices.Contains(roles, r) {
					roles = append(roles, r)
				}
			}
		}
	}

	slices.Sort(roles)

	for _, r := range roles {
		row("busy hours, "+r, func(m *sim.Metrics) float64 { return m.BusyHours[r] }, n)
	}

	row("replies", func(m *sim.Metrics) float64 { return float64(m.Replies) }, n)
	row("tokens read again", func(m *sim.Metrics) float64 { return m.Reread }, func(v float64) string { return fmt.Sprintf("%.0fM", v) })
	row("dollars (API)", func(m *sim.Metrics) float64 { return m.Dollars }, func(v float64) string { return fmt.Sprintf("$%.0f", v) })
	row("compactions", func(m *sim.Metrics) float64 { return float64(m.Compactions) }, n)
	row("restarts", func(m *sim.Metrics) float64 { return float64(m.Restarts) }, n)
	row("plan holds", func(m *sim.Metrics) float64 { return float64(m.Holds) }, n)
	row("hours held", func(m *sim.Metrics) float64 { return m.HeldHours }, func(v float64) string { return fmt.Sprintf("%.1f", v) })
	row(fmt.Sprintf("7d window at end (pace %.0f%%)", 100*days/7), func(m *sim.Metrics) float64 { return m.Week },
		func(v float64) string { return fmt.Sprintf("%.0f%%", v) })

	widths := make([]int, len(head))
	for _, r := range rows {
		for i, c := range r {
			widths[i] = max(widths[i], len([]rune(c)))
		}
	}

	for _, r := range rows {
		for i, c := range r {
			fmt.Fprintf(out, "%-*s  ", widths[i], c)
		}

		fmt.Fprintln(out)
	}
}

// spread is the mean of a measure over runs, with ± the standard deviation when there is one.
func spread(runs []*sim.Metrics, f func(*sim.Metrics) float64, unit func(float64) string) string {
	if len(runs) == 0 {
		return "-"
	}

	sum, sq := 0.0, 0.0
	for _, m := range runs {
		v := f(m)
		sum, sq = sum+v, sq+v*v
	}

	mean := sum / float64(len(runs))
	sd := math.Sqrt(max(0, sq/float64(len(runs))-mean*mean))

	if len(runs) == 1 || unit(sd) == unit(0) {
		return unit(mean)
	}

	return unit(mean) + " ±" + unit(sd)
}
