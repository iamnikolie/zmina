package antigravity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/kit"
)

// HookOptions are what a kit hook's line in agy's hooks file gives zmina's adapter (kit.AntigravityHooks): the Claude
// Code event the hook was written for, its command, the role's kit dir and its timeout.
type HookOptions struct {
	Event, Command, KitDir string
	Timeout                time.Duration
	// Shell runs the command (sh -c, as Claude Code runs a hook's); a test names another.
	Shell string
}

// claudeArgs are the Claude Code tool input keys of each agy tool of kit.AntigravityTools, by agy's argument name: what
// a hook reads of a call (agy's arguments, Claude Code's keys), and what it may rewrite (updatedInput, back to agy's).
var claudeArgs = map[string]map[string]string{
	"run_command": {"CommandLine": "command", "toolSummary": "description"},
	"read_file":   {"Path": "file_path"},
	"write_file":  {"Path": "file_path", "Content": "content"},
	"edit_file":   {"Path": "file_path", "Target": "old_string", "Replacement": "new_string"},
}

// claudeTool is agy's tool name as Claude Code's, where kit.AntigravityTools maps one; else agy's own.
func claudeTool(name string) string {
	for c, a := range kit.AntigravityTools {
		if a == name {
			return c
		}
	}

	return name
}

// claudeResult is what a hook command said, as Claude Code reads it: its exit code, its stdout (JSON when it is a JSON
// object and the exit is 0) and its stderr.
type claudeResult struct {
	code           int
	stdout, stderr string
	out            claudeOutput
	json           bool
}

// claudeOutput is the JSON a Claude Code hook may print, the keys the adapter can tell agy.
type claudeOutput struct {
	Continue   *bool  `json:"continue"`
	StopReason string `json:"stopReason"`
	Decision   string `json:"decision"`
	Reason     string `json:"reason"`
	Specific   struct {
		PermissionDecision       string         `json:"permissionDecision"`
		PermissionDecisionReason string         `json:"permissionDecisionReason"`
		UpdatedInput             map[string]any `json:"updatedInput"`
		AdditionalContext        string         `json:"additionalContext"`
	} `json:"hookSpecificOutput"`
}

// RunHook is one run of a kit hook for agy: it reads agy's hook input from in, runs the hook's command with what Claude
// Code would have given it on stdin (session_id, transcript_path, cwd, hook_event_name, and per event tool_name,
// tool_input, tool_use_id, tool_response, prompt, source, stop_hook_active), in the session's cwd, with
// CLAUDE_PROJECT_DIR and CLAUDE_PLUGIN_ROOT (the kit dir) set, and writes to out what it said, in agy's words (agy
// reads its stdout strictly). A command that fails, or does not end within its timeout, is a hook that said nothing, as
// Claude Code takes it; an input the adapter cannot read is a denied call for PreToolUse (a guard never falls open on
// zmina's account), nothing for the other events. agy runs UserPromptSubmit's hook on PreInvocation, before every
// model call: it runs only before the first of a turn.
func RunHook(o HookOptions, in io.Reader, out io.Writer) error {
	var agy map[string]any

	raw, err := io.ReadAll(in)
	if err == nil {
		err = json.Unmarshal(raw, &agy)
	}

	if err != nil {
		if o.Event == "PreToolUse" {
			return writeHook(out, map[string]any{"decision": "deny",
				"reason": "zmina could not read agy's hook input, so the kit's PreToolUse hook did not run: " + err.Error()})
		}

		return writeHook(out, map[string]any{})
	}

	if o.Event == "UserPromptSubmit" {
		if n, _ := agy["invocationNum"].(float64); n != 0 {
			return writeHook(out, map[string]any{})
		}
	}

	claude := claudeInput(o.Event, agy)

	res := runCommand(o, str(agy, "cwd"), claude)

	answer := hookAnswer(o.Event, agy, res)
	if answer == nil {
		return nil
	}

	return writeHook(out, answer)
}

// claudeInput is agy's hook input as Claude Code's for the event.
func claudeInput(event string, agy map[string]any) map[string]any {
	c := map[string]any{
		"session_id":      str(agy, "conversationId"),
		"transcript_path": str(agy, "transcriptPath"),
		"cwd":             str(agy, "cwd"),
		"hook_event_name": event,
	}

	switch event {
	case "PreToolUse", "PostToolUse":
		call, _ := agy["toolCall"].(map[string]any)
		name := str(call, "name")
		args, _ := call["args"].(map[string]any)

		c["tool_name"] = claudeTool(name)
		c["tool_input"] = claudeToolInput(name, args)
		c["tool_use_id"] = str(call, "id")

		if event == "PostToolUse" {
			c["tool_response"] = str(agy, "result")

			if e := str(agy, "error"); e != "" {
				c["error"] = e
			}
		}
	case "SessionStart":
		c["source"] = "startup"
		c["model"] = str(agy, "modelName")
	case "UserPromptSubmit":
		c["prompt"] = str(agy, "lastUserInput")
	case "Stop":
		n, _ := agy["executionNum"].(float64)
		c["stop_hook_active"] = n > 0
	}

	return c
}

// claudeToolInput is a call's arguments as Claude Code's tool input: a mapped tool's arguments under Claude Code's keys
// (its others left out), any other tool's as agy gave them.
func claudeToolInput(tool string, args map[string]any) map[string]any {
	keys, ok := claudeArgs[tool]
	if !ok {
		if args == nil {
			return map[string]any{}
		}

		return args
	}

	out := map[string]any{}

	for a, c := range keys {
		if v, ok := args[a]; ok {
			out[c] = v
		}
	}

	return out
}

// agyOverwrite is a hook's updatedInput as agy's overwrite of the call's arguments; an error names a key that has no
// agy argument.
func agyOverwrite(tool string, updated map[string]any) (map[string]any, error) {
	keys, ok := claudeArgs[tool]
	if !ok {
		return updated, nil
	}

	out := map[string]any{}

	for c, v := range updated {
		found := false

		for a, ck := range keys {
			if ck == c {
				out[a], found = v, true
			}
		}

		if !found {
			return nil, fmt.Errorf("its updatedInput sets %s, which agy's %s has no argument for", c, tool)
		}
	}

	return out, nil
}

// runCommand runs the hook's command with input on its stdin, in cwd when it is a dir.
func runCommand(o HookOptions, cwd string, input map[string]any) claudeResult {
	body, _ := json.Marshal(input)

	timeout := o.Timeout
	if timeout <= 0 {
		timeout = 600 * time.Second
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	shell := o.Shell
	if shell == "" {
		shell = "sh"
	}

	cmd := exec.CommandContext(ctx, shell, "-c", o.Command)
	cmd.Stdin = bytes.NewReader(body)
	cmd.WaitDelay = time.Second

	var stdout, stderr bytes.Buffer

	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	if st, err := os.Stat(cwd); err == nil && st.IsDir() {
		cmd.Dir = cwd
	}

	cmd.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR="+cwd, "CLAUDE_PLUGIN_ROOT="+o.KitDir)

	err := cmd.Run()
	res := claudeResult{stdout: stdout.String(), stderr: stderr.String()}

	var exit *exec.ExitError

	switch {
	case ctx.Err() != nil:
		res.code = -1
	case errors.As(err, &exit):
		res.code = exit.ExitCode()
	case err != nil:
		res.code = -1
	}

	if res.code == 0 {
		if t := strings.TrimSpace(res.stdout); strings.HasPrefix(t, "{") && json.Unmarshal([]byte(t), &res.out) == nil {
			res.json = true
		}
	}

	return res
}

// hookAnswer is what the hook said, as agy's answer for the event; nil is no answer at all, which a PreToolUse hook
// must give to leave the call alone (agy denies a call on {}).
func hookAnswer(event string, agy map[string]any, r claudeResult) map[string]any {
	blocked := r.code == 2
	o := r.out
	stopped := r.json && o.Continue != nil && !*o.Continue

	switch event {
	case "PreToolUse":
		return preToolAnswer(agy, r)
	case "PostToolUse":
		notes := []string{}

		if blocked {
			notes = append(notes, strings.TrimSpace(r.stderr))
		}

		if r.json {
			if o.Decision == "block" {
				notes = append(notes, o.Reason)
			}

			notes = append(notes, o.Specific.AdditionalContext)

			if stopped {
				notes = append(notes, o.StopReason)
			}
		}

		if text := joinNotes(notes); text != "" {
			return map[string]any{"overwriteResult": str(agy, "result") + "\n\n" + text}
		}
	case "SessionStart", "UserPromptSubmit":
		if event == "UserPromptSubmit" {
			why := ""

			switch {
			case blocked:
				why = strings.TrimSpace(r.stderr)
			case r.json && o.Decision == "block":
				why = o.Reason
			case stopped:
				why = o.StopReason
			}

			if blocked || (r.json && o.Decision == "block") || stopped {
				if why == "" {
					why = "A UserPromptSubmit hook blocked the prompt."
				}

				return map[string]any{
					"injectSteps":         []any{map[string]any{"errorMessage": map[string]any{"userMessage": why}}},
					"terminationBehavior": "terminate",
				}
			}
		}

		text := ""

		switch {
		case r.json:
			text = o.Specific.AdditionalContext
		case r.code == 0:
			text = strings.TrimSpace(r.stdout)
		}

		if text != "" {
			return map[string]any{"injectSteps": []any{
				map[string]any{"systemMessage": map[string]any{"systemMessage": text}},
			}}
		}
	case "Stop":
		why := ""

		switch {
		case blocked:
			why = strings.TrimSpace(r.stderr)
		case r.json && o.Decision == "block" && !stopped:
			why = o.Reason
		default:
			return map[string]any{}
		}

		if why == "" {
			why = "A Stop hook asked to go on."
		}

		return map[string]any{"decision": "continue", "reason": why}
	}

	return map[string]any{}
}

// preToolAnswer is a PreToolUse hook's answer as agy's: a deny with its reason (exit 2, permissionDecision or decision
// deny or block, continue false, an updatedInput agy cannot take), an allow or ask, with the call's arguments
// rewritten when it gave updatedInput; nil when it decided nothing.
func preToolAnswer(agy map[string]any, r claudeResult) map[string]any {
	deny := func(why, fallback string) map[string]any {
		if why = strings.TrimSpace(why); why == "" {
			why = fallback
		}

		return map[string]any{"decision": "deny", "reason": why}
	}

	if r.code == 2 {
		return deny(r.stderr, "A PreToolUse hook blocked the call.")
	}

	if !r.json {
		return nil
	}

	o := r.out
	if o.Continue != nil && !*o.Continue {
		return deny(o.StopReason, "A PreToolUse hook stopped the turn.")
	}

	decision, reason := o.Specific.PermissionDecision, o.Specific.PermissionDecisionReason

	if decision == "" {
		switch o.Decision {
		case "approve":
			decision = "allow"
		case "block":
			decision = "deny"
		}

		reason = o.Reason
	}

	switch decision {
	case "deny":
		return deny(reason, "A PreToolUse hook denied the call.")
	case "allow", "ask":
	default:
		return nil
	}

	answer := map[string]any{"decision": decision}
	if reason != "" {
		answer["reason"] = reason
	}

	if o.Specific.UpdatedInput != nil {
		call, _ := agy["toolCall"].(map[string]any)

		over, err := agyOverwrite(str(call, "name"), o.Specific.UpdatedInput)
		if err != nil {
			return deny("A PreToolUse hook rewrote the call in a way zmina cannot give agy: "+err.Error(), "")
		}

		answer["overwrite"] = over
	}

	return answer
}

// joinNotes joins the notes that say something, one per line.
func joinNotes(notes []string) string {
	var out []string

	for _, n := range notes {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}

	return strings.Join(out, "\n")
}

// str is m[key] when it is a string.
func str(m map[string]any, key string) string {
	s, _ := m[key].(string)

	return s
}

// writeHook writes an answer as one JSON line.
func writeHook(out io.Writer, v map[string]any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}

	_, err = fmt.Fprintf(out, "%s\n", raw)

	return err
}
