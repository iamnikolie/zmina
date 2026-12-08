package kit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// CodexHookSource is where Codex says a hook of a thread's own config comes from, the first part of its state key
// (hooks.state."<source>:<event>:<group>:<handler>"): the thread config zmina sends is Codex's session flags.
const CodexHookSource = "/<session-flags>/config.toml"

// codexEvents are the hook events Codex knows, as a hooks file names them. A kit hook for any other event would be
// left out by Codex without a word, so it refuses the start instead.
var codexEvents = []string{
	"PreModelRequest", "PostModelRequest", "PreToolUse", "PermissionRequest", "PostToolUse", "PreCompact",
	"PostCompact", "SessionStart", "SessionEnd", "UserPromptSubmit", "SubagentStart", "SubagentStop", "Stop",
	"Interrupt",
}

// The timeouts Codex gives a command hook that names none, and its cap for the events that end a session, in seconds;
// and the context limit it takes as its default (a hook naming it is hashed as one naming none).
const (
	codexHookTimeout      = 600
	codexEndHookTimeout   = 1
	codexEndHookTimeoutMx = 3
	codexContextLimit     = 2500
)

// codexHookLabel is the name an event goes by in a hook's state key: SessionStart is session_start.
func codexHookLabel(event string) string {
	var b strings.Builder

	for i, r := range event {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}

			r = unicode.ToLower(r)
		}

		b.WriteRune(r)
	}

	return b.String()
}

// CodexHookKey is a hook's key in Codex's hooks.state: the file (or session flags) it is in, its event, the index of
// its group in that event's list and its own in the group's.
func CodexHookKey(source, event string, group, handler int) string {
	return fmt.Sprintf("%s:%s:%d:%d", source, codexHookLabel(event), group, handler)
}

// CodexHookHash is the hash Codex trusts a command hook by (hooks.state.<key>.trusted_hash), computed as Codex computes
// it: sha256 of the hook's normalized declaration (its event, its matcher where the event reads one, and the handler
// as Codex normalizes it, with its timeout filled in), as JSON with sorted keys. A handler zmina cannot hash as Codex
// would, or that Codex would leave out, is an error.
func CodexHookHash(event string, matcher any, handler map[string]any) (string, error) {
	norm, err := codexHandler(event, handler)
	if err != nil {
		return "", err
	}

	group := map[string]any{"hooks": []any{norm}}

	if m, ok := matcher.(string); ok && codexReadsMatcher(event) {
		group["matcher"] = m
	} else if matcher != nil && !ok {
		return "", errors.New("matcher is not a string")
	}

	group["event_name"] = codexHookLabel(event)

	var b bytes.Buffer
	if err := canonicalJSON(&b, group); err != nil {
		return "", err
	}

	sum := sha256.Sum256(b.Bytes())

	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// codexReadsMatcher says whether Codex matches an event's hooks by their matcher; for the others it is dropped,
// from the hash too.
func codexReadsMatcher(event string) bool {
	switch event {
	case "PreModelRequest", "PostModelRequest", "UserPromptSubmit", "Stop", "Interrupt":
		return false
	}

	return true
}

// codexMatcher is nil for a matcher Codex takes and reads as zmina does: empty or * (every one), names of letters,
// digits, _ and | (exact names), else an expression in the few forms whose compile and meaning are the same in Go's
// regexp and Codex's regex crate. The two dialects differ in more places than can be listed (octal escapes, \Q...\E,
// a bare {, classes, flags, \u{...}), and Codex leaves out the whole group of a matcher it does not compile, so the
// role would start without that hook: anything outside the forms is refused, not only what is known to differ.
func codexMatcher(m string) error {
	if m == "" || m == "*" || strings.Trim(m, matcherNames+"|") == "" {
		return nil
	}

	if len(m) > matcherMaxLen {
		return fmt.Errorf("longer than %d bytes", matcherMaxLen)
	}

	// open counts the groups open at i; empty is whether the alternative at i has nothing yet, repeatable whether
	// what is before i is one * + or ? may follow.
	open, empty, repeatable := 0, true, false
	outside := func(i int, what string) error {
		return fmt.Errorf("%s at byte %d: a Codex kit matcher is %s", what, i, matcherForms)
	}

	for i := 0; i < len(m); i++ {
		switch c := m[i]; {
		case strings.IndexByte(matcherNames, c) >= 0 || c == '-' || c == '.':
			empty, repeatable = false, true
		case c == '\\':
			if i+1 == len(m) || strings.IndexByte(matcherEscaped, m[i+1]) < 0 {
				return outside(i, "a \\ before no character of "+matcherEscaped)
			}

			i++
			empty, repeatable = false, true
		case c == '(':
			if i+1 < len(m) && m[i+1] == '?' {
				return outside(i, "a group with flags or a name")
			}

			if open++; open > matcherMaxDepth {
				return outside(i, fmt.Sprintf("groups nested deeper than %d", matcherMaxDepth))
			}

			empty, repeatable = true, false
		case c == ')':
			if open == 0 {
				return outside(i, "a ) that closes no group")
			}

			if empty {
				return outside(i, "an empty alternative")
			}

			open--
			empty, repeatable = false, true
		case c == '|':
			if empty {
				return outside(i, "an empty alternative")
			}

			empty, repeatable = true, false
		case c == '^' || c == '$':
			empty, repeatable = false, false
		case c == '*' || c == '+' || c == '?':
			if !repeatable {
				return outside(i, fmt.Sprintf("a %c after nothing it can repeat", c))
			}

			repeatable = false
		default:
			return outside(i, fmt.Sprintf("%q", c))
		}
	}

	if open > 0 {
		return outside(len(m), "a ( left open")
	}

	if empty {
		return outside(len(m), "an empty alternative")
	}

	return nil
}

const (
	// matcherNames are the characters of a matcher of exact names, besides |.
	matcherNames = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_"
	// matcherEscaped are the characters a \ may come before in a matcher: each one's text, in both dialects.
	matcherEscaped = `\.+*?()|[]{}^$`
	// matcherForms says what a matcher outside names may be, for the refusal.
	matcherForms = "letters, digits, _ and - as text, . for any character, ( ) and | for groups and alternatives, " +
		"^ and $ for the ends, * + or ? after one of those, and \\ before one of " + matcherEscaped
	// matcherMaxLen and matcherMaxDepth keep a matcher well under the size and nesting Codex's regex crate compiles.
	matcherMaxLen   = 1024
	matcherMaxDepth = 16
)

// codexHandler is a command hook as Codex normalizes it before hashing: its command, its timeout (the default when
// none, capped for SessionEnd and Interrupt), async, and statusMessage, onFailure and additionalContextLimit when set
// (the last only for the events that give context, and not at Codex's default). commandWindows is not part of it.
func codexHandler(event string, h map[string]any) (map[string]any, error) {
	if t, _ := h["type"].(string); t != "command" {
		return nil, fmt.Errorf(`a hook of type %v: a Codex kit runs command hooks only ("type": "command")`, h["type"])
	}

	command, ok := h["command"].(string)
	if !ok || strings.TrimSpace(command) == "" {
		return nil, errors.New("a command hook with no command")
	}

	async := false
	if v, ok := h["async"]; ok {
		if async, ok = v.(bool); !ok {
			return nil, errors.New("async is not true or false")
		}
	}

	timeout, set, err := wholeNumber(h, "timeout")
	if err != nil {
		return nil, err
	}

	switch event {
	case "SessionEnd", "Interrupt":
		if !set {
			timeout = codexEndHookTimeout
		}

		timeout = min(max(timeout, 1), codexEndHookTimeoutMx)
	default:
		if !set {
			timeout = codexHookTimeout
		}

		timeout = max(timeout, 1)
	}

	out := map[string]any{"type": "command", "command": command, "timeout": timeout, "async": async}

	if v, ok := h["statusMessage"]; ok && v != nil {
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("statusMessage is not a string")
		}

		out["statusMessage"] = s
	}

	if v, ok := h["onFailure"]; ok && v != nil {
		switch v {
		case "continue":
		case "block":
			if async || event == "SessionEnd" || event == "PreModelRequest" || event == "PostModelRequest" {
				return nil, fmt.Errorf("onFailure block on an async or %s hook, which Codex leaves out", event)
			}
		default:
			return nil, fmt.Errorf("onFailure %v: continue or block", v)
		}

		out["onFailure"] = v
	}

	limit, set, err := wholeNumber(h, "additionalContextLimit")
	if err != nil {
		return nil, err
	}

	if set && limit != codexContextLimit {
		switch event {
		case "PreToolUse", "PostToolUse", "SessionStart", "UserPromptSubmit", "SubagentStart":
			out["additionalContextLimit"] = limit
		}
	}

	return out, nil
}

// wholeNumber is a handler's key that Codex reads as a whole number of zero or more, and whether it is set (null is
// not).
func wholeNumber(h map[string]any, key string) (int64, bool, error) {
	v, ok := h[key]
	if !ok || v == nil {
		return 0, false, nil
	}

	f, ok := v.(float64)
	if !ok || f < 0 || f != math.Trunc(f) || f > 1<<53 {
		return 0, false, fmt.Errorf("%s is not a whole number of zero or more", key)
	}

	return int64(f), true, nil
}

// canonicalJSON writes v as serde_json writes it after sorting every object's keys: no spaces, strings escaped only
// where JSON must (quote, backslash, control characters), whole numbers as they are. v holds maps, lists, strings,
// bools and int64 only.
func canonicalJSON(b *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case map[string]any:
		b.WriteByte('{')

		for i, k := range slices.Sorted(maps.Keys(x)) {
			if i > 0 {
				b.WriteByte(',')
			}

			jsonString(b, k)
			b.WriteByte(':')

			if err := canonicalJSON(b, x[k]); err != nil {
				return err
			}
		}

		b.WriteByte('}')
	case []any:
		b.WriteByte('[')

		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}

			if err := canonicalJSON(b, e); err != nil {
				return err
			}
		}

		b.WriteByte(']')
	case string:
		jsonString(b, x)
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case int64:
		b.WriteString(strconv.FormatInt(x, 10))
	default:
		return fmt.Errorf("cannot hash a %T", v)
	}

	return nil
}

// jsonString writes s quoted as serde_json does: ", \ and the control characters escaped (the usual short forms, else
// \u00xx), every other character as it is.
func jsonString(b *bytes.Buffer, s string) {
	b.WriteByte('"')

	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}

	b.WriteByte('"')
}

// codexHooks are a Codex kit's hooks as its thread config gives them: each event's groups as the kit's hooks files
// give them (Hooks), and in state each handler's trusted_hash, under the key Codex gives it in the session flags. The
// role's profile goes into the same thread config before the kit (the bridge lays the kit over it), so an event's
// groups are counted from after the profile's own (before). Nil, nil with no hooks. A hook Codex would leave out or
// zmina cannot hash refuses the start, naming its file.
func (k Kit) codexHooks(before map[string]int) (map[string]any, map[string]any, error) {
	if len(k.Of(Hooks)) == 0 {
		return nil, nil, nil
	}

	events := map[string]any{}
	state := map[string]any{}

	for _, e := range k.Of(Hooks) {
		obj, err := read(e)
		if err != nil {
			return nil, nil, err
		}

		evs, ok := obj["hooks"].(map[string]any)
		if !ok || len(evs) == 0 {
			return nil, nil, fmt.Errorf(`kit hooks %s: %s names no hook: {"hooks": {"<event>": [...]}}`, e.Name, e.Path)
		}

		for _, event := range slices.Sorted(maps.Keys(evs)) {
			bad := func(format string, args ...any) error {
				return fmt.Errorf("kit hooks %s: %s: %s: %s", e.Name, e.Path, event, fmt.Sprintf(format, args...))
			}

			if !slices.Contains(codexEvents, event) {
				return nil, nil, bad("not a hook event of Codex's (%s)", strings.Join(codexEvents, ", "))
			}

			groups, ok := evs[event].([]any)
			if !ok {
				return nil, nil, bad("not a list of hook groups")
			}

			have, _ := events[event].([]any)

			for gi, g := range groups {
				group, ok := g.(map[string]any)
				if !ok {
					return nil, nil, bad("group %d is not an object", gi)
				}

				handlers, ok := group["hooks"].([]any)
				if !ok || len(handlers) == 0 {
					return nil, nil, bad("group %d names no hook", gi)
				}

				if m, ok := group["matcher"].(string); ok && codexReadsMatcher(event) {
					if err := codexMatcher(m); err != nil {
						return nil, nil, bad("group %d: matcher %q: %v", gi, m, err)
					}
				}

				at := before[event] + len(have)

				for hi, h := range handlers {
					handler, ok := h.(map[string]any)
					if !ok {
						return nil, nil, bad("group %d hook %d is not an object", gi, hi)
					}

					hash, err := CodexHookHash(event, group["matcher"], handler)
					if err != nil {
						return nil, nil, bad("group %d hook %d: %v", gi, hi, err)
					}

					// enabled as well: a lower layer (the user's config.toml, the profile) may switch the same key
					// off, and its enabled=false would outlive a state that only trusts the hook.
					state[CodexHookKey(CodexHookSource, event, at, hi)] = map[string]any{"trusted_hash": hash, "enabled": true}
				}

				have = append(have, group)
			}

			events[event] = have
		}
	}

	return events, state, nil
}

// readGlobalHooks are the state keys of every hook a Codex home gives a thread from outside its kit: each handler of
// its hooks.json and of its config.toml's [hooks], keyed as Codex keys them, under the home as named and, when that is
// a link or not its real path, under its real path too (Codex resolves a CODEX_HOME it is given, not the ~/.codex it
// falls back to); then every other key its config.toml's [hooks.state] names (stateHookKeys). A file that is not there
// gives nothing; one that cannot be read or is not the shape Codex reads is an error: a kit role does not start with
// hooks it cannot switch off.
func readGlobalHooks(home string, config map[string]any) ([]string, error) {
	homes := []string{home}
	if real, err := filepath.EvalSymlinks(home); err == nil && real != home {
		homes = append(homes, real)
	}

	path := filepath.Join(home, "hooks.json")

	var keys []string

	raw, err := os.ReadFile(path)

	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("codex hooks %s: %w", path, err)
	default:
		var file struct {
			Hooks map[string]any `json:"hooks"`
		}

		if err := json.Unmarshal(raw, &file); err != nil {
			return nil, fmt.Errorf("codex hooks %s: not a hooks file: %w", path, err)
		}

		for _, h := range homes {
			k, err := globalHookKeys(filepath.Join(h, "hooks.json"), file.Hooks)
			if err != nil {
				return nil, fmt.Errorf("codex hooks %s: %w", path, err)
			}

			keys = append(keys, k...)
		}
	}

	if hooks, ok := config["hooks"]; ok {
		table, ok := hooks.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("codex config %s: hooks is not a table", filepath.Join(home, "config.toml"))
		}

		events := maps.Clone(table)
		delete(events, "state")

		for _, h := range homes {
			k, err := globalHookKeys(filepath.Join(h, "config.toml"), events)
			if err != nil {
				return nil, fmt.Errorf("codex config %s: hooks: %w", filepath.Join(home, "config.toml"), err)
			}

			keys = append(keys, k...)
		}

		more, err := stateHookKeys(homes, table["state"])
		if err != nil {
			return nil, fmt.Errorf("codex config %s: hooks.state: %w", filepath.Join(home, "config.toml"), err)
		}

		for _, k := range more {
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}

	return keys, nil
}

// stateHookKeys are the keys of the user's hooks.state (state, config.toml's [hooks.state]) a kit role's thread
// switches off besides the hooks present at its start, in name order: Codex reads hooks.json afresh at each thread
// start, resume and hook refresh, and runs a hook it finds at a key the state already trusts (one left by a removed
// hook, its declaration the same), so every key is switched off but the thread's own (the session flags, where the
// profile's and the kit's hooks are) and a repo's .codex/hooks.json or .codex/config.toml (a project's hooks stay on,
// as its AGENTS.md does), its .codex not the home (homes, as named and real). Only a trusted key can run, and the
// state is the user's: so no hook from outside the kit and the repo runs, whenever it was added.
func stateHookKeys(homes []string, state any) ([]string, error) {
	if state == nil {
		return nil, nil
	}

	table, ok := state.(map[string]any)
	if !ok {
		return nil, errors.New("not a table")
	}

	var keys []string

	// Codex trims a state key of white space and drops an empty one before it reads it: so is it judged and written
	// here, or a padded repo or session-flags key would switch off the hook it trims onto.
	for _, raw := range slices.Sorted(maps.Keys(table)) {
		key := strings.TrimSpace(raw)
		if key == "" || strings.HasPrefix(key, CodexHookSource+":") || projectHookKey(homes, key) ||
			slices.Contains(keys, key) {
			continue
		}

		keys = append(keys, key)
	}

	slices.Sort(keys)

	return keys, nil
}

// projectHookKey says whether key (<source>:<event>:<group>:<handler>) is a hook of a repo's own: its source a
// hooks.json or config.toml in a .codex folder that is not one of homes.
func projectHookKey(homes []string, key string) bool {
	source := key
	for range 3 {
		i := strings.LastIndexByte(source, ':')
		if i < 0 {
			return false
		}

		source = source[:i]
	}

	dir, file := filepath.Split(source)
	dir = filepath.Clean(dir)

	return (file == "hooks.json" || file == "config.toml") && filepath.Base(dir) == ".codex" &&
		filepath.IsAbs(dir) && !slices.ContainsFunc(homes, func(h string) bool { return filepath.Clean(h) == dir })
}

// globalHookKeys are the state keys of every handler in events (event: list of groups, each with its hooks list), its
// source the file they are in: every event, as Codex may know one zmina does not.
func globalHookKeys(source string, events map[string]any) ([]string, error) {
	var keys []string

	for _, event := range slices.Sorted(maps.Keys(events)) {
		groups, ok := asList(events[event])
		if !ok {
			return nil, fmt.Errorf("%s is not a list of hook groups", event)
		}

		for gi, g := range groups {
			group, ok := g.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s: group %d is not an object", event, gi)
			}

			handlers, ok := asList(group["hooks"])
			if !ok && group["hooks"] != nil {
				return nil, fmt.Errorf("%s: group %d: hooks is not a list", event, gi)
			}

			for hi := range handlers {
				keys = append(keys, CodexHookKey(source, event, gi, hi))
			}
		}
	}

	return keys, nil
}

// asList is v as a list, from JSON ([]any) or TOML (an array of tables).
func asList(v any) ([]any, bool) {
	switch x := v.(type) {
	case []any:
		return x, true
	case []map[string]any:
		out := make([]any, len(x))
		for i, m := range x {
			out[i] = m
		}

		return out, true
	}

	return nil, false
}
