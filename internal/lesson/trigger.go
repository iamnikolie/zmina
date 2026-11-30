package lesson

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// A lesson that changes when a skill fires — its SKILL.md's frontmatter, where the name and description are — lands
// only after a trigger test: the skill as the edit leaves it fires on a plain phrase it is for and stays quiet on one it
// is not for. The test is `claude plugin eval` over a plugin of zmina's own that holds only that skill, two cases of
// one run each, graded by tool_used alone (no judge): the Skill tool called with that skill, and never called with it.

// TriggerPlugin is the name of the plugin a trigger test loads the edited skill in; the Skill tool names it so.
const TriggerPlugin = "zmina-lesson-trigger"

// TriggerTest runs the trigger test of one skill as an edit leaves it: skill its name, text its SKILL.md, yes a phrase
// it is for, no one it is not for, budget the most it may cost. It reports whether both cases passed, what it cost, and
// why not.
type TriggerTest func(ctx context.Context, work, skill, text, yes, no string, budget float64) (ok bool, cost float64, why string)

// TriggerTimeout is how long one trigger test may take.
var TriggerTimeout = 10 * time.Minute

// safeName is a skill name a trigger suite may use as a directory and in a pattern.
var safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// skillFile matches a skill's SKILL.md anywhere the allowlist lets an edit reach one.
var skillFile = regexp.MustCompile(`(^|/)skills/([^/]+)/SKILL\.md$`)

// frontmatter is the YAML head of a markdown file: between a first line of --- and the next, empty when there is none.
func frontmatter(text string) string {
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return ""
	}

	head, _, ok := strings.Cut(rest, "\n---")
	if !ok {
		return ""
	}

	return head
}

// skillName is the skill's name: its frontmatter's name, else its directory.
func skillName(file, text string) string {
	for l := range strings.SplitSeq(frontmatter(text), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "name:"); ok {
			if v = strings.Trim(strings.TrimSpace(v), `"'`); v != "" {
				return v
			}
		}
	}

	return path.Base(path.Dir(file))
}

// triggerEdit reports whether an edit of file from old to next changes when a skill fires: a SKILL.md whose
// frontmatter is not the same after it.
func triggerEdit(file, old, next string) bool {
	return skillFile.MatchString(file) && frontmatter(old) != frontmatter(next)
}

// ClaudeTriggerIn is the trigger test on Claude Code's plugin eval, under the crew's namespace (its roles' login and
// skills: a skill of theirs that fires instead counts against the edit), on model.
func ClaudeTriggerIn(namespace, model string) TriggerTest {
	return func(parent context.Context, work, skill, text, yes, no string, budget float64) (bool, float64, string) {
		dir, err := triggerSuite(work, skill, text, yes, no)
		if err != nil {
			return false, 0, err.Error()
		}

		defer func() { _ = os.RemoveAll(dir) }()

		ctx, cancel := context.WithTimeout(parent, TriggerTimeout)
		defer cancel()

		result := filepath.Join(dir, "result.json")

		cmd := exec.CommandContext(ctx, "claude", TriggerArgs(dir, result, model, budget)...)
		cmd.Dir = dir
		cmd.Env = os.Environ()

		if namespace != "" {
			cmd.Env = append(cmd.Env, "CLAUDE_CONFIG_DIR="+namespace)
		}

		cmd.WaitDelay = gitWaitDelay
		if !terminalDriven() {
			ownGroup(cmd)
		}

		out, runErr := cmd.CombinedOutput()

		raw, err := os.ReadFile(result)
		if err != nil {
			if errors.Is(runErr, exec.ErrNotFound) {
				return false, 0, "claude is not on PATH"
			}

			// A run that left no result may have spent: counted at its whole budget, as a seat's is.
			return false, budget, fmt.Sprintf("claude plugin eval gave no result (%v): %s", runErr, lastLine(string(out)))
		}

		return readTrigger(raw, runErr)
	}
}

// TriggerArgs is the plugin eval command line: the suite's own plugin, trusted (zmina wrote it), one arm, one run a
// case, a cost ceiling, nothing published, the result as JSON.
func TriggerArgs(dir, result, model string, budget float64) []string {
	return []string{"plugin", "eval", dir, "--trust-plugin", "--ablation", "none", "--runs", "1", "--model", model,
		"--max-cost-usd", fmt.Sprintf("%.2f", budget), "--threshold", "1", "--no-publish", "--json", result}
}

// readTrigger reads plugin eval's JSON result: passed when every case scored 1 and the run was whole.
func readTrigger(raw []byte, runErr error) (bool, float64, string) {
	var r struct {
		Cost          float64 `json:"costUsd"`
		Partial       bool    `json:"partial"`
		PartialReason string  `json:"partialReason"`
		Cases         []struct {
			Name       string `json:"name"`
			Aggregates struct {
				Score float64 `json:"score"`
			} `json:"aggregates"`
		} `json:"cases"`
	}

	if err := json.Unmarshal(raw, &r); err != nil {
		return false, 0, "the eval's result is not JSON: " + err.Error()
	}

	if r.Partial {
		return false, r.Cost, "the eval stopped early: " + r.PartialReason
	}

	if len(r.Cases) != 2 {
		return false, r.Cost, fmt.Sprintf("the eval ran %d cases, not 2", len(r.Cases))
	}

	var failed []string

	for _, c := range r.Cases {
		if c.Aggregates.Score < 1 {
			failed = append(failed, c.Name)
		}
	}

	switch {
	case len(failed) > 0:
		return false, r.Cost, "failed: " + strings.Join(failed, ", ")
	case runErr != nil:
		return false, r.Cost, "the eval failed: " + runErr.Error()
	}

	return true, r.Cost, ""
}

// triggerSuite writes the plugin and its two cases in a new directory under work: the skill alone, as the edit leaves
// it, and the phrase it fires on and the one it stays quiet on.
func triggerSuite(work, skill, text, yes, no string) (string, error) {
	if err := fsx.MkdirAll(work, 0o700); err != nil {
		return "", err
	}

	if !safeName.MatchString(skill) {
		return "", fmt.Errorf("the skill's name %q is not a plain name", skill)
	}

	dir, err := os.MkdirTemp(work, "trigger-")
	if err != nil {
		return "", err
	}

	called := regexp.QuoteMeta(TriggerPlugin + ":" + skill)
	anyCall := `(?:[\w.-]+:)?` + regexp.QuoteMeta(skill)
	prompt := "---\nmax_turns: 3\nallowed_tools: [Read, Glob, Grep, Skill]\n---\n\n"

	files := map[string]string{
		".claude-plugin/plugin.json":         fmt.Sprintf(`{"name": %q, "version": "0.0.0"}`+"\n", TriggerPlugin),
		"skills/" + skill + "/SKILL.md":      text,
		"evals/fires/prompt.md":              prompt + oneLine(yes) + "\n",
		"evals/fires/graders/skill-fired.md": "---\ntype: tool_used\ntool: Skill\ninput_match: '\"skill\"\\s*:\\s*\"" + called + "\"'\n---\n",
		"evals/quiet/prompt.md":              prompt + oneLine(no) + "\n",
		"evals/quiet/graders/skill-silent.md": "---\ntype: tool_used\ntool: Skill\ninput_match: '\"skill\"\\s*:\\s*\"" + anyCall +
			"\"'\nmin: 0\nmax: 0\narm: both\n---\n",
	}

	for name, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := fsx.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			return dir, err
		}

		if err := fsx.WriteFile(full, []byte(body), 0o600); err != nil {
			return dir, err
		}
	}

	return dir, nil
}
