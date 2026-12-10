package cmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
)

// pinnedModel is the model a Claude role's crew file names: model:, else the value of a --model among its args; "" when it
// names none.
func pinnedModel(r *crew.Role) string {
	if r.Model != "" {
		return r.Model
	}

	for i, a := range r.Args {
		if v, ok := strings.CutPrefix(a, "--model="); ok {
			return v
		}

		if a == "--model" && i+1 < len(r.Args) {
			return r.Args[i+1]
		}
	}

	return ""
}

// The releases of the agents' CLIs this zmina was tried with. zmina reads what neither publishes as an interface: the
// screen of a Claude Code session (its input line, dialogs, usage-limit notice), its session registry and transcript
// markers, and Codex's rollout files. A release outside the range is not known to break them, and is not known to work.
//
// To move the range: after a release has run a live crew for a day with zmina doctor clean, the tests of
// internal/tmux and internal/shift green against screens captured from it, and `zmina kit probe` passed on it in a
// throwaway crew with a kit role (doctor fails a kit crew on a release no probe passed on), raise max to its version;
// raise min only when zmina starts to need something a release added (the native delivery of Claude Code needed
// 2.1.224). An empty bound is no bound.
var (
	claudeCodeTested = versionRange{min: "2.1.224", max: "2.1.341"}
	codexTested      = versionRange{max: "0.174.0"}
)

// versionTimeout is how long doctor waits for `<cli> --version`; versionWaitDelay how long after that for the output
// pipes a child of the CLI still holds.
var versionTimeout, versionWaitDelay = 5 * time.Second, time.Second

// versionRange is the oldest and newest release a zmina was tested with, as dotted numbers (2.1.322).
type versionRange struct{ min, max string }

func (r versionRange) String() string {
	switch {
	case r.min != "" && r.max != "":
		return r.min + " to " + r.max
	case r.max != "":
		return "up to " + r.max
	}

	return "from " + r.min
}

// versionRe is the dotted number a CLI's --version line carries ("2.1.322 (Claude Code)", "codex-cli 0.167.0").
var versionRe = regexp.MustCompile(`\b(\d+)\.(\d+)\.(\d+)\b`)

// releaseOf reads a release out of a --version line; false when there is none.
func releaseOf(text string) ([3]int, bool) {
	m := versionRe.FindStringSubmatch(text)
	if m == nil {
		return [3]int{}, false
	}

	var v [3]int

	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}

	return v, true
}

// checkToolVersions prints the installed Claude Code (and Codex, when a role runs on it) and warns when it is outside
// the range this build was tested with. A version it cannot read is a warning too, never a failure: the binary's
// presence and flags are what the claude and codex checks fail on. It returns the Claude Code release it read, empty
// when it read none.
func checkToolVersions(c *crew.Crew, hasClaude, hasCodex bool, add func(name, level, format string, args ...any)) string {
	path := shift.RolePath(os.Getenv("PATH"))

	var claude string

	if hasClaude {
		claude = checkRelease("claude", "Claude Code", c.Claude, path, claudeCodeTested, add)
	}

	if hasCodex {
		checkRelease("codex", "Codex", c.Codex, path, codexTested, add)
	}

	return claude
}

// checkRelease says the installed release against the range tested and returns it (2.1.336), empty when it could not
// be read.
func checkRelease(name, title, command, path string, tested versionRange, add func(name, level, format string, args ...any)) string {
	bin, err := lookIn(path, command)
	if err != nil {
		return ""
	}

	text, err := runVersion(bin)

	got, ok := releaseOf(text)
	if !ok {
		why := "its output has no version number"
		if err != nil {
			why = err.Error()
		}

		add(name, "warn", "%s: could not read the version (%s --version: %s); zmina was tried with %s", title, bin, why, tested)

		return ""
	}

	shown := fmt.Sprintf("%d.%d.%d", got[0], got[1], got[2])

	switch lo, hi := boundOf(tested.min), boundOf(tested.max); {
	case lo != nil && slices.Compare(got[:], lo[:]) < 0:
		add(name, "warn", "%s %s is older than the oldest this zmina was tried with (%s): what zmina reads from it may be missing", title, shown, tested)
	case hi != nil && slices.Compare(got[:], hi[:]) > 0:
		add(name, "warn", "%s %s is newer than the newest this zmina was tried with (%s): the screen, session registry and "+
			"transcript markers zmina reads are not a public interface, so idle, dialogs and limits may be misread until "+
			"zmina is updated", title, shown, tested)
	default:
		add(name, "ok", "%s %s (this zmina was tried with %s)", title, shown, tested)
	}

	return shown
}

// boundOf is one end of the range as a release, nil when it is not set.
func boundOf(s string) *[3]int {
	if v, ok := releaseOf(s); ok {
		return &v
	}

	return nil
}

// runVersion is the first line `<bin> --version` prints, under a short deadline that holds for what the CLI starts too.
func runVersion(bin string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "--version")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = versionWaitDelay

	raw, err := cmd.Output()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // what the CLI left running
	}

	if ctx.Err() != nil {
		return "", fmt.Errorf("no answer in %s", versionTimeout)
	}

	first, _, _ := strings.Cut(strings.TrimSpace(string(raw)), "\n")

	return first, err
}
