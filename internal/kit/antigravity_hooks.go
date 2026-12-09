package kit

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// AntigravityHooksFile is the hooks file an Antigravity role's kit hooks are translated into, in its kit dir (with
// hooks only): agy's own format, which a start copies to .agents/hooks.json of the dir its session runs in. agy reads a
// workspace's hooks there and nowhere else per session, and does not read that file through a link.
const AntigravityHooksFile = "hooks.json"

// AntigravityHookPrefix begins the name of the one hook zmina's hooks file holds, the role's kit dir's name after it:
// a .agents/hooks.json holding only a hook so named is zmina's, every other the dir's own.
const AntigravityHookPrefix = "zmina-kit:"

// AntigravityHookName is the name of the hook a kit built in dir is in its hooks file.
func AntigravityHookName(dir string) string { return AntigravityHookPrefix + filepath.Base(dir) }

// AntigravityHookCommand is zmina's hidden command agy runs for each kit hook: it hands the hook what Claude Code
// would, runs its command and tells agy what it said, in agy's words.
const AntigravityHookCommand = "_agyhook"

// AntigravityTools are the Claude Code tools a kit hook's matcher may name for an Antigravity role, and agy's tool for
// each: what the probe saw agy run (docs/antigravity-acp-probe.md).
var AntigravityTools = map[string]string{
	"Bash":  "run_command",
	"Read":  "read_file",
	"Write": "write_file",
	"Edit":  "edit_file",
}

// antigravityEvents are the Claude Code hook events an Antigravity role's kit runs, and agy's event each is run on:
// UserPromptSubmit on PreInvocation, which agy runs before every model call (the adapter runs the hook only before the
// first of a turn). agy has no other event a Claude Code hook could mean.
var antigravityEvents = map[string]string{
	"SessionStart":     "SessionStart",
	"UserPromptSubmit": "PreInvocation",
	"PreToolUse":       "PreToolUse",
	"PostToolUse":      "PostToolUse",
	"Stop":             "Stop",
}

// claudeHookTimeout is the timeout Claude Code gives a command hook that names none, in seconds; agy's own default (30)
// would cut such a hook short. agy is given antigravityHookSlack seconds more, so the adapter's own deadline ends the
// command first and agy hears the hook's answer rather than nothing.
const (
	claudeHookTimeout    = 600
	antigravityHookSlack = 5
)

// AntigravityHooks are the kit's hooks files (Claude Code's {"hooks": {"<event>": [<group>, ...]}}) as agy's hooks
// file, one hook named AntigravityHookName(dir) whose events hold every file's groups, in the kit's order: a tool
// event's group as {"matcher": <agy's tool names>, "hooks": [...]}, another event's handlers as its list. Each handler
// runs zmina (bin) AntigravityHookCommand with the Claude Code event, the kit dir and the timeout, and the hook's own
// command as one argument. What would not run as the kit says is an error naming the file and the event: an event agy
// has no counterpart for, a matcher naming a tool not in AntigravityTools or written as an expression, a SessionStart
// group only for resume, clear or compact (agy runs SessionStart for a new session only), a hook not of type command,
// an async one. Nil for a kit with none.
func (k Kit) AntigravityHooks(bin, dir string) (map[string]any, error) {
	if len(k.Of(Hooks)) == 0 {
		return nil, nil
	}

	events := map[string]any{}

	for _, e := range k.Of(Hooks) {
		obj, err := read(e)
		if err != nil {
			return nil, err
		}

		evs, ok := obj["hooks"].(map[string]any)
		if !ok || len(evs) == 0 {
			return nil, fmt.Errorf(`kit hooks %s: %s names no hook: {"hooks": {"<event>": [...]}}`, e.Name, e.Path)
		}

		for _, event := range slices.Sorted(maps.Keys(evs)) {
			bad := func(format string, args ...any) error {
				return fmt.Errorf("kit hooks %s: %s: %s: %s", e.Name, e.Path, event, fmt.Sprintf(format, args...))
			}

			to, ok := antigravityEvents[event]
			if !ok {
				return nil, bad("not a hook event an Antigravity role runs (%s)",
					strings.Join(slices.Sorted(maps.Keys(antigravityEvents)), ", "))
			}

			groups, ok := evs[event].([]any)
			if !ok {
				return nil, bad("not a list of hook groups")
			}

			have, _ := events[to].([]any)

			for gi, g := range groups {
				group, ok := g.(map[string]any)
				if !ok {
					return nil, bad("group %d is not an object", gi)
				}

				list, ok := group["hooks"].([]any)
				if !ok || len(list) == 0 {
					return nil, bad("group %d names no hook", gi)
				}

				matcher, err := antigravityMatcher(event, group["matcher"])
				if err != nil {
					return nil, bad("group %d: %v", gi, err)
				}

				handlers := make([]any, 0, len(list))

				for hi, h := range list {
					handler, ok := h.(map[string]any)
					if !ok {
						return nil, bad("group %d hook %d is not an object", gi, hi)
					}

					out, err := antigravityHandler(bin, dir, event, handler)
					if err != nil {
						return nil, bad("group %d hook %d: %v", gi, hi, err)
					}

					handlers = append(handlers, out)
				}

				if to == "PreToolUse" || to == "PostToolUse" {
					have = append(have, map[string]any{"matcher": matcher, "hooks": handlers})
				} else {
					have = append(have, handlers...)
				}
			}

			events[to] = have
		}
	}

	return map[string]any{AntigravityHookName(dir): events}, nil
}

// antigravityMatcher is a group's matcher as agy's, for a tool event: * for every tool (Claude Code's empty or *), else
// the agy names of the tools it names, joined by |. A SessionStart group's must take startup (empty, *, or a list of
// sources naming it); the other events read none. Expressions are refused: agy's tools are not Claude Code's, and an
// expression over the one's names says nothing sure about the other's.
func antigravityMatcher(event string, m any) (string, error) {
	if m == nil {
		m = ""
	}

	s, ok := m.(string)
	if !ok {
		return "", errors.New("matcher is not a string")
	}

	switch event {
	case "UserPromptSubmit", "Stop":
		return "", nil
	case "SessionStart":
		if s == "" || s == "*" {
			return "", nil
		}

		names := strings.Split(s, "|")
		for _, n := range names {
			if !slices.Contains([]string{"startup", "resume", "clear", "compact"}, n) {
				return "", fmt.Errorf("matcher %q: SessionStart takes startup, resume, clear or compact, joined by |", s)
			}
		}

		if !slices.Contains(names, "startup") {
			return "", fmt.Errorf("matcher %q: agy runs SessionStart only when a session is new (startup), so the hook "+
				"would never run", s)
		}

		return "", nil
	}

	if s == "" || s == "*" {
		return "*", nil
	}

	var out []string

	for _, n := range strings.Split(s, "|") {
		to, ok := AntigravityTools[n]
		if !ok {
			return "", fmt.Errorf("matcher %q: %q is not a tool an Antigravity role's hook may name (%s, or * for every "+
				"tool)", s, n, strings.Join(slices.Sorted(maps.Keys(AntigravityTools)), ", "))
		}

		if !slices.Contains(out, to) {
			out = append(out, to)
		}
	}

	return strings.Join(out, "|"), nil
}

// antigravityHandler is a command hook as agy's handler: zmina's adapter (bin AntigravityHookCommand) runs the hook's
// command with the Claude Code event, the kit dir (its CLAUDE_PLUGIN_ROOT) and its timeout (Claude Code's default when
// it names none); agy's timeout is that and antigravityHookSlack more.
func antigravityHandler(bin, dir, event string, h map[string]any) (map[string]any, error) {
	if t, ok := h["type"]; ok && t != "command" {
		return nil, fmt.Errorf(`a hook of type %v: an Antigravity role's kit runs command hooks only ("type": "command")`, t)
	}

	command, ok := h["command"].(string)
	if !ok || strings.TrimSpace(command) == "" {
		return nil, errors.New("a command hook with no command")
	}

	if v, ok := h["async"]; ok && v != false {
		return nil, errors.New("async: agy runs every hook in the turn, waiting for it")
	}

	timeout, set, err := wholeNumber(h, "timeout")
	if err != nil {
		return nil, err
	}

	if !set {
		timeout = claudeHookTimeout
	}

	timeout = max(timeout, 1)

	line := strings.Join([]string{
		shQuote(bin), AntigravityHookCommand, "--event", event, "--kit", shQuote(dir),
		"--timeout", strconv.FormatInt(timeout, 10), "--", shQuote(command),
	}, " ")

	return map[string]any{"type": "command", "command": line, "timeout": timeout + antigravityHookSlack}, nil
}

// shQuote is s as one word of sh: in single quotes, each of its own written '\”.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
