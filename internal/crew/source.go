package crew

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The crew file's source is git: the file a crew loads is a file of a git work tree (~/.zmina/<crew>/crew.yaml a link
// to it, or the file itself), and a crew starts nothing while that file is not as its commit has it. What the work tree
// holds is what runs; a pull in that clone is how a change is applied. zmina pulls by itself only where it cannot lose
// anything (FastForward): a clone behind its branch with a clean tree and nothing of its own; it never pushes, resets or
// touches a tree with changes in it.

// The states of the crew file in its work tree.
const (
	SourceClean     = "clean"     // tracked, and as HEAD has it
	SourceModified  = "modified"  // tracked, with a change not committed (staged or not)
	SourceUntracked = "untracked" // in a work tree, never committed
	SourceIgnored   = "ignored"   // in a work tree, ignored by it
	SourceNoRepo    = "no-repo"   // in no git work tree
	SourceUnread    = "unread"    // git could not be asked (no git, a timeout, a broken repository)
)

// SourceCommits is that a change a zmina command writes to the crew file is committed in its work tree (CommitSource).
// Only tests turn it off.
var SourceCommits = true

// SourceTimeout bounds one git call made to read the source: a ticker beat never waits longer on a clone.
const SourceTimeout = 10 * time.Second

// Source is where the crew file comes from: its git work tree and how the file stands there.
type Source struct {
	// Path is the crew file as the crew names it; File is the same with every link followed.
	Path, File string
	// Repo is the top of the work tree holding File ("" for none); Rel is File's path in it, with slashes.
	Repo, Rel string
	// State is one of the Source* states.
	State string
	// Branch is the branch checked out ("" when detached); Upstream is the branch it follows ("" for none).
	Branch, Upstream string
	// Head is the commit checked out ("" before the first one).
	Head string
	// Ahead and Behind count the commits between Head and Upstream, as of the last fetch.
	Ahead, Behind int
	// AheadSince is when the oldest of the Ahead commits was made (zero when none, or not read): zmina pushes them itself, so
	// only commits that stay unpushed a while are anybody's news.
	AheadSince time.Time
	// Err is why the state could not be read (State is SourceUnread).
	Err error
	// Folders are the other folders the crew's settings come from (agents, kit_from), each as it stands in git: read by
	// ReadCrewSource, told by Drift, never a reason to refuse a start.
	Folders []FolderSource
}

// FolderSource is one folder of the crew's settings (its roles' boot files, a kit folder) against git.
type FolderSource struct {
	// What names it as the crew file does: "agents", "kit_from <entry>".
	What string
	// Dir is the folder; Repo the top of its work tree ("" for none).
	Dir, Repo string
	// Changed are its files not as HEAD has them (changed, new or deleted), relative to Dir.
	Changed []string
	// Err is why it could not be read.
	Err error
}

// kind names the folder's trouble: unread, no-repo or changed ("" for none).
func (f FolderSource) kind() string {
	switch {
	case f.Err != nil:
		return "unread"
	case f.Repo == "":
		return "no-repo"
	case len(f.Changed) > 0:
		return "changed"
	}

	return ""
}

// Line is the folder's trouble in one line, "" when it is committed as it is.
func (f FolderSource) Line() string {
	switch {
	case f.Err != nil:
		return f.What + " " + Tilde(f.Dir) + ": git state unread: " + oneLineErr(f.Err)
	case f.Repo == "":
		return f.What + " " + Tilde(f.Dir) + " is in no git repository: the roles read files that are nobody's commit"
	case len(f.Changed) > 0:
		return fmt.Sprintf("%s %s: %d file%s not committed (%s)", f.What, Tilde(f.Dir), len(f.Changed), plural(len(f.Changed)),
			listSome(f.Changed, 3))
	}

	return ""
}

func listSome(names []string, n int) string {
	if len(names) <= n {
		return strings.Join(names, ", ")
	}

	return strings.Join(names[:n], ", ") + fmt.Sprintf(" and %d more", len(names)-n)
}

// ReadCrewSource is ReadSource for a loaded crew: its file, and the folders its settings come from (agents:, each folder of
// kit_from:). A folder that is not there is left out: zmina doctor says so where it matters.
func ReadCrewSource(c *Crew) Source {
	s := ReadSource(c.Path)

	type folder struct{ what, dir string }

	var folders []folder
	if c.Agents != "" {
		folders = append(folders, folder{"agents", c.Agents})
	}

	home := filepath.Dir(c.Path)

	for _, f := range c.KitFrom {
		if f = strings.TrimSpace(f); f == "" || f == "namespace" {
			continue
		}

		folders = append(folders, folder{"kit_from " + f, anchor(home, ExpandHome(f))})
	}

	for _, f := range folders {
		if fi, err := os.Stat(f.dir); err != nil || !fi.IsDir() {
			continue
		}

		s.Folders = append(s.Folders, ReadFolder(f.what, f.dir))
	}

	return s
}

// ReadFolder reads how a folder stands in its git work tree: which of its files are not as HEAD has them.
func ReadFolder(what, dir string) FolderSource {
	f := FolderSource{What: what, Dir: dir}

	top, err := gitRun(SourceTimeout, dir, "rev-parse", "--show-toplevel", "--show-prefix")
	if err != nil {
		if !strings.Contains(err.Error(), "not a git repository") {
			f.Err = err
		}

		return f
	}

	lines := strings.Split(strings.TrimRight(string(top), "\n"), "\n")
	f.Repo = strings.TrimSpace(lines[0])

	// Status names files from the top of the work tree; the folder's own prefix is cut from them.
	prefix := ""
	if len(lines) > 1 {
		prefix = lines[1]
	}

	out, err := gitRun(SourceTimeout, dir, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--", ".")
	if err != nil {
		f.Err = err

		return f
	}

	recs := strings.Split(string(out), "\x00")
	for i := 0; i < len(recs); i++ {
		rec := recs[i]
		if len(rec) < 4 {
			continue
		}

		// A rename or a copy is followed by its old name, a record with no status of its own.
		if rec[0] == 'R' || rec[0] == 'C' {
			i++
		}

		f.Changed = append(f.Changed, strings.TrimPrefix(rec[3:], prefix))
	}

	return f
}

// gitRun runs git in dir with a deadline; no prompt, no optional lock (a status never takes the index lock a seat
// committing in the same clone waits on). Tests replace it to count calls.
var gitRun = func(timeout time.Duration, dir string, args ...string) ([]byte, error) {
	return gitRunEnv(timeout, dir, nil, args...)
}

// gitRunEnv is gitRun with more of the environment. The deadline holds whatever git starts: git runs in a process group of its
// own that the deadline kills whole (ssh, a remote helper, a hook), and its pipes are let go two seconds after.
func gitRunEnv(timeout time.Duration, dir string, env []string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C"), env...)
	cmd.WaitDelay = 2 * time.Second
	ownGroup(cmd)

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if ctx.Err() != nil {
		return out, fmt.Errorf("git %s: no answer in %s", args[0], timeout)
	}

	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return out, fmt.Errorf("git %s: %s", args[0], firstLine(msg))
		}

		return out, fmt.Errorf("git %s: %w", args[0], err)
	}

	return out, nil
}

// sshBatch is the ssh a fetch in repo runs: the one git would run (GIT_SSH_COMMAND, else the clone's core.sshCommand, else ssh),
// never asking for a password or a host key.
func sshBatch(repo string) string {
	base := os.Getenv("GIT_SSH_COMMAND")
	if base == "" {
		if out, err := gitRun(SourceTimeout, repo, "config", "--get", "core.sshCommand"); err == nil {
			base = strings.TrimSpace(string(out))
		}
	}

	if base == "" {
		base = "ssh"
	}

	return base + " -o BatchMode=yes"
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")

	return line
}

// ReadSource reads how the crew file at path stands in its git work tree: two git calls, neither of them a fetch.
func ReadSource(path string) Source {
	s := Source{Path: path, File: path}

	if real, err := filepath.EvalSymlinks(path); err == nil {
		s.File = real
	} else {
		s.State, s.Err = SourceUnread, fmt.Errorf("crew file: %w", err)

		return s
	}

	dir := filepath.Dir(s.File)

	top, err := gitRun(SourceTimeout, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		if strings.Contains(err.Error(), "not a git repository") {
			s.State = SourceNoRepo

			return s
		}

		s.State, s.Err = SourceUnread, err

		return s
	}

	s.Repo = strings.TrimSpace(string(top))
	if real, err := filepath.EvalSymlinks(s.Repo); err == nil {
		s.Repo = real
	}

	rel, err := filepath.Rel(s.Repo, s.File)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		s.State, s.Err = SourceUnread, fmt.Errorf("crew file %s lies outside its work tree %s", s.File, s.Repo)

		return s
	}

	s.Rel = filepath.ToSlash(rel)

	out, err := gitRun(SourceTimeout, s.Repo, "status", "--porcelain=v2", "--branch", "--ignored=matching",
		"--untracked-files=all", "--", ":(literal)"+s.Rel)
	if err != nil {
		s.State, s.Err = SourceUnread, err

		return s
	}

	s.parseStatus(out)

	return s
}

// parseStatus reads git status --porcelain=v2 --branch for the one path.
func (s *Source) parseStatus(out []byte) {
	s.State = SourceClean

	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := sc.Text()

		switch {
		case strings.HasPrefix(line, "# branch.oid "):
			if oid := strings.TrimPrefix(line, "# branch.oid "); oid != "(initial)" {
				s.Head = oid
			}
		case strings.HasPrefix(line, "# branch.head "):
			if b := strings.TrimPrefix(line, "# branch.head "); b != "(detached)" {
				s.Branch = b
			}
		case strings.HasPrefix(line, "# branch.upstream "):
			s.Upstream = strings.TrimPrefix(line, "# branch.upstream ")
		case strings.HasPrefix(line, "# branch.ab "):
			for _, f := range strings.Fields(strings.TrimPrefix(line, "# branch.ab ")) {
				n, _ := strconv.Atoi(f[1:])
				if f[0] == '+' {
					s.Ahead = n
				} else {
					s.Behind = n
				}
			}
		case strings.HasPrefix(line, "? "):
			s.State = SourceUntracked
		case strings.HasPrefix(line, "! "):
			s.State = SourceIgnored
		case strings.HasPrefix(line, "1 "), strings.HasPrefix(line, "2 "), strings.HasPrefix(line, "u "):
			s.State = SourceModified
		}
	}

	// A repository with no commit yet holds nothing committed, whatever the file's line says.
	if s.Head == "" && s.State == SourceClean {
		s.State = SourceUntracked
	}

	if s.Ahead > 0 {
		if out, err := gitRun(SourceTimeout, s.Repo, "log", "--reverse", "--format=%ct", "@{upstream}..HEAD"); err == nil {
			if sec, err := strconv.ParseInt(strings.TrimSpace(firstLine(string(out))), 10, 64); err == nil {
				s.AheadSince = time.Unix(sec, 0)
			}
		}
	}
}

// Committed is whether the crew file is in git as it is: tracked, with nothing changed since HEAD.
func (s Source) Committed() bool { return s.State == SourceClean }

// Where names the file in its work tree: "crew/crew.yaml in ~/dev/office".
func (s Source) Where() string {
	if s.Repo == "" {
		return s.File
	}

	return s.Rel + " in " + Tilde(s.Repo)
}

// StartErr is why nothing of the crew may start from this file: nil when the file is committed as it is. Anything zmina
// cannot read counts against: it fails closed.
func (s Source) StartErr() error {
	switch s.State {
	case SourceClean:
		return nil
	case SourceNoRepo:
		return fmt.Errorf("the crew file %s is in no git repository, and a crew starts only from a committed file: "+
			"zmina crew source <path in a clone> puts it into one (git init <folder> makes a new one)", Tilde(s.File))
	case SourceUntracked:
		return fmt.Errorf("the crew file (%s) is not committed, and a crew starts only from a committed file: commit it", s.Where())
	case SourceIgnored:
		return fmt.Errorf("the crew file (%s) is ignored by its repository, and a crew starts only from a committed file", s.Where())
	case SourceModified:
		return fmt.Errorf("the crew file (%s) has changes not committed, and a crew starts only from a committed file: "+
			"commit them, or git checkout them away", s.Where())
	default:
		err := s.Err
		if err == nil {
			err = errors.New("unknown state")
		}

		return fmt.Errorf("the crew file's git state could not be read, and a crew starts only from a committed file: %w", err)
	}
}

// Drift is what a reader of the source should know besides StartErr: a clone behind or ahead of the branch it follows, a
// branch that follows none. Empty when the clone is level with its upstream.
func (s Source) Drift() []string {
	var out []string

	for _, d := range s.Drifts() {
		out = append(out, d.Line)
	}

	return out
}

// DriftKind is what kind of drift a DriftItem is.
type DriftKind string

// The kinds of drift.
const (
	DriftDetached   DriftKind = "detached"    // the clone is on no branch
	DriftNoUpstream DriftKind = "no-upstream" // its branch follows no remote branch
	DriftBehind     DriftKind = "behind"      // commits on the remote branch the clone does not have
	DriftAhead      DriftKind = "ahead"       // commits of the clone not on the remote branch
	DriftFolder     DriftKind = "folder"      // a folder of the crew's settings with files not committed
)

// DriftItem is one drift with the key it is told by: the same key while the same thing lasts (a folder's changed files may come and
// go, its key stays), another once something new happened (a count of commits behind that grew).
type DriftItem struct {
	Key, Line string
	// Kind says which drift it is.
	Kind DriftKind
	// Cond is the condition as a key that stays while the same thing lasts, a count of commits too, and tells the clone or the
	// folder it is about: what the owner's todo keeps one item for (Title, Text and Fix change under it).
	Cond string
	// Title, Text and Fix are what that item says: a few words, a plain sentence or two, and the command that fixes it.
	Title, Text, Fix string
	// Unread marks a folder whose git state could not be asked: transient, so no item is made for it, and none is closed.
	Unread bool
	// Duty names what the condition is about, for the crews of one machine that see it alike: the clone ("clone/<path>") or the
	// folder ("folder/<path>"). Crews whose files lie in one clone see its drifts alike, and one of them puts them on the owner's todo;
	// a folder is its own duty, so that a crew's folder is never held back by another crew's clone. Cond carries the same path.
	Duty string
}

// Drifts is Drift with each line's key.
func (s Source) Drifts() []DriftItem {
	var out []DriftItem

	where, repo := Tilde(s.Repo), CmdPath(s.Repo)

	switch {
	case s.State == SourceNoRepo || s.State == SourceUnread:
	case s.Branch == "":
		out = append(out, DriftItem{Key: "detached", Kind: DriftDetached, Cond: path.Join("clone", s.Repo, "detached"), Duty: path.Join("clone", s.Repo),
			Line:  "the clone " + where + " is on no branch (detached at " + short(s.Head) + ")",
			Title: "The clone " + where + " is on no branch",
			Text: "The clone " + where + " is not on a branch (detached at " + short(s.Head) + "), so there is nothing to " +
				"compare the crew file with.",
			Fix: "git -C " + repo + " switch -"})
	case s.Upstream == "":
		out = append(out, DriftItem{Key: "no-upstream", Kind: DriftNoUpstream, Cond: path.Join("clone", s.Repo, "no-upstream"), Duty: path.Join("clone", s.Repo),
			Line:  "branch " + s.Branch + " of " + where + " follows no remote branch: nothing to compare the crew file with",
			Title: "Branch " + s.Branch + " of " + where + " follows no remote branch",
			Text: "Branch " + s.Branch + " of the clone " + where + " follows no remote branch, so there is nothing to " +
				"compare the crew file with.",
			Fix: "git -C " + repo + " branch --set-upstream-to=origin/" + s.Branch + " " + s.Branch})
	}

	if s.Behind > 0 {
		fix, own := "git -C "+repo+" pull --ff-only", ""
		if s.Ahead > 0 {
			fix, own = "git -C "+repo+" pull --rebase", fmt.Sprintf(" It also has %d commit%s of its own.", s.Ahead, plural(s.Ahead))
		}

		out = append(out, DriftItem{Key: fmt.Sprintf("behind/%s/%d", s.Upstream, s.Behind), Kind: DriftBehind,
			Cond: path.Join("clone", s.Repo, "behind", s.Upstream), Duty: path.Join("clone", s.Repo),
			Line: fmt.Sprintf("the clone %s is %d commit%s behind %s (as of its last fetch): git pull there applies them",
				where, s.Behind, plural(s.Behind), s.Upstream),
			Title: "The clone " + where + " is behind " + s.Upstream,
			Text: fmt.Sprintf("The clone %s is %d commit%s behind %s (as of its last fetch): what was pushed from other nodes "+
				"is not here yet.%s", where, s.Behind, plural(s.Behind), s.Upstream, own),
			Fix: fix})
	}

	if s.Ahead > 0 {
		out = append(out, DriftItem{Key: fmt.Sprintf("ahead/%s/%d", s.Upstream, s.Ahead), Kind: DriftAhead,
			Cond: "ahead/" + s.Upstream,
			Line: fmt.Sprintf("the clone %s has %d commit%s not pushed to %s: other nodes do not have them",
				where, s.Ahead, plural(s.Ahead), s.Upstream)})
	}

	for _, f := range s.Folders {
		if l := f.Line(); l != "" {
			out = append(out, f.drift(l))
		}
	}

	return out
}

// drift is the folder's trouble as a DriftItem; line is its Line.
func (f FolderSource) drift(line string) DriftItem {
	kind := f.kind()
	d := DriftItem{Key: "folder/" + f.What + "/" + kind, Kind: DriftFolder, Line: line, Text: line, Unread: kind == "unread"}

	// The folder is the crew's own: two crews with a folder each in one clone have a condition each, whatever the folder is called.
	if dir := cmp.Or(f.Dir, f.Repo); dir != "" {
		d.Cond, d.Duty = path.Join("folder", dir, f.What, kind), path.Join("folder", dir)
	} else {
		d.Cond = d.Key
	}

	switch kind {
	case "changed":
		d.Title = f.What + " " + Tilde(f.Dir) + ": files not committed"
		d.Fix = "git -C " + CmdPath(f.Repo) + " status --short -- " + CmdPath(f.Dir) + "  (commit what belongs there, or git checkout it away)"
	case "no-repo":
		d.Title = f.What + " " + Tilde(f.Dir) + " is in no git repository"
		d.Fix = "git -C " + CmdPath(f.Dir) + " init  (then commit it, or move it into a clone)"
	default:
		d.Title = f.What + " " + Tilde(f.Dir) + ": git state unread"
	}

	return d
}

// CmdPath writes a path for a command line the owner pastes: as ~/... when that needs no quoting, else whole and in quotes.
func CmdPath(p string) string {
	t := Tilde(p)
	if t != "" && !strings.ContainsFunc(t, needsQuote) {
		return t
	}

	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}

// needsQuote says whether a shell would read r in a path as more than itself.
func needsQuote(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return false
	}

	return !strings.ContainsRune("_./~@%+=:,-", r)
}

// Line is the source in one line, for zmina ls and doctor.
func (s Source) Line() string {
	switch s.State {
	case SourceNoRepo:
		return "not in git (" + Tilde(s.File) + ")"
	case SourceUnread:
		return "git state unread: " + oneLineErr(s.Err)
	}

	b := s.Branch
	if b == "" {
		b = "detached"
	}

	line := s.Where() + " @ " + b + " " + short(s.Head)
	if s.State != SourceClean {
		line += ", " + s.State
	}

	if s.Upstream != "" {
		switch {
		case s.Ahead == 0 && s.Behind == 0:
			line += ", level with " + s.Upstream
		default:
			line += fmt.Sprintf(", +%d -%d against %s", s.Ahead, s.Behind, s.Upstream)
		}
	}

	return line
}

func oneLineErr(err error) string {
	if err == nil {
		return "unknown"
	}

	return firstLine(err.Error())
}

func short(oid string) string {
	if len(oid) > 8 {
		return oid[:8]
	}

	if oid == "" {
		return "(no commit)"
	}

	return oid
}

func plural(n int) string {
	if n == 1 {
		return ""
	}

	return "s"
}

// Tilde writes a path under the home directory as ~/...
func Tilde(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}

	if real, err := filepath.EvalSymlinks(home); err == nil && strings.HasPrefix(p, real+string(filepath.Separator)) {
		return "~" + p[len(real):]
	}

	if strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}

	return p
}

// FetchSource fetches the remote the clone's branch follows, so that Behind counts what was pushed since: the one call that
// goes to the network, made by the ticker now and then, never by a start. It changes no file of the work tree.
func FetchSource(s Source, timeout time.Duration) error {
	if s.Repo == "" || s.Upstream == "" {
		return nil
	}

	_, err := gitRunEnv(timeout, s.Repo, []string{"GIT_SSH_COMMAND=" + sshBatch(s.Repo)},
		"fetch", "--quiet", "--no-tags", "--no-recurse-submodules")

	return err
}

// FastForwardTimeout bounds the one git call that moves a clone (FastForward): longer than a read, as it writes files.
const FastForwardTimeout = 30 * time.Second

// Moved is how an attempt to fast-forward a clone came out: it moved, it stayed for a reason that lasts until someone acts, or
// nothing can be said of it yet. The caller puts only a clone that stayed for a reason on the owner's todo.
type Moved struct {
	// Done says the clone moved; Now is the commit it is at.
	Done bool
	Now  string
	// Refused is why it stayed, in a plain phrase, for a reason that holds until a hand acts: a change in its tree, commits of its
	// own, git half way through something, a file of its own the pull would overwrite.
	Refused string
	// Unsure is why nothing can be said: git did not answer in time or was busy (an index lock), or something else moved the
	// clone since it was read. The next beat asks again; nothing is told of it.
	Unsure string
	// Level says the clone is not behind any more: another zmina fast-forwarded it between the read and this call.
	Level bool
}

// FastForward brings the clone of s level with the branch it follows, when that loses nothing: the branch is checked out and
// follows a remote one, the clone is behind it with no commit of its own, git is in the middle of nothing, and its working
// tree has no change in it, an untracked file too (all asked of git again, not taken from s). Then, and only then, it runs
// git merge --ff-only, which also refuses to overwrite an ignored file of the clone's own. It never pushes, resets, stashes or
// touches a tree with a change in it.
//
// A clone that is not behind, or that s says nothing of, gives the zero Moved.
func FastForward(s Source) Moved {
	switch {
	case s.Repo == "" || s.State == SourceNoRepo || s.State == SourceUnread || s.Behind == 0:
		return Moved{}
	case s.Branch == "":
		return Moved{Refused: "it is on no branch"}
	case s.Upstream == "":
		return Moved{Refused: "its branch follows no remote branch"}
	case s.Ahead > 0:
		return Moved{Refused: fmt.Sprintf("it has %d commit%s of its own that the remote branch has not, so a fast-forward is not possible",
			s.Ahead, plural(s.Ahead))}
	}

	// The clone as it is now: a seat may have switched the branch, or changed a file, since the beat read the source.
	out, err := gitRun(SourceTimeout, s.Repo, "status", "--porcelain=v2", "--branch", "--untracked-files=normal")
	if err != nil {
		return Moved{Unsure: oneLineErr(err)}
	}

	var (
		branch   string
		ahead    int
		behind   int
		changed  int
		upstream bool
	)

	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case line == "":
		case strings.HasPrefix(line, "# branch.head "):
			branch = strings.TrimPrefix(line, "# branch.head ")
		case strings.HasPrefix(line, "# branch.upstream "):
			upstream = true
		case strings.HasPrefix(line, "# branch.ab "):
			for _, f := range strings.Fields(strings.TrimPrefix(line, "# branch.ab ")) {
				n, _ := strconv.Atoi(f[1:])
				if f[0] == '+' {
					ahead = n
				} else {
					behind = n
				}
			}
		case strings.HasPrefix(line, "#"):
		default:
			changed++
		}
	}

	switch {
	case branch != s.Branch || !upstream:
		return Moved{Unsure: "its branch changed since it was read"}
	case behind == 0:
		return Moved{Level: true, Unsure: "it is not behind any more"}
	case changed > 0:
		return Moved{Refused: fmt.Sprintf("its working tree has %d changed or new file%s", changed, plural(changed))}
	case ahead > 0:
		return Moved{Refused: "it has commits of its own that the remote branch has not, so a fast-forward is not possible"}
	}

	if what := gitBusy(s.Repo); what != "" {
		return Moved{Refused: "git is in the middle of " + what + " there"}
	}

	env := []string{"GIT_MERGE_AUTOEDIT=no"}

	var merr error

	for range gitLockTries {
		if _, merr = gitRunEnv(FastForwardTimeout, s.Repo, env, "merge", "--ff-only", "--no-overwrite-ignore", "--quiet",
			"@{upstream}"); merr == nil || !strings.Contains(merr.Error(), "index.lock") {
			break
		}

		time.Sleep(gitLockPause)
	}

	if merr != nil {
		msg := merr.Error()

		switch {
		case strings.Contains(msg, "would be overwritten"):
			return Moved{Refused: "a file of its own, ignored or not tracked, would be overwritten by what the remote branch adds"}
		case strings.Contains(msg, "Not possible to fast-forward"):
			return Moved{Refused: "its branch and the remote branch each have commits the other has not, so a fast-forward is not possible"}
		}

		// A lock, a timeout, a git that failed some other way: nothing is known of the clone that a retry may not change.
		return Moved{Unsure: oneLineErr(merr)}
	}

	head, err := gitRun(SourceTimeout, s.Repo, "rev-parse", "HEAD")
	if err != nil {
		return Moved{Done: true}
	}

	return Moved{Done: true, Now: short(strings.TrimSpace(string(head)))}
}

// gitBusy names the operation a clone is in the middle of ("" for none): a merge, a rebase, a cherry-pick, a revert, a bisect.
func gitBusy(repo string) string {
	for _, op := range []struct{ path, what string }{
		{"MERGE_HEAD", "a merge"}, {"rebase-merge", "a rebase"}, {"rebase-apply", "a rebase"},
		{"CHERRY_PICK_HEAD", "a cherry-pick"}, {"REVERT_HEAD", "a revert"}, {"BISECT_LOG", "a bisect"},
	} {
		out, err := gitRun(SourceTimeout, repo, "rev-parse", "--git-path", op.path)
		if err != nil {
			continue
		}

		p := strings.TrimSpace(string(out))
		if !filepath.IsAbs(p) {
			p = filepath.Join(repo, p)
		}

		if _, err := os.Lstat(p); err == nil {
			return op.what
		}
	}

	return ""
}

// CommitSource commits the crew file at path in its work tree with msg, when it is in one and differs from HEAD: the
// change a zmina command made to the file goes to its source. Only that file is committed; whatever else is staged in the
// clone stays staged. committed is false, with no error, for a file in no repository or one already as HEAD has it.
func CommitSource(path, msg string) (committed bool, err error) {
	s := ReadSource(path)

	switch s.State {
	case SourceNoRepo, SourceClean:
		return false, nil
	case SourceUnread:
		return false, s.Err
	case SourceIgnored:
		return false, fmt.Errorf("%s is ignored by its repository: not committed", s.Where())
	}

	spec := ":(literal)" + s.Rel

	// The clone is shared: a seat committing there holds its index lock for a moment, so each step is tried a few times.
	if err := gitLocked(s.Repo, "add", "--", spec); err != nil {
		return false, err
	}

	if err := gitLocked(s.Repo, "commit", "--quiet", "--only", "-m", msg, "--", spec); err != nil {
		return false, err
	}

	return true, nil
}

// gitLockTries and gitLockPause are how often, and how far apart, a step that found the clone's index locked is tried.
var (
	gitLockTries = 5
	gitLockPause = 400 * time.Millisecond
)

// gitLocked runs a git step that takes the index lock, again while another process holds it.
func gitLocked(dir string, args ...string) error {
	var err error

	for range gitLockTries {
		if _, err = gitRun(SourceTimeout, dir, args...); err == nil || !strings.Contains(err.Error(), "index.lock") {
			return err
		}

		time.Sleep(gitLockPause)
	}

	return err
}
