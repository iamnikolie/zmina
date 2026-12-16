package learning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/memory"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
)

// memorySeat replaces the Claude seat in tests.
var memorySeat func(namespace, model string) lesson.Seat

// memoryRunStale is how long a pass marked running is taken as going; one older is gone.
const memoryRunStale = time.Hour

// memorySeatTimeout is how long the model may take over one directory: a hundred and fifty memory files took it 25
// minutes. Under memoryRunStale, so a run still at work is never taken for one that died.
const memorySeatTimeout = 50 * time.Minute

// memoryRetry is how long a directory waits after a run that failed (no plan, or one zmina refused) before the ticker
// tries again: a day, not memory.every.
const memoryRetry = 24 * time.Hour

// memoryState is what the memory pass keeps of each memory directory: when it last ran on it, and since when one runs.
type memoryState struct {
	Dirs map[string]time.Time `json:"dirs,omitempty"`
	// Failed is when a run on a directory last failed, until one succeeds there.
	Failed  map[string]time.Time `json:"failed,omitempty"`
	Running time.Time            `json:"running,omitzero"`
}

// memoryRun is one run's record, beside its archive: runs/<id>/run.json.
type memoryRun struct {
	ID    string    `json:"id"`
	Dir   string    `json:"dir"`
	At    time.Time `json:"at"`
	Model string    `json:"model"`
	// Mode is how the model got the files: inline or read.
	Mode     string         `json:"mode,omitempty"`
	Cost     float64        `json:"cost"`
	Error    string         `json:"error,omitempty"`
	Summary  string         `json:"summary,omitempty"`
	Drops    []memory.Drop  `json:"drops,omitempty"`
	Result   *memory.Result `json:"result,omitempty"`
	Ask      string         `json:"ask,omitempty"`
	Reverted time.Time      `json:"reverted,omitzero"`
}

func memoryDir(c *crew.Crew) string { return filepath.Join(c.StateDir(), "memory") }

func memoryRunsDir(c *crew.Crew) string { return filepath.Join(memoryDir(c), "runs") }

func loadMemoryState(c *crew.Crew) memoryState {
	var st memoryState

	raw, err := os.ReadFile(filepath.Join(memoryDir(c), "state.json"))
	if err == nil {
		_ = json.Unmarshal(raw, &st)
	}

	if st.Dirs == nil {
		st.Dirs = map[string]time.Time{}
	}

	return st
}

func saveMemoryState(c *crew.Crew, st memoryState) error {
	return writeMemoryJSON(filepath.Join(memoryDir(c), "state.json"), st)
}

func writeMemoryJSON(path string, v any) error {
	if err := fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}

	return os.Rename(tmp, path)
}

// memoryDirs are the auto memory directories of the crew's Claude roles on this machine: the memory folder of the
// project of the crew's dir and of each Claude role's dir, where it holds an index.
func memoryDirs(c *crew.Crew) []string {
	reg := &registry.Registry{Namespace: c.Namespace}
	dirs := []string{c.Dir}

	for _, name := range c.Names() {
		if r := c.Roles[name]; r != nil && r.IsClaude() {
			dirs = append(dirs, r.Dir)
		}
	}

	var out []string

	for _, d := range dirs {
		m := filepath.Join(reg.ProjectDir(filepath.Clean(d)), "memory")
		if _, err := os.Stat(filepath.Join(m, memory.Index)); err == nil && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}

	slices.Sort(out)

	return out
}

// memoryDue are the directories the pass should tidy now: the index past the crew's memory.max and the last pass on
// the directory at least memory.every ago.
func memoryDue(c *crew.Crew, st memoryState, now time.Time) []string {
	var out []string

	for _, d := range memoryDirs(c) {
		if last, ok := st.Dirs[d]; ok && now.Sub(last) < c.Memory.Interval() {
			continue
		}

		if failed, ok := st.Failed[d]; ok && now.Sub(failed) < memoryRetry {
			continue
		}

		if s, err := memory.Read(d); err == nil && memory.Tokens(s.Index) > c.Memory.MaxTokens() {
			out = append(out, d)
		}
	}

	return out
}

// memoryBeat is the ticker's part: when a memory directory of the crew is due, it starts `zmina memory tidy
// --scheduled` in a process of its own, its output in memory/run.log. None while the Claude plan is held.
func (a *area) memoryBeat(now time.Time) {
	c, err := a.LoadCrew()
	if err != nil || !c.Memory.On() {
		return
	}

	st := loadMemoryState(c)
	if !st.Running.IsZero() && now.Sub(st.Running) < memoryRunStale {
		return
	}

	if len(memoryDue(c, st, now)) == 0 || budget.ClaudePlanHeld(a.App, now) {
		return
	}

	exe, err := os.Executable()
	if err != nil || fsx.MkdirAll(memoryDir(c), 0o700) != nil {
		return
	}

	logf, err := os.OpenFile(filepath.Join(memoryDir(c), "run.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}

	defer func() { _ = logf.Close() }()

	cmd := exec.Command(exe, "--crew", c.Path, "memory", "tidy", "--scheduled")
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err == nil {
		_ = cmd.Process.Release()
	}
}

func init() { commands.Add(cli.GroupSetup, build((*area).memoryCommand)) }

func (a *area) memoryCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "memory",
		Short: "zmina's memory pass: a model tidies the Claude auto memory of the crew's directories (MEMORY.md and its files)",
		Args:  cobra.NoArgs,
	}

	c.AddCommand(a.memoryTidyCommand(), a.memoryLsCommand(), a.memoryShowCommand(), a.memoryRevertCommand())

	return c
}

func (a *area) memoryTidyCommand() *cobra.Command {
	var (
		dir            string
		dry, scheduled bool
		mode           string
	)

	c := &cobra.Command{
		Use:   "tidy",
		Short: "Tidy the crew's memory now: every memory directory of its roles, or --dir one; --dry-run prints the plan",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if mode != "" && !crew.ValidMemoryMode(mode) {
				return fmt.Errorf("--mode %q: auto, inline or read", mode)
			}

			return a.memoryTidy(cmd.Context(), cmd.OutOrStdout(), dir, mode, dry, scheduled)
		},
	}

	c.Flags().StringVar(&dir, "dir", "", "only this memory directory (one zmina memory ls names)")
	c.Flags().BoolVar(&dry, "dry-run", false, "ask the model and print its plan; change nothing")
	c.Flags().StringVar(&mode, "mode", "", "inline (every file in the first request), read (the model reads them one by one) or auto; default the crew file's memory.mode")
	c.Flags().BoolVar(&scheduled, "scheduled", false, "started by the ticker")
	_ = c.Flags().MarkHidden("scheduled")

	return c
}

// memoryLock takes the memory pass's lock: one pass a crew at a time.
func memoryLock(c *crew.Crew) (func(), bool) {
	if err := fsx.MkdirAll(memoryDir(c), 0o700); err != nil {
		return nil, false
	}

	f, err := os.OpenFile(filepath.Join(memoryDir(c), "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}

	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		_ = f.Close()

		return nil, false
	}

	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, true
}

// memoryTidy runs the pass: on the directories due (scheduled), on every one of the crew's or the one named (by hand).
func (a *area) memoryTidy(ctx context.Context, out io.Writer, only, mode string, dry, scheduled bool) error {
	c, err := a.LoadCrew()
	if err != nil {
		return err
	}

	if scheduled && !c.Memory.On() {
		return nil
	}

	unlock, ok := memoryLock(c)
	if !ok {
		return quietRefusal(scheduled, "a memory pass is going already")
	}
	defer unlock()

	now := time.Now()
	st := loadMemoryState(c)

	var dirs []string

	switch {
	case only != "":
		dirs = []string{filepath.Clean(crew.ExpandHome(only))}
	case scheduled:
		dirs = memoryDue(c, st, now)
	default:
		dirs = memoryDirs(c)
	}

	if len(dirs) == 0 {
		return quietRefusal(scheduled, "no memory directory to tidy: zmina memory ls")
	}

	if !dry {
		st.Running = now
		if err := saveMemoryState(c, st); err != nil {
			return err
		}
	}

	var failed []string

	for _, d := range dirs {
		run, err := a.memoryOne(ctx, out, c, d, mode, dry)
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", cli.TildeHome(d), err))
		}

		switch {
		case dry || run.ID == "":
		case err != nil:
			if st.Failed == nil {
				st.Failed = map[string]time.Time{}
			}

			st.Failed[d] = run.At
		default:
			st.Dirs[d] = run.At
			delete(st.Failed, d)
		}
	}

	if !dry {
		st.Running = time.Time{}
		if err := saveMemoryState(c, st); err != nil {
			return err
		}
	}

	if len(failed) > 0 {
		return errors.New(strings.Join(failed, "; "))
	}

	return nil
}

// memoryOne tidies one directory: the snapshot, the model's plan, the check, and (not dry) the archive, the change, the
// record, the owner's todo item and the cost in the log. A run that asked the model is recorded even when it failed;
// the ticker tries a failed directory again a day later (memoryRetry).
func (a *area) memoryOne(ctx context.Context, out io.Writer, c *crew.Crew, dir, mode string, dry bool) (memoryRun, error) {
	before, err := memory.Read(dir)
	if err != nil {
		return memoryRun{}, err
	}

	if before.Index == "" {
		return memoryRun{}, fmt.Errorf("no %s there", memory.Index)
	}

	model := c.Memory.RunModel()
	seatFor := memorySeat
	if seatFor == nil {
		seatFor = func(ns, m string) lesson.Seat { return lesson.ClaudeSeatWithin(ns, m, memorySeatTimeout) }
	}

	now := time.Now().UTC()
	inline := memory.Inline(txt.IfEmpty(mode, c.Memory.RunMode()), before)
	run := memoryRun{ID: now.Format("20060102T150405Z"), Dir: dir, At: now, Model: model, Mode: memory.ModeName(inline)}

	var plan memory.Plan

	cost, err := lesson.Ask(ctx, seatFor(c.Namespace, model), dir, memory.Prompt(before, c.Memory.MaxTokens(), now, inline),
		memory.Schema, c.Memory.RunBudget(), &plan)
	run.Cost = cost

	if err == nil {
		err = memory.Check(before, plan)
	}

	if dry {
		if err != nil {
			return memoryRun{}, err
		}

		printMemoryPlan(out, before, plan, cost, run.Mode)

		return memoryRun{}, nil
	}

	archive := filepath.Join(memoryRunsDir(c), run.ID)

	if err != nil {
		run.Error = err.Error()
		a.logCrew(c, "memory-failed", fmt.Sprintf("$%.2f %s: %v", cost, cli.TildeHome(dir), err))
		_ = writeMemoryJSON(filepath.Join(archive, "run.json"), run)

		return run, err
	}

	res, err := memory.Apply(before, plan, archive)
	run.Summary, run.Drops, run.Result = strings.TrimSpace(plan.Summary), plan.Drop, &res

	if err != nil {
		run.Error = err.Error()
		a.logCrew(c, "memory-failed", fmt.Sprintf("$%.2f %s: %v; zmina memory revert %s", cost, cli.TildeHome(dir), err, run.ID))
		_ = writeMemoryJSON(filepath.Join(archive, "run.json"), run)

		return run, err
	}

	title := fmt.Sprintf("memory tidied: %d → %d files, index %s → %s tokens", res.FilesBefore, res.FilesAfter,
		shift.Tokens(res.IndexBefore), shift.Tokens(res.IndexAfter))
	run.Ask = a.memoryAsk(c, title, fmt.Sprintf("%s (%s). %s zmina memory show %s lists what went and why; "+
		"zmina memory revert %s puts it all back. Nothing to answer.", cli.TildeHome(dir), shortModel(model),
		oneLineText(run.Summary), run.ID, run.ID))

	a.logCrew(c, "memory-tidied", fmt.Sprintf("$%.2f %s: %s (%s)", cost, cli.TildeHome(dir), title, run.ID))

	if err := writeMemoryJSON(filepath.Join(archive, "run.json"), run); err != nil {
		return run, err
	}

	fmt.Fprintf(out, "%s: %s (%s)\n", cli.TildeHome(dir), title, run.ID)

	return run, nil
}

// memoryAsk puts the run's look on the owner's todo; its id, or empty when it could not be written.
func (a *area) memoryAsk(c *crew.Crew, title, text string) string {
	var id string

	_ = a.WithState(func(s *shift.Shift) error {
		added, err := cli.AskStore(s.Crew).Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Title: title, Text: text,
			Role: "zmina", By: "memory"}, s.Now())
		if err != nil {
			return err
		}

		id = added.ID
		s.Log("zmina", "asked", "", added.ID+" "+string(added.Kind)+": "+title)

		return nil
	})

	return id
}

func printMemoryPlan(out io.Writer, before memory.Snapshot, p memory.Plan, cost float64, mode string) {
	fmt.Fprintf(out, "%s (dry run, %s, $%.2f): index %s → about %s tokens, %d files, %d written, %d dropped\n",
		cli.TildeHome(before.Dir), mode, cost, shift.Tokens(memory.Tokens(before.Index)), shift.Tokens(memory.Tokens(p.Index)),
		len(before.Files), len(p.Write), len(p.Drop))
	fmt.Fprintln(out, strings.TrimSpace(p.Summary))

	for _, d := range p.Drop {
		fmt.Fprintf(out, "  drop %s: %s\n", d.File, oneLineText(d.Why))
	}

	for _, w := range p.Write {
		fmt.Fprintf(out, "  write %s (%s)\n", w.File, shift.Tokens(memory.Tokens(w.Text)))
	}
}

func oneLineText(s string) string { return strings.Join(strings.Fields(s), " ") }

func shortModel(m string) string { return strings.TrimPrefix(m, "claude-") }

// memoryRuns are the crew's recorded runs, newest first.
func memoryRuns(c *crew.Crew) []memoryRun {
	entries, _ := os.ReadDir(memoryRunsDir(c))

	var out []memoryRun

	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(memoryRunsDir(c), e.Name(), "run.json"))
		if err != nil {
			continue
		}

		var r memoryRun
		if json.Unmarshal(raw, &r) == nil {
			out = append(out, r)
		}
	}

	slices.SortFunc(out, func(a, b memoryRun) int { return b.At.Compare(a.At) })

	return out
}

func (a *area) memoryLsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "The crew's memory directories with their index size, and the runs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			st := loadMemoryState(c)

			state := "on"
			if !c.Memory.On() {
				state = "off"
			}

			fmt.Fprintf(out, "memory pass %s: every %s, over %s tokens, %s, $%.2f a run\n", state,
				c.Memory.Interval(), shift.Tokens(c.Memory.MaxTokens()), c.Memory.RunModel(), c.Memory.RunBudget())

			for _, d := range memoryDirs(c) {
				s, err := memory.Read(d)
				if err != nil {
					fmt.Fprintf(out, "  %s: %v\n", cli.TildeHome(d), err)

					continue
				}

				last := "never tidied"
				if t, ok := st.Dirs[d]; ok {
					last = "tidied " + t.Local().Format("2006-01-02 15:04")
				}

				if t, ok := st.Failed[d]; ok {
					last += ", failed " + t.Local().Format("2006-01-02 15:04") + ", tried again a day after"
				}

				fmt.Fprintf(out, "  %s: index %s tokens, %d files, %s\n", cli.TildeHome(d), shift.Tokens(memory.Tokens(s.Index)),
					len(s.Files), last)
			}

			for _, r := range memoryRuns(c) {
				fmt.Fprintln(out, memoryRunLine(r))
			}

			return nil
		},
	}
}

func memoryRunLine(r memoryRun) string {
	what := r.Error
	if r.Result != nil && r.Error == "" {
		what = fmt.Sprintf("%d → %d files, index %s → %s", r.Result.FilesBefore, r.Result.FilesAfter,
			shift.Tokens(r.Result.IndexBefore), shift.Tokens(r.Result.IndexAfter))
	}

	if !r.Reverted.IsZero() {
		what += ", reverted"
	}

	return fmt.Sprintf("%s  %s  $%.2f  %s", r.ID, cli.TildeHome(r.Dir), r.Cost, what)
}

func (a *area) memoryRun(c *crew.Crew, id string) (memoryRun, error) {
	for _, r := range memoryRuns(c) {
		if r.ID == id {
			return r, nil
		}
	}

	return memoryRun{}, fmt.Errorf("no memory run %s: zmina memory ls", id)
}

func (a *area) memoryShowCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "show <run>",
		Short: "One run: what it did, each file it dropped and why",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			r, err := a.memoryRun(c, args[0])
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			fmt.Fprintln(out, memoryRunLine(r))

			if r.Summary != "" {
				fmt.Fprintln(out, r.Summary)
			}

			if r.Result != nil {
				if len(r.Result.Written) > 0 {
					fmt.Fprintf(out, "written: %s\n", strings.Join(r.Result.Written, ", "))
				}

				if len(r.Result.Kept) > 0 {
					fmt.Fprintf(out, "left as they were (changed while the model worked): %s\n", strings.Join(r.Result.Kept, ", "))
				}
			}

			for _, d := range r.Drops {
				fmt.Fprintf(out, "dropped %s: %s\n", d.File, oneLineText(d.Why))
			}

			fmt.Fprintf(out, "archive: %s\n", cli.TildeHome(filepath.Join(memoryRunsDir(c), r.ID, memory.Before)))

			return nil
		},
	}
}

func (a *area) memoryRevertCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "revert <run>",
		Short: "Put a memory directory back as it was before a run (what is there now is archived first)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			unlock, ok := memoryLock(c)
			if !ok {
				return errors.New("a memory pass is going: revert once it is over")
			}
			defer unlock()

			r, err := a.memoryRun(c, args[0])
			if err != nil {
				return err
			}

			if err := memory.Revert(r.Dir, filepath.Join(memoryRunsDir(c), r.ID)); err != nil {
				return err
			}

			r.Reverted = time.Now().UTC()
			if err := writeMemoryJSON(filepath.Join(memoryRunsDir(c), r.ID, "run.json"), r); err != nil {
				return err
			}

			a.logCrew(c, "memory-reverted", fmt.Sprintf("%s: %s", cli.TildeHome(r.Dir), r.ID))
			fmt.Fprintf(cmd.OutOrStdout(), "%s: back as it was before %s\n", cli.TildeHome(r.Dir), r.ID)

			return nil
		},
	}
}
