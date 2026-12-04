package kit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// What Codex's loader of a user skills root goes by (codex-rs/ext/skills, rust-v0.174.0): it walks the root breadth
// first, its entries in name order, to codexSkillDepth folders below it, following links to folders (each folder once,
// by its real path) but not links to files, not into dot folders, and stops at codexSkillDirs folders or
// codexSkillEntries entries; every SKILL.md it meets is a skill.
const (
	codexSkillFile    = "SKILL.md"
	codexSkillDepth   = 6
	codexSkillDirs    = 2000
	codexSkillEntries = 20000
)

// codexPluginManifests are where a folder's plugin manifest sits: a skill below a folder with one is named
// <plugin>:<name>.
var codexPluginManifests = []string{".codex-plugin/plugin.json", ".claude-plugin/plugin.json", ".cursor-plugin/plugin.json"}

// CodexSkill is a skill as Codex finds it: the name it gives it and its SKILL.md's real path, by which Codex tells one
// skill from another (a skill reached through two links, or from two roots, is one).
type CodexSkill struct {
	Name string `json:"name"`
	File string `json:"file"`
}

// skillNames are the names Codex gives the skills of a user skills root (codexSkills).
func skillNames(root string) ([]string, error) {
	skills, err := codexSkills(root)
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(skills))
	for _, s := range skills {
		names = append(names, s.Name)
	}

	return names, nil
}

// codexSkills are the skills of a skills root as Codex finds and names them: every SKILL.md its walk meets, by the name
// its front matter gives (else its folder's), with the plugin namespace a manifest above it gives, and its real path. A
// root that is not there gives nothing.
func codexSkills(root string) ([]CodexSkill, error) {
	files, pluginRoots, err := walkSkills(root)
	if err != nil {
		return nil, err
	}

	type skill struct{ found, real string }

	skills := make([]skill, 0, len(files))
	realOf := map[string]bool{} // the folders above the skills' real paths
	nsRoots := map[string]bool{}

	for _, f := range files {
		real, err := filepath.EvalSymlinks(f)
		if err != nil {
			real = f
		}

		skills = append(skills, skill{f, real})

		if real != f {
			nsRoots[filepath.Dir(real)] = true
		}

		for d := filepath.Dir(real); ; d = filepath.Dir(d) {
			realOf[d] = true
			if d == filepath.Dir(d) {
				break
			}
		}
	}

	ns := newNamespaces(root, pluginRoots, nsRoots, realOf)

	out := make([]CodexSkill, 0, len(skills))
	for _, s := range skills {
		out = append(out, CodexSkill{Name: ns.of(root, s.real).qualify(skillName(s.real)), File: s.real})
	}

	return out, nil
}

// walkSkills walks root as Codex's loader does: the SKILL.md files it meets, and the folders holding a plugin
// manifest's folder.
func walkSkills(root string) (files []string, pluginRoots map[string]bool, err error) {
	st, err := os.Stat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}

	if err != nil {
		return nil, nil, fmt.Errorf("codex skills %s: %w", root, err)
	}

	if !st.IsDir() {
		return nil, nil, nil
	}

	rootID, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, nil, fmt.Errorf("codex skills %s: %w", root, err)
	}

	type item struct {
		dir   string
		depth int
	}

	queue := []item{{root, 0}}
	visited := map[string]bool{rootID: true}
	dirs, entries := 1, 0
	pluginRoots = map[string]bool{}

	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]

		items, err := os.ReadDir(at.dir) // in name order, as Codex sorts them
		if err != nil {
			if at.dir == root {
				return nil, nil, fmt.Errorf("codex skills %s: %w", root, err)
			}

			continue
		}

		for _, it := range items {
			if entries == codexSkillEntries {
				return files, pluginRoots, nil
			}

			entries++

			path := filepath.Join(at.dir, it.Name())

			lst, err := os.Lstat(path)
			if err != nil {
				continue
			}

			st := lst
			if lst.Mode()&fs.ModeSymlink != 0 {
				if st, err = os.Stat(path); err != nil || !st.IsDir() {
					continue // a broken link, or a link to a file, Codex leaves out
				}
			}

			switch {
			case st.Mode().IsRegular():
				if it.Name() == codexSkillFile {
					files = append(files, path)
				}

				continue
			case !st.IsDir():
				continue
			}

			for _, m := range codexPluginManifests {
				if dir, _, _ := strings.Cut(m, "/"); it.Name() == dir {
					pluginRoots[at.dir] = true
				}
			}

			if at.depth >= codexSkillDepth || strings.HasPrefix(it.Name(), ".") {
				continue
			}

			id, err := filepath.EvalSymlinks(path)
			if err != nil || visited[id] {
				continue
			}

			visited[id] = true

			if dirs == codexSkillDirs {
				continue
			}

			dirs++

			queue = append(queue, item{path, at.depth + 1})
		}
	}

	return files, pluginRoots, nil
}

// namespace is the plugin a skill's name is qualified with: none for a plain skill.
type namespace struct {
	plugin string
	ok     bool
}

func (n namespace) qualify(name string) string {
	if !n.ok {
		return name
	}

	return n.plugin + ":" + name
}

// namespaces are the plugin namespaces of one root's skills, as Codex resolves them: a skill takes the namespace of
// the deepest folder above it that is a namespace root (a linked skill's real folder, its namespace that of the nearest
// manifest at or above it) or holds a manifest of its own, else the root's (the nearest manifest at or above the root).
type namespaces struct {
	inherited namespace
	nested    map[string]namespace
}

func newNamespaces(root string, pluginRoots, nsRoots, realOf map[string]bool) namespaces {
	n := namespaces{inherited: nearestManifest(root), nested: map[string]namespace{}}

	for r := range nsRoots {
		if r != root {
			n.nested[r] = nearestManifest(r)
		}
	}

	for r := range pluginRoots {
		if r == root || nsRoots[r] || !realOf[r] {
			continue
		}

		if p, ok := manifest(r); ok {
			n.nested[r] = namespace{p, true}
		}
	}

	return n
}

// of is the namespace of the skill whose real SKILL.md is path, found under root.
func (n namespaces) of(root, path string) namespace {
	underRoot := within(path, root)

	best, depth := n.inherited, -1

	for r, ns := range n.nested {
		if !within(path, r) || (underRoot && within(root, r)) {
			continue
		}

		if d := strings.Count(r, string(filepath.Separator)); d > depth {
			best, depth = ns, d
		}
	}

	return best
}

// within says path is dir or below it.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// nearestManifest is the namespace of the nearest folder at or above dir whose manifest gives one.
func nearestManifest(dir string) namespace {
	for d := dir; ; d = filepath.Dir(d) {
		if p, ok := manifest(d); ok {
			return namespace{p, true}
		}

		if d == filepath.Dir(d) {
			return namespace{}
		}
	}
}

// manifest is the plugin name the first manifest file directly below dir gives (its folder's name when that is
// blank); false when there is none or it does not read as a JSON object with a string name.
func manifest(dir string) (string, bool) {
	for _, m := range codexPluginManifests {
		p := filepath.Join(dir, filepath.FromSlash(m))

		if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
			continue
		}

		raw, err := os.ReadFile(p)
		if err != nil {
			return "", false
		}

		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return "", false
		}

		var name string
		if v, ok := obj["name"]; ok {
			if string(v) == "null" || json.Unmarshal(v, &name) != nil {
				return "", false
			}
		}

		if strings.TrimSpace(name) == "" {
			return filepath.Base(dir), true
		}

		return name, true
	}

	return "", false
}

// skillName is the name Codex gives the skill whose SKILL.md is file: its front matter's name: read as YAML (the
// prose Codex repairs, repaired), on one line, else its folder's. A file Codex would not load (no front matter, YAML
// that does not read) is named by its folder too: switching off a name no skill has is harmless.
func skillName(file string) string {
	fallback := oneLine(filepath.Base(filepath.Dir(file)))
	if fallback == "" {
		fallback = "skill"
	}

	raw, err := os.ReadFile(file)
	if err != nil {
		return fallback
	}

	front, ok := frontMatter(string(raw))
	if !ok {
		return fallback
	}

	var fm struct {
		Name *string `yaml:"name"`
	}

	if err := yaml.Unmarshal([]byte(front), &fm); err != nil {
		fixed, changed := repairFrontMatter(front)
		if !changed || yaml.Unmarshal([]byte(fixed), &fm) != nil {
			return fallback
		}
	}

	if fm.Name != nil {
		if n := oneLine(*fm.Name); n != "" {
			return n
		}
	}

	return fallback
}

// oneLine is s with its whitespace runs made one space and trimmed, as Codex puts a name on one line.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// frontMatter is the text between a first line --- and the next ---; false when there is none or it is empty.
func frontMatter(text string) (string, bool) {
	lines := strings.Split(text, "\n")
	if strings.HasSuffix(text, "\n") {
		lines = lines[:len(lines)-1]
	}

	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}

	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", false
	}

	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			if i == 1 {
				return "", false
			}

			return strings.Join(lines[1:i], "\n"), true
		}
	}

	return "", false
}

// repairFrontMatter quotes the plain values Codex quotes before its second try at YAML that does not read: a value
// holding ": " (prose like `description: Build for AWS: ECS`) or starting [, {, @ or ` without reading as YAML; a
// comment after it, quoted values and block scalars stay. False when it changed nothing.
func repairFrontMatter(front string) (string, bool) {
	changed := false
	block := -1 // the indent of the key of the block scalar being passed, -1 outside one

	var out []string

	for _, line := range strings.Split(front, "\n") {
		indent := len(line) - len(strings.TrimLeft(line, " "))

		if block >= 0 {
			if strings.TrimSpace(line) == "" || indent > block {
				out = append(out, line)

				continue
			}

			block = -1
		}

		key, value, found := strings.Cut(line, ":")
		if !found || strings.TrimSpace(key) == "" {
			out = append(out, line)

			continue
		}

		if r, _ := utf8.DecodeRuneInString(value); value != "" && !unicode.IsSpace(r) {
			out = append(out, line)

			continue
		}

		trimmed := strings.TrimLeftFunc(value, unicode.IsSpace)
		lead := value[:len(value)-len(trimmed)]
		scalar, comment := trimmed, ""

		for i, r := range trimmed {
			if r != '#' {
				continue
			}

			prev, _ := utf8.DecodeLastRuneInString(trimmed[:i])
			if i == 0 || unicode.IsSpace(prev) {
				start := len(strings.TrimRightFunc(trimmed[:i], unicode.IsSpace))
				scalar, comment = trimmed[:start], trimmed[start:]

				break
			}
		}

		scalar = strings.TrimRightFunc(scalar, unicode.IsSpace)
		if scalar == "" {
			out = append(out, line)

			continue
		}

		switch scalar[0] {
		case '|', '>':
			block = indent

			out = append(out, line)

			continue
		case '\'', '"':
			out = append(out, line)

			continue
		}

		colon := false

		for i, r := range scalar {
			if r != ':' {
				continue
			}

			if next, _ := utf8.DecodeRuneInString(scalar[i+1:]); i+1 < len(scalar) && unicode.IsSpace(next) {
				colon = true

				break
			}
		}

		var v any

		flowLike := strings.ContainsRune("[{@`", rune(scalar[0])) && yaml.Unmarshal([]byte(scalar), &v) != nil
		if !colon && !flowLike {
			out = append(out, line)

			continue
		}

		out = append(out, key+":"+lead+"'"+strings.ReplaceAll(scalar, "'", "''")+"'"+comment)
		changed = true
	}

	return strings.Join(out, "\n"), changed
}
