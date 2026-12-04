package kit

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// The release probe: one print-mode turn of Claude Code (claude -p --output-format stream-json) with a role's kit,
// whose init message lists the skills, subagents, slash commands, plugins and MCP servers the session was given. A kit role must see
// its kit, Claude Code's built-ins and nothing of the namespace's own set. That --setting-sources project,local keeps
// the namespace's skills, subagents, commands and plugins out is Claude Code's behaviour, not its documented interface, so each
// release is probed before a kit crew is called healthy on it.

// Init is what the init message of a stream-json run lists.
type Init struct {
	// Version is the Claude Code release that ran (claude_code_version).
	Version string   `json:"claude_code_version"`
	Skills  []string `json:"skills"`
	Agents  []string `json:"agents"`
	// SlashCommands are every name the session answers to after a slash: built-in commands, skills, and the commands
	// of the config dir (commands/<name>.md, a nested one as <folder>:<name>), which it lists here only.
	SlashCommands []string    `json:"slash_commands"`
	Plugins       []Plugin    `json:"plugins"`
	MCPServers    []MCPServer `json:"mcp_servers"`
}

// Plugin is one plugin the session loaded: a built-in one has the path builtin and a source ending in @builtin.
type Plugin struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Source string `json:"source"`
}

// builtin says whether the plugin is one Claude Code carries itself.
func (p Plugin) builtin() bool { return p.Path == "builtin" || strings.HasSuffix(p.Source, "@builtin") }

// MCPServer is one MCP server the session was given.
type MCPServer struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// Turn is how the run's one turn ended (its result message).
type Turn struct {
	// Seen says a result message was there.
	Seen    bool   `json:"seen"`
	IsError bool   `json:"is_error"`
	Subtype string `json:"subtype"`
	Result  string `json:"result"`
}

// ReadStream finds the init message and the result in the output of a stream-json run. No init message is an error:
// the run did not start a session.
func ReadStream(raw []byte) (Init, Turn, error) {
	var (
		got      Init
		turn     Turn
		seenInit bool
	)

	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)

	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}

		var head struct {
			Type    string `json:"type"`
			Subtype string `json:"subtype"`
		}
		if json.Unmarshal(line, &head) != nil {
			continue
		}

		switch {
		case head.Type == "system" && head.Subtype == "init" && !seenInit:
			if err := json.Unmarshal(line, &got); err != nil {
				return Init{}, Turn{}, fmt.Errorf("the init message does not read: %w", err)
			}

			seenInit = true
		case head.Type == "result":
			turn = Turn{Seen: true}
			_ = json.Unmarshal(line, &turn)
			turn.Seen = true
		}
	}

	if err := sc.Err(); err != nil {
		return Init{}, Turn{}, err
	}

	if !seenInit {
		return Init{}, turn, errors.New("no init message in its output")
	}

	return got, turn, nil
}

// Expect is what a kit role's session must list, and what it must not.
type Expect struct {
	// Dir is the kit's plugin dir as passed to --plugin-dir: the plugin named kit must be loaded from it.
	Dir string
	// Skills and Agents are the kit's names; the session lists them as kit:<name>.
	Skills []string
	Agents []string
	// MCPServers are the servers the kit's MCP files name: the only ones the session may start.
	MCPServers []string
	// Namespace is what the crew's namespace holds itself, none of which a kit role may list unless its kit gives it.
	Namespace Held
	// Baseline is what a session of the release lists in an empty config dir, with no login: Claude Code's own skills,
	// subagents and commands, which a namespace entry of the same name does not prove leaked. Nil when it could not be read: a
	// name the namespace and Claude Code share is then a failure, as nothing tells the two apart.
	Baseline *Seen
}

// ExpectOf is what a session started on k, built in dir, must list, with ns the namespace's own set and base the
// release's own (nil when unknown). A kit whose MCP files do not read expects no server.
func ExpectOf(k Kit, dir string, ns Held, base *Seen) Expect {
	e := Expect{Dir: dir, Namespace: ns, Baseline: base}

	if servers, err := k.MCP(); err == nil {
		e.MCPServers = slices.Sorted(maps.Keys(servers))
	}

	for _, en := range k.Of(Skills) {
		e.Skills = append(e.Skills, en.Name)
	}

	for _, en := range k.Of(Agents) {
		e.Agents = append(e.Agents, en.Name)
	}

	return e
}

// Held is the skills, subagents and commands a namespace (CLAUDE_CONFIG_DIR) holds itself, by the names a session
// lists them under: a skill's folder and the name its SKILL.md gives; a subagent's file and its name, in agents/ or
// any folder under it; a command's path under commands/ without .md, its folders joined by ':' (sub/x.md is sub:x),
// each path a link gives it.
type Held struct {
	Skills   []string `json:"skills,omitempty"`
	Agents   []string `json:"agents,omitempty"`
	Commands []string `json:"commands,omitempty"`
}

// ReadNamespace lists what the namespace dir holds in skills/, commands/ and agents/ (commands and subagents at any
// depth, as Claude Code finds them, while a skill is only a folder right under skills/). A folder that is not there
// holds nothing.
func ReadNamespace(dir string) (Held, error) {
	var ns Held

	skills, err := os.ReadDir(filepath.Join(dir, Skills))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return ns, err
	}

	for _, d := range skills {
		file := filepath.Join(dir, Skills, d.Name(), "SKILL.md")
		if st, err := os.Stat(file); err != nil || !st.Mode().IsRegular() {
			continue
		}

		ns.Skills = addName(ns.Skills, d.Name(), frontName(file))
	}

	commandDir := filepath.Join(dir, "commands")

	commands, err := mdFiles(commandDir, map[string]bool{})
	if err != nil {
		return ns, err
	}

	for _, file := range commands {
		rel, err := filepath.Rel(commandDir, file)
		if err != nil {
			continue
		}

		ns.Commands = addName(ns.Commands, strings.ReplaceAll(strings.TrimSuffix(rel, ".md"), string(filepath.Separator), ":"))
	}

	agents, err := mdFiles(filepath.Join(dir, Agents), map[string]bool{})
	if err != nil {
		return ns, err
	}

	for _, file := range agents {
		name := strings.TrimSuffix(filepath.Base(file), ".md")
		ns.Agents = addName(ns.Agents, name, frontName(file))
	}

	return ns, nil
}

// mdFiles lists the .md files under dir at any depth, as Claude Code finds subagents and commands: in subfolders,
// hidden ones too, through links to folders and files, each by every path through dir it is found at. A folder two
// paths reach (a link beside the folder it names) is read on each, as which of its names Claude Code lists is its own
// choice; a link to a folder above it (above holds the real folders of the path read now) ends there. A folder or
// link that is not there holds nothing.
func mdFiles(dir string, above map[string]bool) ([]string, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	if above[resolved] {
		return nil, nil
	}

	above[resolved] = true
	defer delete(above, resolved)

	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var files []string

	for _, d := range entries {
		path := filepath.Join(dir, d.Name())

		st, err := os.Stat(path)
		if err != nil {
			continue
		}

		switch {
		case st.IsDir():
			sub, err := mdFiles(path, above)
			if err != nil {
				return nil, err
			}

			files = append(files, sub...)
		case st.Mode().IsRegular() && strings.HasSuffix(d.Name(), ".md"):
			files = append(files, path)
		}
	}

	return files, nil
}

// addName adds each non-empty name not in list yet.
func addName(list []string, names ...string) []string {
	for _, n := range names {
		if n != "" && !slices.Contains(list, n) {
			list = append(list, n)
		}
	}

	return list
}

// frontName is the name: a markdown file's front matter gives, empty when it gives none.
func frontName(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}

	lines := strings.Split(string(raw), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return ""
	}

	for _, l := range lines[1:] {
		l = strings.TrimSpace(l)
		if l == "---" {
			break
		}

		if v, ok := strings.CutPrefix(l, "name:"); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}

	return ""
}

// Seen is what a probe found besides the kit: the built-ins of the release, kept so that a later release's can be
// compared with them.
type Seen struct {
	Skills []string `json:"skills,omitempty"`
	Agents []string `json:"agents,omitempty"`
	// Commands are the slash commands listed that are not skills too: the built-in commands.
	Commands []string `json:"commands,omitempty"`
	Plugins  []string `json:"plugins,omitempty"`
	// Shadowed are the built-ins listed that the namespace holds an entry of the same name for too: the baseline
	// shows Claude Code lists them itself, so they prove nothing leaked (kind:name).
	Shadowed []string `json:"shadowed,omitempty"`
}

// Compare lists what is wrong with a kit role's session: an entry of the kit it lacks, and anything it lists that
// neither the kit nor Claude Code itself gives (another plugin, a skill, subagent or command of the namespace, an MCP
// server the kit does not name). A name the namespace holds that the baseline lists too is Claude Code's own, kept in
// Seen.Shadowed. Seen are the built-ins it listed.
func Compare(got Init, want Expect) ([]string, Seen) {
	var (
		problems []string
		seen     Seen
		kitFound bool
	)

	builtinPlugins := map[string]bool{}

	for _, p := range got.Plugins {
		switch {
		case p.Name == PluginName && filepath.Clean(p.Path) == filepath.Clean(want.Dir):
			kitFound = true
		case p.builtin():
			builtinPlugins[p.Name] = true
			seen.Plugins = append(seen.Plugins, p.Name)
		default:
			problems = append(problems, fmt.Sprintf("plugin %s (%s, %s): not the kit's", p.Name, p.Source, p.Path))
		}
	}

	if !kitFound {
		problems = append(problems, fmt.Sprintf("plugin %s: not loaded from %s", PluginName, want.Dir))
	}

	check := func(kind string, listed, own, namespace, baseline []string) []string {
		var builtins []string

		for _, s := range listed {
			prefix, name, prefixed := strings.Cut(s, ":")

			switch {
			case prefixed && prefix == PluginName && slices.Contains(own, name):
			case prefixed && prefix == PluginName:
				problems = append(problems, fmt.Sprintf("%s %s: the kit does not name it", kind, s))
			case prefixed && builtinPlugins[prefix]:
				builtins = append(builtins, s)
			case prefixed:
				problems = append(problems, fmt.Sprintf("%s %s: from plugin %s, not the kit", kind, s, prefix))
			case slices.Contains(namespace, s) && want.Baseline != nil && slices.Contains(baseline, s):
				builtins = append(builtins, s)
				seen.Shadowed = append(seen.Shadowed, kind+":"+s)
			case slices.Contains(namespace, s) && want.Baseline == nil:
				problems = append(problems, fmt.Sprintf("%s %s: the namespace's own (or a built-in of its name: no "+
					"baseline to tell)", kind, s))
			case slices.Contains(namespace, s):
				problems = append(problems, fmt.Sprintf("%s %s: the namespace's own", kind, s))
			default:
				builtins = append(builtins, s)
			}
		}

		for _, name := range own {
			if !slices.Contains(listed, PluginName+":"+name) {
				problems = append(problems, fmt.Sprintf("%s %s:%s: the kit names it, the session does not list it", kind,
					PluginName, name))
			}
		}

		return builtins
	}

	var base Seen
	if want.Baseline != nil {
		base = *want.Baseline
	}

	seen.Skills = check("skill", got.Skills, want.Skills, want.Namespace.Skills, base.Skills)
	seen.Agents = check("agent", got.Agents, want.Agents, want.Namespace.Agents, base.Agents)

	// A command of the namespace is listed only among the slash commands, a nested one as <folder>:<name>: kit:<name>
	// of a kit skill is the kit's. Skills are listed there too, and are checked above.
	for _, s := range got.SlashCommands {
		prefix, name, prefixed := strings.Cut(s, ":")

		switch {
		case prefixed && prefix == PluginName && slices.Contains(want.Skills, name):
		case slices.Contains(want.Namespace.Commands, s) && want.Baseline != nil &&
			(slices.Contains(base.Commands, s) || slices.Contains(base.Skills, s)):
			if !slices.Contains(got.Skills, s) {
				seen.Commands = append(seen.Commands, s)
			}

			seen.Shadowed = append(seen.Shadowed, "command:"+s)
		case slices.Contains(want.Namespace.Commands, s) && want.Baseline == nil:
			problems = append(problems, fmt.Sprintf("command %s: the namespace's own (or a built-in of its name: no "+
				"baseline to tell)", s))
		case slices.Contains(want.Namespace.Commands, s):
			problems = append(problems, fmt.Sprintf("command %s: the namespace's own", s))
		case slices.Contains(got.Skills, s):
		default:
			seen.Commands = append(seen.Commands, s)
		}
	}

	for _, m := range got.MCPServers {
		if !slices.Contains(want.MCPServers, m.Name) {
			problems = append(problems, fmt.Sprintf("MCP server %s: not the kit's", m.Name))
		}
	}

	return problems, seen
}

// Probe is one role's probe on a release.
type Probe struct {
	At time.Time `json:"at"`
	OK bool      `json:"ok"`
	// Problems are what Compare found; empty when it passed.
	Problems []string `json:"problems,omitempty"`
	// Kit is what the kit gave: its skills and subagents.
	Kit Seen `json:"kit"`
	// Builtins are what Claude Code gave itself.
	Builtins Seen `json:"builtins"`
	// Baseline says the release's own set was read in an empty config dir, to tell a built-in from a namespace entry
	// of the same name.
	Baseline bool `json:"baseline"`
}

// Record is what the probes found on one release, role by role: the file zmina kit probe writes under the crew's
// kits/ and zmina doctor reads.
type Record struct {
	Engine  string           `json:"engine"`
	Release string           `json:"release"`
	Roles   map[string]Probe `json:"roles"`
}

// ReadRecord reads the record at path; a file that is not there is no record and no error.
func ReadRecord(path string) (*Record, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var r Record
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	return &r, nil
}

// UpdateRecord puts one role's probe into the record at path, under an exclusive lock on path.lock held from its
// read to its write: probes that end at once each keep their role's verdict. A record that does not read is begun
// afresh.
func UpdateRecord(path, engine, release, role string, p Probe) error {
	if err := fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()

	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("lock %s: %w", lock.Name(), err)
	}
	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) }()

	rec, err := ReadRecord(path)
	if err != nil || rec == nil {
		rec = &Record{Engine: engine, Release: release}
	}

	if rec.Roles == nil {
		rec.Roles = map[string]Probe{}
	}

	rec.Roles[role] = p

	return rec.Save(path)
}

// Save writes the record at path whole, its folder made when missing.
func (r *Record) Save(path string) error {
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}

	if err := fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(path, append(raw, '\n'), 0o600)
}
