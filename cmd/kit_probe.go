package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// probeRoles are the roles a probe is asked of: the one named (an instance names its role), else every role whose kit
// this node resolves.
func probeRoles(c *crew.Crew, args []string) ([]*crew.Role, error) {
	if len(args) == 1 {
		base, _, _ := strings.Cut(args[0], "#")

		r, err := c.Role(base)
		if err != nil {
			return nil, err
		}

		return []*crew.Role{r}, nil
	}

	var roles []*crew.Role

	for _, n := range c.Names() {
		if r := c.Roles[n]; c.KitHere(r) {
			roles = append(roles, r)
		}
	}

	if len(roles) == 0 {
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
		return "a Codex role: its kit is not applied yet"
	case r.KitErr() != nil:
		return r.KitErr().Error()
	}

	if kinds := r.ResolvedKit().Unbuilt(); len(kinds) > 0 {
		return "its kit names " + strings.Join(kinds, ", ") + ", which this zmina does not apply yet"
	}

	return ""
}

// probeKit builds the role's kit in a temp dir of its own (never the role's kit dir, which a running role reads) and
// runs one print-mode turn of claude on it there, on the crew's namespace and the cheapest model, keeping no session.
// It returns the probe and the release that ran; an error says it came to no verdict.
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

	dir, work := filepath.Join(tmp, "kit"), filepath.Join(tmp, "work")

	k := r.ResolvedKit()
	if err := kit.Build(dir, k); err != nil {
		return nil, "", fmt.Errorf("its kit could not be built: %w", err)
	}

	if err := os.Mkdir(work, 0o700); err != nil {
		return nil, "", err
	}

	argv := append([]string{"-p", probePrompt, "--output-format", "stream-json", "--verbose", "--model", probeModel,
		"--no-session-persistence"}, k.Flags(dir)...)

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Dir = work
	cmd.Env = append(tmux.CleanEnv(os.Environ(), c.DropEnv), "CLAUDE_CONFIG_DIR="+c.Namespace,
		"PATH="+shift.RolePath(os.Getenv("PATH")))
	cmd.Env = append(cmd.Env, r.Env()...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = probeWaitDelay

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	raw, runErr := cmd.Output()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // what claude left running
	}

	// No session is kept, but Claude Code still makes the folder of the temp dir's project, with an empty memory/, in
	// the namespace: the probe's own litter, taken away while it holds no file.
	dropEmptyTree(filepath.Join(c.Namespace, "projects", projectSlug(work)))

	if ctx.Err() != nil {
		return nil, "", fmt.Errorf("claude gave no answer in %s", timeout)
	}

	got, turn, err := kit.ReadStream(raw)
	if err != nil {
		return nil, "", fmt.Errorf("claude -p: %w%s", err, tail(runErr, stderr.String()))
	}

	problems, builtins := kit.Compare(got, kit.ExpectOf(k, dir, ns))
	p := &kit.Probe{At: time.Now().UTC(), OK: len(problems) == 0, Problems: problems, Builtins: builtins}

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

		return nil, "", fmt.Errorf("the session listed what it must, but its turn failed (%s)%s", why, tail(runErr, stderr.String()))
	}

	return p, got.Version, nil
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

// recordProbe puts the role's probe into the release's record, beside the other roles'.
func recordProbe(c *crew.Crew, release, role string, p kit.Probe) error {
	path := c.Layout().KitProbe("claude", release)

	rec, err := kit.ReadRecord(path)
	if err != nil || rec == nil {
		rec = &kit.Record{Engine: "claude", Release: release}
	}

	if rec.Roles == nil {
		rec.Roles = map[string]kit.Probe{}
	}

	rec.Roles[role] = p

	return rec.Save(path)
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
