package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/kit"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// probeModel is the model a kit probe's one turn runs on: the cheapest, as the turn only proves the session started.
const probeModel = "haiku"

// probePrompt is the probe's one turn.
const probePrompt = "Reply with the single word OK."

// probeWaitDelay is how long after the deadline the probe waits for the output pipes a child of claude still holds.
var probeWaitDelay = 2 * time.Second

// kitProbeRow is one role's line of zmina kit probe, and its JSON.
type kitProbeRow struct {
	Role    string `json:"role"`
	Release string `json:"release,omitempty"`
	// Probed says the probe ran to a verdict, recorded; else Skipped or Error says why not.
	Probed  bool       `json:"probed"`
	Probe   *kit.Probe `json:"probe,omitempty"`
	Skipped string     `json:"skipped,omitempty"`
	Error   string     `json:"error,omitempty"`
}

func (a *app) kitProbeCommand() *cobra.Command {
	var (
		asJSON  bool
		timeout time.Duration
	)

	c := &cobra.Command{
		Use: "probe [role]",
		Short: "Start one print-mode turn of Claude Code on a role's kit (every Claude kit role here without one) and check " +
			"it lists the kit, the built-ins and nothing of the namespace; record it for this release under kits/",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.loadCrew()
			if err != nil {
				return err
			}

			roles, err := probeRoles(c, args)
			if err != nil {
				return err
			}

			bin, err := lookIn(shift.RolePath(os.Getenv("PATH")), c.Claude)
			if err != nil {
				return fmt.Errorf("%s is not on the roles' PATH (set claude: in the crew file)", c.Claude)
			}

			text, verr := runVersion(bin)

			v, ok := releaseOf(text)
			if !ok {
				return fmt.Errorf("could not read the Claude Code release (%s --version: %q, %v): a probe is recorded by it",
					bin, text, verr)
			}

			release := fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2])

			ns, err := kit.ReadNamespace(c.Namespace)
			if err != nil {
				return fmt.Errorf("namespace %s: %w", c.Namespace, err)
			}

			var rows []kitProbeRow

			for _, r := range roles {
				row := kitProbeRow{Role: r.Name, Release: release}
				if why := unprobable(c, r); why != "" {
					row.Skipped = why
					rows = append(rows, row)

					continue
				}

				p, ran, err := probeKit(cmd.Context(), c, r, bin, ns, timeout)
				if err != nil {
					row.Error = err.Error()
					rows = append(rows, row)

					continue
				}

				// A record is of the release doctor reads with --version: a session that says it ran another proves nothing for it.
				if ran != "" && ran != release {
					row.Error = fmt.Sprintf("the session ran Claude Code %s, %s --version says %s: not recorded", ran, bin, release)
					rows = append(rows, row)

					continue
				}

				row.Probed, row.Probe = true, p
				if err := recordProbe(c, row.Release, r.Name, *p); err != nil {
					row.Probed, row.Error = false, "the probe ran but could not be recorded: "+err.Error()
				}

				rows = append(rows, row)
			}

			if asJSON {
				if err := a.printJSON(rows); err != nil {
					return err
				}
			} else {
				writeProbes(a, c, rows)
			}

			probed := false
			for _, row := range rows {
				probed = probed || row.Probed
			}

			if !probed {
				return &exitError{code: 1, msg: "zmina kit probe: nothing was probed; " + probeVerdict(rows)}
			}

			for _, row := range rows {
				if row.Error != "" || (row.Probed && !row.Probe.OK) || (len(args) > 0 && row.Skipped != "") {
					return &exitError{code: 1, msg: "zmina kit probe: " + probeVerdict(rows)}
				}
			}

			return nil
		},
	}

	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	c.Flags().DurationVar(&timeout, "timeout", 3*time.Minute, "how long the one turn may take")

	return c
}

// probeRoles are the roles a probe is asked of: the one named (an instance names its role), else every role with a kit,
// those placed on another node among them so the probe says why it does not probe them (unprobable); nothing to probe
// when no role's kit is resolved here.
func probeRoles(c *crew.Crew, args []string) ([]*crew.Role, error) {
	if len(args) == 1 {
		base, _, _ := strings.Cut(args[0], "#")

		r, err := c.Role(base)
		if err != nil {
			return nil, err
		}

		return []*crew.Role{r}, nil
	}

	var (
		roles     []*crew.Role
		elsewhere []string
	)

	for _, n := range c.Names() {
		r := c.Roles[n]
		if !r.HasKit() {
			continue
		}

		roles = append(roles, r)

		if !c.KitHere(r) {
			elsewhere = append(elsewhere, n+" is placed on "+c.WhereIs(r))
		}
	}

	if len(elsewhere) == len(roles) {
		if len(elsewhere) > 0 {
			return nil, fmt.Errorf("no role here has a kit: nothing to probe (%s: its kit is probed there)",
				strings.Join(elsewhere, "; "))
		}

		return nil, errors.New("no role here has a kit: nothing to probe")
	}

	return roles, nil
}

// unprobable says why a role's kit cannot be probed here, empty when it can.
func unprobable(c *crew.Crew, r *crew.Role) string {
	switch {
	case !r.HasKit():
		return "it has no kit"
	case !c.KitHere(r):
		return "it is placed on " + c.WhereIs(r) + ": its kit is probed there"
	case r.IsCodex():
		return "a Codex role: the probe runs Claude Code only"
	case r.IsAntigravity():
		return "an Antigravity role: the probe runs Claude Code only"
	case r.KitErr() != nil:
		return r.KitErr().Error()
	}

	return ""
}

// probeKit builds the role's kit in a temp dir of its own (never the role's kit dir, which a running role reads) and
// runs one print-mode turn of claude on it there, on the crew's namespace and the cheapest model, keeping no session,
// with the kit's settings and no hooks run (a probe is no start of the role's). A first run in an empty config dir of
// its own, with no login, is the baseline: what the release lists itself. It returns the probe and the release that
// ran; an error says it came to no verdict.
func probeKit(ctx context.Context, c *crew.Crew, r *crew.Role, bin string, ns kit.Held, timeout time.Duration) (*kit.Probe, string, error) {
	tmp, err := os.MkdirTemp("", "zmina-kit-probe-")
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	// The path a session reports its plugin dir by is the one it was given: give it the real one.
	if real, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = real
	}

	dir, work, empty := filepath.Join(tmp, "kit"), filepath.Join(tmp, "work"), filepath.Join(tmp, "config")

	k := r.ResolvedKit()
	if err := kit.Build(dir, k); err != nil {
		return nil, "", fmt.Errorf("its kit could not be built: %w", err)
	}

	for _, d := range []string{work, empty} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return nil, "", err
		}
	}

	settings, _, _, err := k.Settings()
	if err != nil {
		return nil, "", err
	}

	// Build checked the files before; the rule is held to this read too, the one the probe passes on.
	if refused := kit.RefusedSettings(settings); len(refused) > 0 {
		return nil, "", fmt.Errorf("its kit settings set %s, which the kit rule refuses", strings.Join(refused, ", "))
	}

	if settings == nil {
		settings = map[string]any{}
	}

	settings["disableAllHooks"] = true

	raw, err := json.Marshal(settings)
	if err != nil {
		return nil, "", err
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	env := append(tmux.CleanEnv(os.Environ(), c.DropEnv), "PATH="+shift.RolePath(os.Getenv("PATH")))
	env = append(env, r.Env()...)
	head := []string{"-p", probePrompt, "--output-format", "stream-json", "--verbose", "--model", probeModel,
		"--no-session-persistence"}

	// The baseline: the same flags without the kit, in a config dir that holds nothing, so no login either. Its turn
	// fails; its init message is what is wanted.
	base := runProbe(ctx, bin, work, slices.Concat(env, []string{"CLAUDE_CONFIG_DIR=" + empty}),
		append(slices.Clone(head), "--setting-sources", "project,local", "--strict-mcp-config", "--settings", `{"disableAllHooks":true}`))

	var baseline *kit.Seen

	if bi, _, err := kit.ReadStream(base.out); err == nil && ctx.Err() == nil {
		baseline = &kit.Seen{Skills: bi.Skills, Agents: bi.Agents}

		for _, s := range bi.SlashCommands {
			if !slices.Contains(bi.Skills, s) {
				baseline.Commands = append(baseline.Commands, s)
			}
		}
	}

	run := runProbe(ctx, bin, work, slices.Concat(env, []string{"CLAUDE_CONFIG_DIR=" + c.Namespace}),
		append(append(slices.Clone(head), k.Flags(dir)...), "--settings", string(raw)))

	// No session is kept, but Claude Code still makes the folder of the temp dir's project, with an empty memory/, in
	// the namespace: the probe's own litter, taken away while it holds no file.
	dropEmptyTree(filepath.Join(c.Namespace, "projects", projectSlug(work)))

	if ctx.Err() != nil {
		return nil, "", fmt.Errorf("claude gave no answer in %s", timeout)
	}

	got, turn, err := kit.ReadStream(run.out)
	if err != nil {
		return nil, "", fmt.Errorf("claude -p: %w%s", err, tail(run.err, run.stderr))
	}

	problems, builtins := kit.Compare(got, kit.ExpectOf(k, dir, ns, baseline))
	p := &kit.Probe{At: time.Now().UTC(), OK: len(problems) == 0, Problems: problems, Builtins: builtins,
		Baseline: baseline != nil}

	for _, e := range k.Of(kit.Skills) {
		p.Kit.Skills = append(p.Kit.Skills, e.Name)
	}

	for _, e := range k.Of(kit.Agents) {
		p.Kit.Agents = append(p.Kit.Agents, e.Name)
	}

	// What the session listed is the verdict; a turn that failed after it proves no role can work on it, so a pass
	// is not recorded then.
	if p.OK && (!turn.Seen || turn.IsError) {
		why := "no result"
		if turn.Seen {
			why = strings.TrimSpace(turn.Subtype + " " + turn.Result)
		}

		return nil, "", fmt.Errorf("the session listed what it must, but its turn failed (%s)%s", why, tail(run.err, run.stderr))
	}

	return p, got.Version, nil
}

// probeRun is what one claude run of a probe printed and how it ended.
type probeRun struct {
	out    []byte
	stderr string
	err    error
}

// runProbe runs claude with argv in dir and env until it ends or ctx does; what it left running goes with it.
func runProbe(ctx context.Context, bin, dir string, env, argv []string) probeRun {
	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = probeWaitDelay

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // what claude left running
	}

	return probeRun{out: out, stderr: stderr.String(), err: err}
}

// tail is what claude said on its way out, for an error: its exit and the last line of its stderr.
func tail(err error, stderr string) string {
	var parts []string

	if err != nil {
		parts = append(parts, err.Error())
	}

	if lines := strings.Split(strings.TrimSpace(stderr), "\n"); lines[len(lines)-1] != "" {
		parts = append(parts, lines[len(lines)-1])
	}

	if len(parts) == 0 {
		return ""
	}

	return " (" + strings.Join(parts, ": ") + ")"
}

// recordProbe puts the role's probe into the release's record, beside the other roles', under the record's lock.
func recordProbe(c *crew.Crew, release, role string, p kit.Probe) error {
	return kit.UpdateRecord(c.Layout().KitProbe("claude", release), "claude", release, role, p)
}

func writeProbes(a *app, c *crew.Crew, rows []kitProbeRow) {
	for _, row := range rows {
		switch {
		case row.Skipped != "":
			fmt.Fprintf(a.out, "%s · not probed: %s\n", row.Role, row.Skipped)
		case row.Error != "":
			fmt.Fprintf(a.out, "%s · Claude Code %s · no verdict: %s\n", row.Role, row.Release, row.Error)
		case row.Probe.OK:
			fmt.Fprintf(a.out, "%s · Claude Code %s · passed: %s, %d built-in skill(s) and %d subagent(s), nothing of the namespace\n",
				row.Role, row.Release, kitOf(row.Probe.Kit), len(row.Probe.Builtins.Skills), len(row.Probe.Builtins.Agents))

			if sh := row.Probe.Builtins.Shadowed; len(sh) > 0 {
				fmt.Fprintf(a.out, "  built-in, though the namespace holds one of the name too: %s\n", strings.Join(sh, ", "))
			}
		default:
			fmt.Fprintf(a.out, "%s · Claude Code %s · failed:\n", row.Role, row.Release)

			for _, p := range row.Probe.Problems {
				fmt.Fprintf(a.out, "  %s\n", p)
			}
		}

		if row.Probed {
			fmt.Fprintf(a.out, "  recorded in %s\n", c.Layout().KitProbe("claude", row.Release))
		}
	}
}

// kitOf names what a kit gave a session.
func kitOf(s kit.Seen) string {
	if len(s.Skills)+len(s.Agents) == 0 {
		return "an empty kit"
	}

	var parts []string

	if len(s.Skills) > 0 {
		parts = append(parts, "kit skills "+strings.Join(s.Skills, ", "))
	}

	if len(s.Agents) > 0 {
		parts = append(parts, "subagents "+strings.Join(s.Agents, ", "))
	}

	return strings.Join(parts, "; ")
}

// probeVerdict is the exit message: how many failed, came to no verdict or could not be probed.
func probeVerdict(rows []kitProbeRow) string {
	var failed, noVerdict, skipped []string

	for _, row := range rows {
		switch {
		case row.Error != "":
			noVerdict = append(noVerdict, row.Role)
		case row.Skipped != "":
			skipped = append(skipped, row.Role)
		case !row.Probe.OK:
			failed = append(failed, row.Role)
		}
	}

	var parts []string

	if len(failed) > 0 {
		parts = append(parts, "failed: "+strings.Join(failed, ", "))
	}

	if len(noVerdict) > 0 {
		parts = append(parts, "no verdict: "+strings.Join(noVerdict, ", "))
	}

	if len(skipped) > 0 {
		parts = append(parts, "not probed: "+strings.Join(skipped, ", "))
	}

	return strings.Join(parts, "; ")
}

// projectSlug is the name Claude Code gives the folder of a project under <namespace>/projects: its path with every
// character but a letter or a digit turned into '-'.
func projectSlug(dir string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}

		return '-'
	}, dir)
}

// dropEmptyTree removes dir when it holds folders only, none with a file in it; otherwise it leaves it as it is.
func dropEmptyTree(dir string) {
	empty := true

	err := filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			empty = false

			return filepath.SkipAll
		}

		return nil
	})
	if err == nil && empty {
		_ = os.RemoveAll(dir)
	}
}
