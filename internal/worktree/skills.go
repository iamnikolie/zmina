package worktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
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
// nothing is created. A dir whose .agents or .agents/skills is not a folder of its own (CheckSkillsFolder) is refused
// before anything is removed, added to info/exclude or linked; with no skills it is left as it is.
func LinkSkills(dir, owned string, skills map[string]string) (Linked, error) {
	var l Linked

	if err := CheckSkillsFolder(dir); err != nil {
		if len(skills) == 0 {
			return l, nil
		}

		return l, err
	}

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

	for _, p := range []string{filepath.Dir(at), at} {
		if err := os.Mkdir(p, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return l, err
		}
	}

	// Made since the first look, a link there would still carry the links out of dir.
	if err := CheckSkillsFolder(dir); err != nil {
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

// CheckSkillsFolder says whether dir's .agents and .agents/skills, where they are, are folders of dir's own: a link
// there (to a global skills folder, say) would carry zmina's links and its removals out of dir, and its lines in
// info/exclude would not match what git sees. The error names the link and its target, or the entry that is no folder.
func CheckSkillsFolder(dir string) error {
	for _, p := range []string{filepath.Join(dir, ".agents"), filepath.Join(dir, AgentSkills)} {
		st, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}

		if st.Mode()&fs.ModeSymlink != 0 {
			target, _ := os.Readlink(p)

			return fmt.Errorf("%s is a link to %s, not a folder: zmina links a kit's skills only into a folder of the "+
				"dir itself", p, target)
		}

		if !st.IsDir() {
			return fmt.Errorf("%s is not a folder: zmina links a kit's skills only into a folder of the dir itself", p)
		}
	}

	return nil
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
// removes one (another worktree may need it) and never touches a line outside the block. The file is read and written
// under the repo's lock (lockExclude), so two starts at once, in crews with their own state, keep each other's lines;
// it is written only when a line is added, whole, beside it and moved in place, with the mode it had. An info/exclude
// that is a link stays one: the file it points to is written. It gives the file; empty, with nothing written, for a dir
// outside git.
func ExcludeSkills(dir string, names []string) (string, error) {
	rels := make([]string, 0, len(names))
	for _, n := range names {
		rels = append(rels, AgentSkills+"/"+n)
	}

	return excludeAt(dir, rels)
}

// excludeAt adds the lines /<prefix><rel> for rels, paths below dir, to zmina's block of the repo's info/exclude, as
// ExcludeSkills says.
func excludeAt(dir string, rels []string) (string, error) {
	// Outside git is told by git's English words: a localized git (LANG, LC_ALL) would say them otherwise.
	out, err := gitEnv(context.Background(), dir, []string{"LC_ALL=C"}, "rev-parse", "--path-format=absolute",
		"--git-common-dir", "--show-prefix")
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

	want := make([]string, 0, len(rels))
	for _, r := range rels {
		want = append(want, "/"+excludeEscape(prefix)+r)
	}

	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return "", err
	}

	unlock, err := lockExclude(file)
	if err != nil {
		return "", err
	}

	defer unlock()

	// A link stays a link: the file it points to is the one read and written over.
	real := file
	if st, err := os.Lstat(file); err == nil && st.Mode()&fs.ModeSymlink != 0 {
		if real, err = filepath.EvalSymlinks(file); err != nil {
			return "", fmt.Errorf("%s: %w", file, err)
		}
	}

	raw, err := os.ReadFile(real)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s: %w", file, err)
	}

	text, changed := withBlock(string(raw), want)
	if !changed {
		return file, nil
	}

	mode := fs.FileMode(0o644)
	if st, err := os.Stat(real); err == nil {
		mode = st.Mode().Perm()
	}

	tmp, err := os.CreateTemp(filepath.Dir(real), ".exclude.zmina-")
	if err != nil {
		return "", err
	}

	if _, err := tmp.WriteString(text); err != nil {
		return "", errors.Join(err, tmp.Close(), os.Remove(tmp.Name()))
	}

	if err := tmp.Chmod(mode); err != nil {
		return "", errors.Join(err, tmp.Close(), os.Remove(tmp.Name()))
	}

	if err := tmp.Close(); err != nil {
		return "", errors.Join(err, os.Remove(tmp.Name()))
	}

	if err := os.Rename(tmp.Name(), real); err != nil {
		return "", errors.Join(err, os.Remove(tmp.Name()))
	}

	return file, nil
}

// lockExclude takes the lock every zmina process holds while it reads and writes the repo's info/exclude file, waiting
// for it: crews with state of their own, starting at once in worktrees of one repo, would each write the file over the
// lines the others added. The lock is a file of its own beside it (the exclude file is moved over, so its inode is no
// lock), made once and left there.
func lockExclude(file string) (func(), error) {
	path := filepath.Join(filepath.Dir(file), "zmina-exclude.lock")

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return nil, errors.Join(fmt.Errorf("%s: %w", path, err), f.Close())
	}

	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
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
// appended, with no block yet), and whether it added any. Every line there stays byte for byte, however long; a file of
// CRLF lines gets zmina's lines with CRLF too.
func withBlock(text string, want []string) (string, bool) {
	lines := strings.Split(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1] // the piece after the last newline: no line
	}

	// A file of CRLF lines keeps them, and gets zmina's lines so too.
	eol := ""
	if strings.Contains(text, "\r\n") {
		eol = "\r"
	}

	begin, end := -1, -1

	for i, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if begin < 0 && line == excludeBegin {
			begin = i
		} else if begin >= 0 && line == excludeEnd {
			end = i

			break
		}
	}

	var held []string

	if begin >= 0 && end > begin {
		for _, line := range lines[begin+1 : end] {
			held = append(held, strings.TrimSuffix(line, "\r"))
		}
	}

	var add []string

	for _, w := range want {
		if !slices.Contains(held, w) && !slices.Contains(add, w+eol) {
			add = append(add, w+eol)
		}
	}

	if len(add) == 0 {
		return text, false
	}

	var out []string

	if begin >= 0 && end > begin {
		out = slices.Concat(lines[:end], add, lines[end:])
	} else {
		out = slices.Concat(lines, []string{excludeBegin + eol}, add, []string{excludeEnd + eol})
	}

	return strings.Join(out, "\n") + "\n", true
}
