package worktree

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// AgentSkills is where Codex finds a dir's own skills, below the dir it runs in: a Codex role's kit skills are linked
// there one by one.
const AgentSkills = ".agents/skills"

// The lines around zmina's block in a repo's info/exclude: its lines are zmina's, every line outside it someone else's.
const (
	excludeBegin = "# >>> zmina: kit skills linked into .agents/skills (zmina only adds lines here)"
	excludeEnd   = "# <<< zmina"
)

// Linked is what LinkSkills did in a dir.
type Linked struct {
	// Added are the skills it linked, Removed the links of zmina's it took away, in name order.
	Added, Removed []string
	// Kept are the skills of the kit the dir holds an entry of its own for (a folder, a file, a link zmina did not
	// make): that entry wins and is left as it is.
	Kept []string
	// Exclude is the info/exclude file whose block holds the links' lines; empty for a dir outside git.
	Exclude string
}

// LinkSkills makes dir/.agents/skills/<name> a link to skills[name] for every name, each target under owned (the
// crew's kits/), so that a Codex session started in dir finds the kit's skills and only them. A link there whose target
// is under owned is zmina's: one the kit no longer names, or that points elsewhere, is removed or replaced; every other
// entry is never touched, and one with a kit skill's name wins over it (Kept). In a git checkout each link's path goes
// first into zmina's block of the repo's common info/exclude (ExcludeSkills), so git status stays clean in every
// worktree of the repo; outside git the links are made all the same. With no skills, only zmina's stale links go:
// nothing is created.
func LinkSkills(dir, owned string, skills map[string]string) (Linked, error) {
	var l Linked

	at := filepath.Join(dir, AgentSkills)

	entries, err := os.ReadDir(at)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return l, fmt.Errorf("%s: %w", at, err)
	}

	var want []string

	for _, e := range entries {
		name := e.Name()
		path := filepath.Join(at, name)

		target, ours := ZminaLink(path, owned)
		_, named := skills[name]

		switch {
		case !ours && named:
			l.Kept = append(l.Kept, name)
		case ours && (!named || target != skills[name]):
			if err := os.Remove(path); err != nil {
				return l, fmt.Errorf("%s: %w", path, err)
			}

			if !named {
				l.Removed = append(l.Removed, name)
			}
		}
	}

	for _, name := range slices.Sorted(maps.Keys(skills)) {
		if !slices.Contains(l.Kept, name) {
			want = append(want, name)
		}
	}

	if len(want) == 0 {
		return l, nil
	}

	if l.Exclude, err = ExcludeSkills(dir, want); err != nil {
		return l, err
	}

	if err := os.MkdirAll(at, 0o755); err != nil {
		return l, err
	}

	for _, name := range want {
		path := filepath.Join(at, name)
		if target, ok := ZminaLink(path, owned); ok && target == skills[name] {
			continue
		}

		if err := os.Symlink(skills[name], path); err != nil {
			return l, fmt.Errorf("%s: %w", path, err)
		}

		l.Added = append(l.Added, name)
	}

	return l, nil
}

// ZminaLink says whether path is a link zmina made for a kit skill, one whose target is under owned, and gives that
// target.
func ZminaLink(path, owned string) (string, bool) {
	st, err := os.Lstat(path)
	if err != nil || st.Mode()&fs.ModeSymlink == 0 {
		return "", false
	}

	target, err := os.Readlink(path)
	if err != nil || !filepath.IsAbs(target) {
		return "", false
	}

	rel, err := filepath.Rel(filepath.Clean(owned), filepath.Clean(target))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}

	return target, true
}

// ForeignSkills are the names of skills an entry of dir's own holds in dir/.agents/skills (anything but a link zmina
// made, its target under owned): there the dir's own entry wins over the kit's skill.
func ForeignSkills(dir, owned string, names []string) []string {
	var out []string

	for _, name := range names {
		path := filepath.Join(dir, AgentSkills, name)
		if _, err := os.Lstat(path); err != nil {
			continue
		}

		if _, ours := ZminaLink(path, owned); !ours {
			out = append(out, name)
		}
	}

	return out
}

// ExcludeSkills adds the lines /<prefix>.agents/skills/<name> for names to zmina's block of the info/exclude in the
// common dir of the repo dir is in, prefix being dir's path below its checkout's top: the file is the repo's, shared by
// all its worktrees, so zmina keeps its lines in one marked block, adds a line only when the block lacks it, never
// removes one (another worktree may need it) and never touches a line outside the block. The file is written only when
// a line is added, whole, beside it and moved in place. It gives the file; empty, with nothing written, for a dir
// outside git.
func ExcludeSkills(dir string, names []string) (string, error) {
	out, err := git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir", "--show-prefix")
	if err != nil {
		if strings.Contains(err.Error(), "not a git repository") {
			return "", nil
		}

		return "", fmt.Errorf("%s: the repo's info/exclude: %w", dir, err)
	}

	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	common, prefix := strings.TrimSpace(lines[0]), ""

	if len(lines) > 1 {
		prefix = strings.TrimSpace(lines[1])
	}

	file := filepath.Join(common, "info", "exclude")

	want := make([]string, 0, len(names))
	for _, n := range names {
		want = append(want, "/"+excludeEscape(prefix)+AgentSkills+"/"+n)
	}

	raw, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s: %w", file, err)
	}

	text, changed := withBlock(string(raw), want)
	if !changed {
		return file, nil
	}

	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return "", err
	}

	tmp, err := os.CreateTemp(filepath.Dir(file), ".exclude.zmina-")
	if err != nil {
		return "", err
	}

	if _, err := tmp.WriteString(text); err != nil {
		return "", errors.Join(err, tmp.Close(), os.Remove(tmp.Name()))
	}

	if err := tmp.Chmod(0o644); err != nil {
		return "", errors.Join(err, tmp.Close(), os.Remove(tmp.Name()))
	}

	if err := tmp.Close(); err != nil {
		return "", errors.Join(err, os.Remove(tmp.Name()))
	}

	if err := os.Rename(tmp.Name(), file); err != nil {
		return "", errors.Join(err, os.Remove(tmp.Name()))
	}

	return file, nil
}

// excludeEscape is a dir's path below its checkout's top (ending in /) as a gitignore line matches it literally: its
// wildcards and backslashes escaped.
func excludeEscape(path string) string {
	var b strings.Builder

	for _, r := range path {
		if strings.ContainsRune(`\*?[`, r) {
			b.WriteByte('\\')
		}

		b.WriteRune(r)
	}

	return b.String()
}

// withBlock is text with every line of want in zmina's block, added before its end in want's order (the block
// appended, with no block yet), and whether it added any. Lines outside the block stay as they are.
func withBlock(text string, want []string) (string, bool) {
	var lines []string

	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)

	for sc.Scan() {
		lines = append(lines, sc.Text())
	}

	begin, end := -1, -1

	for i, line := range lines {
		if begin < 0 && line == excludeBegin {
			begin = i
		} else if begin >= 0 && line == excludeEnd {
			end = i

			break
		}
	}

	var held []string
	if begin >= 0 && end > begin {
		held = lines[begin+1 : end]
	}

	var add []string

	for _, w := range want {
		if !slices.Contains(held, w) && !slices.Contains(add, w) {
			add = append(add, w)
		}
	}

	if len(add) == 0 {
		return text, false
	}

	var out []string

	if begin >= 0 && end > begin {
		out = slices.Concat(lines[:end], add, lines[end:])
	} else {
		out = slices.Concat(lines, []string{excludeBegin}, add, []string{excludeEnd})
	}

	return strings.Join(out, "\n") + "\n", true
}
