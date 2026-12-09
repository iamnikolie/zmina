// Package kit resolves a role's kit: the skills, subagents, rules, hooks, MCP servers and settings a role is given by
// name, each looked up in the folders the crew file names (kit_from), the first folder that holds it winning; builds a
// role's kit dir; and compares what a session started on a kit lists with what it must (the release probe). It knows no
// crew file, state or clock.
package kit

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The kinds of entry a kit names, in the order they are listed.
const (
	Skills   = "skills"
	Agents   = "agents"
	Rules    = "rules"
	Hooks    = "hooks"
	MCP      = "mcp"
	Settings = "settings"
)

// Kinds are every kind, in the order they are listed.
var Kinds = []string{Skills, Agents, Rules, Hooks, MCP, Settings}

// Namespace is the word in kit_from that names the crew's namespace (its CLAUDE_CONFIG_DIR): its skills/ and agents/
// are read as files, so a skill rendered there globally is reused without a copy. Nothing else is looked up in it.
const Namespace = "namespace"

// namespaceKinds are the kinds looked up in the namespace.
var namespaceKinds = []string{Skills, Agents}

// Names is what a kit names, kind by kind (the crew file's kit: and kit_base:).
type Names struct {
	Skills   []string `yaml:"skills"   json:"skills,omitempty"`
	Agents   []string `yaml:"agents"   json:"agents,omitempty"`
	Rules    []string `yaml:"rules"    json:"rules,omitempty"`
	Hooks    []string `yaml:"hooks"    json:"hooks,omitempty"`
	MCP      []string `yaml:"mcp"      json:"mcp,omitempty"`
	Settings []string `yaml:"settings" json:"settings,omitempty"`
}

// Of is the names of one kind.
func (n Names) Of(kind string) []string {
	switch kind {
	case Skills:
		return n.Skills
	case Agents:
		return n.Agents
	case Rules:
		return n.Rules
	case Hooks:
		return n.Hooks
	case MCP:
		return n.MCP
	case Settings:
		return n.Settings
	}

	return nil
}

func (n *Names) set(kind string, names []string) {
	switch kind {
	case Skills:
		n.Skills = names
	case Agents:
		n.Agents = names
	case Rules:
		n.Rules = names
	case Hooks:
		n.Hooks = names
	case MCP:
		n.MCP = names
	case Settings:
		n.Settings = names
	}
}

// Merge is base's names then own's, kind by kind, each name once: what a kit role gets with kit_base.
func Merge(base, own Names) Names {
	var out Names

	for _, kind := range Kinds {
		var names []string

		for _, n := range slices.Concat(base.Of(kind), own.Of(kind)) {
			if !slices.Contains(names, n) {
				names = append(names, n)
			}
		}

		out.set(kind, names)
	}

	return out
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Check refuses a name that is not a plain one (a letter or digit, then letters, digits, '.', '_', '-'; no path) and one
// listed twice in its kind. Where says where the names stand (kit, kit_base) for the message.
func (n Names) Check(where string) error {
	for _, kind := range Kinds {
		seen := map[string]bool{}

		for _, name := range n.Of(kind) {
			switch {
			case !nameRe.MatchString(name):
				return fmt.Errorf("%s.%s %q: a plain name (a letter or digit, then letters, digits, '.', '_', '-'), no path", where, kind, name)
			case seen[name]:
				return fmt.Errorf("%s.%s: %s is listed twice", where, kind, name)
			}

			seen[name] = true
		}
	}

	return nil
}

// Root is one folder of kit_from.
type Root struct {
	// As is how the crew file wrote it (a path, or the word namespace).
	As string `json:"as"`
	// Dir is the folder, made absolute.
	Dir string `json:"dir"`
	// Namespace marks the crew's namespace: only its skills/ and agents/ are looked up.
	Namespace bool `json:"namespace,omitempty"`
}

// Holds says whether entries of kind are looked up in the root.
func (r Root) Holds(kind string) bool { return !r.Namespace || slices.Contains(namespaceKinds, kind) }

// Path is where an entry of kind named name sits in the root for a Claude role: a skill is its folder, every other
// kind one file.
func (r Root) Path(kind, name string) string { return r.path(kind, name, false) }

// path is Path for a Claude role or, with codex, a Codex one: its subagent is a Codex agent file, agents/<name>.toml.
func (r Root) path(kind, name string, codex bool) string {
	switch {
	case kind == Skills:
		return filepath.Join(r.Dir, Skills, name)
	case kind == Agents && codex:
		return filepath.Join(r.Dir, kind, name+".toml")
	case kind == Agents, kind == Rules:
		return filepath.Join(r.Dir, kind, name+".md")
	default:
		return filepath.Join(r.Dir, kind, name+".json")
	}
}

// has says whether the root holds the entry: a skill's folder with its SKILL.md, a regular file for the rest.
func (r Root) has(kind, name string, codex bool) bool {
	if !r.Holds(kind) {
		return false
	}

	p := r.path(kind, name, codex)
	if kind == Skills {
		p = filepath.Join(p, "SKILL.md")
	}

	st, err := os.Stat(p)

	return err == nil && st.Mode().IsRegular()
}

// Entry is one name of a kit found in a root.
type Entry struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Path is the entry in the root that won (a skill's folder, else its file).
	Path string `json:"path"`
	// From is the winning root as the crew file wrote it.
	From string `json:"from"`
	// Also are the later roots that hold the same name too, as written: the clash doctor reports.
	Also []string `json:"also,omitempty"`
}

// Missing is a name of a kit found in no root.
type Missing struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// The runtimes a kit is resolved for besides Claude's (Kit.Runtime empty): the crew file's runtime: words.
const (
	RuntimeCodex       = "codex"
	RuntimeAntigravity = "antigravity"
)

// Kit is a role's kit resolved.
type Kit struct {
	Entries []Entry   `json:"entries"`
	Missing []Missing `json:"missing,omitempty"`
	// Runtime is the runtime the kit is built for: empty for a Claude role (a plugin dir), RuntimeCodex (its
	// subagents are agents/<name>.toml, and it goes into the thread config) or RuntimeAntigravity (its bridge's
	// session config).
	Runtime string `json:"runtime,omitempty"`
}

// codex says the kit is a Codex role's.
func (k Kit) codex() bool { return k.Runtime == RuntimeCodex }

// Resolve looks every name up in roots, in their order: the first root that holds a name gives it, and the later ones
// that hold it too are kept in Also. A name no root holds is Missing.
func Resolve(roots []Root, want Names) Kit { return resolve(roots, want, "") }

// ResolveCodex is Resolve for a Codex role: a subagent is looked up as agents/<name>.toml, Codex's own agent file.
func ResolveCodex(roots []Root, want Names) Kit { return resolve(roots, want, RuntimeCodex) }

func resolve(roots []Root, want Names, runtime string) Kit {
	k := Kit{Runtime: runtime}
	codex := k.codex()

	for _, kind := range Kinds {
		for _, name := range want.Of(kind) {
			var e *Entry

			for _, r := range roots {
				if !r.has(kind, name, codex) {
					continue
				}

				if e == nil {
					e = &Entry{Kind: kind, Name: name, Path: r.path(kind, name, codex), From: r.As}
				} else {
					e.Also = append(e.Also, r.As)
				}
			}

			if e == nil {
				k.Missing = append(k.Missing, Missing{Kind: kind, Name: name})
			} else {
				k.Entries = append(k.Entries, *e)
			}
		}
	}

	return k
}

// Of is the entries of one kind.
func (k Kit) Of(kind string) []Entry {
	var out []Entry

	for _, e := range k.Entries {
		if e.Kind == kind {
			out = append(out, e)
		}
	}

	return out
}

// Clashes are the entries more than one root holds.
func (k Kit) Clashes() []Entry {
	var out []Entry

	for _, e := range k.Entries {
		if len(e.Also) > 0 {
			out = append(out, e)
		}
	}

	return out
}

// Err names the first missing entry, nil when there is none.
func (k Kit) Err(roots []Root) error {
	if len(k.Missing) == 0 {
		return nil
	}

	m := k.Missing[0]

	var where []string

	for _, r := range roots {
		if r.Holds(m.Kind) {
			where = append(where, r.As)
		}
	}

	more := ""
	if n := len(k.Missing) - 1; n > 0 {
		more = fmt.Sprintf(" (and %d more)", n)
	}

	if len(where) == 0 {
		return fmt.Errorf("kit %s %s: no folder of kit_from holds %s%s", m.Kind, m.Name, m.Kind, more)
	}

	return fmt.Errorf("kit %s %s: in none of kit_from (%s)%s", m.Kind, m.Name, strings.Join(where, ", "), more)
}

// The files a role's kit dir holds besides its plugin's skills/ and agents/.
const (
	// RulesFile is the role's rules joined, appended to its system prompt.
	RulesFile = "rules.md"
	// MCPFile is the role's MCP servers joined, the only ones it starts with.
	MCPFile = "mcp.json"
)

// Flags are the claude flags a Claude role with a kit starts with, its kit built in dir: no user or namespace settings
// (project and local ones stay), the kit as a plugin, its rules on the system prompt, and only its own MCP servers.
// zmina's --settings goes beside them, carrying the kit's settings.
func (k Kit) Flags(dir string) []string {
	argv := []string{
		"--setting-sources", "project,local",
		"--plugin-dir", dir,
		"--append-system-prompt-file", filepath.Join(dir, RulesFile),
		"--strict-mcp-config",
	}

	if len(k.Of(MCP)) > 0 {
		argv = append(argv, "--mcp-config", filepath.Join(dir, MCPFile))
	}

	return argv
}
