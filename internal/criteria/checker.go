package criteria

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"
)

// Run is one checker run: the family and model, what it may spend, the directory it works in (holding the criteria and
// the draft and nothing else), what it is told and the schema its answer keeps.
type Run struct {
	Family Family
	Model  string
	Budget float64
	Dir    string
	Prompt string
	Schema string
	// Namespace is the CLAUDE_CONFIG_DIR a Claude checker runs under (the crew's, so it is logged in as the roles are);
	// "" keeps the environment's. A Codex checker reads CODEX_HOME from the environment.
	Namespace string
}

// Reply is what a run gave: its structured answer and what it cost, when the CLI says.
type Reply struct {
	Answer json.RawMessage
	Cost   float64
}

// Runner runs a checker. Exec is the real one; tests hand in their own and never start a model.
type Runner func(ctx context.Context, r Run) (Reply, error)

// Timeout is how long one checker run may take; the budget bounds what a Claude run spends, the deadline a run that
// hangs, and the only bound on a Codex run, whose CLI has no spend cap.
var Timeout = 10 * time.Minute

// Effort is the reasoning effort a checker runs at: the lowest both CLIs take. A check reads two texts it was handed and
// answers a list; it is no task to think at length about.
const Effort = "low"

// Exec runs the checker's CLI for its family.
func Exec(ctx context.Context, r Run) (Reply, error) {
	switch r.Family {
	case Claude:
		return execClaude(ctx, r)
	case Codex:
		return execCodex(ctx, r)
	}

	return Reply{}, fmt.Errorf("no checker of family %q", r.Family)
}

// ClaudeArgs is a Claude checker's command line: headless, at low effort, stopped at the budget by the CLI itself, its
// answer held to the schema. --restricted reads no user, project or local settings (no hooks, no plugins, no bypass mode)
// and confines the file tools to the working directory; --tools leaves Read alone (and the structured answer); dontAsk
// refuses anything else instead of asking; no MCP server; no session written.
func ClaudeArgs(model, schema string, budget float64) []string {
	args := []string{"-p"}
	if model != "" {
		args = append(args, "--model", model)
	}

	return append(args, "--effort", Effort, "--max-budget-usd", fmt.Sprintf("%.2f", budget),
		"--output-format", "json", "--json-schema", schema,
		"--restricted", "--tools", "Read", "--permission-mode", "dontAsk",
		"--strict-mcp-config", "--no-session-persistence")
}

// CodexArgs is a Codex checker's command line: codex exec in its read-only sandbox, in the run's directory, at low effort,
// without the user's config or rules, no web search, no session kept, its last message held to the schema file and written
// to out; the prompt comes on stdin. Codex's CLI takes no tool list: the read-only sandbox and a directory holding only
// the two texts are what keep it to reading them.
func CodexArgs(model, dir, schemaFile, out string) []string {
	args := []string{"exec"}
	if model != "" {
		args = append(args, "--model", model)
	}

	return append(args, "-c", `model_reasoning_effort="`+Effort+`"`, "-c", `web_search="disabled"`,
		"--sandbox", "read-only", "--cd", dir, "--skip-git-repo-check", "--ephemeral", "--ignore-user-config", "--ignore-rules",
		"--output-schema", schemaFile, "--output-last-message", out, "--color", "never", "-")
}

// claudeResult is the part of claude -p's JSON result a check reads.
type claudeResult struct {
	IsError bool            `json:"is_error"`
	Subtype string          `json:"subtype"`
	Cost    float64         `json:"total_cost_usd"`
	Answer  json.RawMessage `json:"structured_output"`
	Result  string          `json:"result"`
}

func execClaude(parent context.Context, r Run) (Reply, error) {
	cmd, ctx, cancel := command(parent, r.Dir, "claude", ClaudeArgs(r.Model, r.Schema, r.Budget)...)
	defer cancel()

	if r.Namespace != "" {
		cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+r.Namespace)
	}

	cmd.Stdin = strings.NewReader(r.Prompt)

	out, stderr, err := output(cmd)
	if err := stopped(parent, ctx, err); err != nil {
		return Reply{}, fmt.Errorf("claude: %w", err)
	}

	var res claudeResult
	if jerr := json.Unmarshal(out, &res); jerr != nil {
		if err != nil {
			return Reply{}, fmt.Errorf("claude: %w: %s", err, lastLine(stderr))
		}

		return Reply{}, fmt.Errorf("claude: no JSON result: %w", jerr)
	}

	reply := Reply{Answer: res.Answer, Cost: res.Cost}

	switch {
	case res.IsError || (res.Subtype != "" && res.Subtype != "success"):
		return reply, fmt.Errorf("claude: %s %s", res.Subtype, lastLine(res.Result))
	case len(res.Answer) == 0 || string(res.Answer) == "null":
		return reply, errors.New("claude: no structured answer")
	}

	return reply, nil
}

func execCodex(parent context.Context, r Run) (Reply, error) {
	// The schema and the answer live apart from the checker's directory: it reads the two texts and nothing of zmina's.
	ioDir, err := os.MkdirTemp("", "zmina-check-io-")
	if err != nil {
		return Reply{}, err
	}
	defer func() { _ = os.RemoveAll(ioDir) }()

	schemaFile, answerFile := filepath.Join(ioDir, "schema.json"), filepath.Join(ioDir, "answer.json")
	if err := os.WriteFile(schemaFile, []byte(r.Schema), 0o600); err != nil {
		return Reply{}, err
	}

	cmd, ctx, cancel := command(parent, r.Dir, "codex", CodexArgs(r.Model, r.Dir, schemaFile, answerFile)...)
	defer cancel()

	cmd.Stdin = strings.NewReader(r.Prompt)

	_, stderr, err := output(cmd)
	if err := stopped(parent, ctx, err); err != nil {
		return Reply{}, fmt.Errorf("codex: %w", err)
	}

	if err != nil {
		return Reply{}, fmt.Errorf("codex: %w: %s", err, lastLine(stderr))
	}

	answer, err := os.ReadFile(answerFile)
	if err != nil || len(bytes.TrimSpace(answer)) == 0 {
		return Reply{}, errors.New("codex: no answer written")
	}

	return Reply{Answer: bytes.TrimSpace(answer)}, nil
}

// command is the CLI's process under the run's deadline. A run no terminal drives (a role's, a hook's) gets a process
// group of its own that the deadline kills whole; one typed at a terminal stays in its group, so a C-c stops it too.
func command(parent context.Context, dir, name string, args ...string) (*exec.Cmd, context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(parent, Timeout)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 3 * time.Second

	if !term.IsTerminal(int(os.Stdin.Fd())) {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error {
			err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			if errors.Is(err, syscall.ESRCH) {
				return os.ErrProcessDone
			}

			return err
		}
	}

	return cmd, ctx, cancel
}

func output(cmd *exec.Cmd) ([]byte, string, error) {
	var stderr bytes.Buffer

	cmd.Stderr = &stderr
	out, err := cmd.Output()

	return out, stderr.String(), err
}

// stopped is the run's end when its context ended it: the caller's stop, or the deadline.
func stopped(parent, ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case parent.Err() != nil:
		return fmt.Errorf("stopped: %w", parent.Err())
	case ctx.Err() != nil:
		return fmt.Errorf("no answer in %s", Timeout)
	}

	return nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")

	return strings.TrimSpace(lines[len(lines)-1])
}
