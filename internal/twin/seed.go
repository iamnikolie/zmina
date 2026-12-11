package twin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/registry"
)

// A twin's memory folder (twin/<role>.memory) is new when the role becomes a twin, and Claude Code then reads it instead of the
// role's project memory in its namespace (projects/<project>/memory): what the role remembered before would be hidden. So the first
// start of the copy on each node seeds the folder from that node's project memory: each file copied in, never over a file already
// there (one a twin brought differs: this node's is written beside it as a conflict copy), and sent to the twins as this copy's own
// memory files, which they take by the base-sum rules (takeMemory). Two nodes that seed at once with different notes each end with
// both versions, never one swapped for the other.
//
// A seed is done once per node, and recorded (twin/<role>.memory-seed.json): pending before the first file is copied, done only after
// every file is in the folder and in the stream. A seed that dies midway is taken up again by the next start: a file whose content is
// already where the seed would put it is not written again, and the entries are named by what they carry, so the stream takes each
// once.

// The states of a seed's record.
const (
	// SeedPending is a seed begun and not finished: the next start goes on with it.
	SeedPending = "pending"
	// SeedDone is a seed finished: the folder holds what From held (Files of them; Conflicts of those beside a twin's).
	SeedDone = "done"
	// SeedSkipped is a folder not seeded (Why): its copy here ran as a twin before seeding was there.
	SeedSkipped = "skipped"
)

// seedFilesMax is the most files a seed copies: a project memory is an index and a few notes.
const seedFilesMax = 200

// seedLockWait is how long a seed waits for the role's stream lock: a start can wait for a twin's backlog being taken.
var seedLockWait = 10 * time.Second

// seedPrefix begins the id of a seed's entries.
const seedPrefix = "seed-"

// Seeded is the record of the seed of a twin role's memory folder on this node.
type Seeded struct {
	State string    `json:"state"`
	From  string    `json:"from,omitempty"`
	At    time.Time `json:"at"`
	// Files are how many files of From the folder holds now; Conflicts how many of them are beside a twin's different version.
	Files     int    `json:"files,omitempty"`
	Conflicts int    `json:"conflicts,omitempty"`
	Why       string `json:"why,omitempty"`
}

// seedPath is where the record of the role's seed is kept.
func seedPath(l crew.Layout, role string) string {
	return filepath.Join(l.Twin(), role+".memory-seed.json")
}

// ReadSeeded reads the record of the role's seed on this node; ok is false when there is none (or it does not read): the folder was
// never seeded here.
func ReadSeeded(l crew.Layout, role string) (Seeded, bool) {
	var s Seeded

	raw, err := os.ReadFile(seedPath(l, role))
	if err != nil || json.Unmarshal(raw, &s) != nil || s.State == "" {
		return Seeded{}, false
	}

	return s, true
}

func writeSeeded(l crew.Layout, role string, s Seeded) error {
	if err := fsx.MkdirAll(l.Twin(), 0o700); err != nil {
		return err
	}

	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}

	return fsx.WriteFile(seedPath(l, role), append(raw, '\n'), 0o600)
}

// SeedEntry reports whether e is an entry of a seed: the memory a copy had before it was a twin, no turn of it.
func SeedEntry(e Entry) bool { return e.Session == "" && strings.HasPrefix(e.ID, seedPrefix) }

// MemorySource is the project memory folder Claude Code keeps under namespace for a session started in dir: projects/<project>/memory,
// the project being the git repository dir is in (its main checkout's root, as for every worktree of it), else dir itself, each
// named by its real path. The first of those that is a folder; where it would be when none is.
func MemorySource(namespace, dir string) string {
	reg := &registry.Registry{Namespace: namespace}

	var cands []string

	for _, d := range []string{repoRoot(realDir(dir)), realDir(dir), filepath.Clean(dir)} {
		if d != "" && !slices.Contains(cands, d) {
			cands = append(cands, d)
		}
	}

	for _, d := range cands {
		p := filepath.Join(reg.ProjectDir(d), "memory")
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			return p
		}
	}

	return filepath.Join(reg.ProjectDir(cands[0]), "memory")
}

// realDir is dir with its links resolved, as a claude started in it names it; dir as it is when it does not resolve.
func realDir(dir string) string {
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		return r
	}

	return filepath.Clean(dir)
}

// repoRoot is the root of the git repository dir is in, its main checkout's for a worktree (.git a file naming
// <root>/.git/worktrees/<name>); "" when dir is in none.
func repoRoot(dir string) string {
	for d := dir; ; d = filepath.Dir(d) {
		fi, err := os.Lstat(filepath.Join(d, ".git"))

		switch {
		case err == nil && fi.IsDir():
			return d
		case err == nil && fi.Mode().IsRegular():
			raw, err := os.ReadFile(filepath.Join(d, ".git"))
			if err != nil {
				return d
			}

			gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir:")
			if !ok {
				return d
			}

			gitdir = strings.TrimSpace(gitdir)
			if !filepath.IsAbs(gitdir) {
				gitdir = filepath.Join(d, gitdir)
			}

			sep := string(filepath.Separator) + ".git" + string(filepath.Separator) + "worktrees" + string(filepath.Separator)
			if root, _, ok := strings.Cut(filepath.Clean(gitdir), sep); ok && root != "" {
				return root
			}

			return d
		}

		if filepath.Dir(d) == d {
			return ""
		}
	}
}

// Seed seeds the role's memory folder on node from src, the role's project memory there (MemorySource), once: on the first start of
// the copy here, and again only while a seed begun is not done. A copy that ran here as a twin before (an entry of its own in the
// stream, no seed record) keeps its folder as it is (skipped). changed says whether this call did any of it. The caller holds no lock
// of the role's stream.
func Seed(l crew.Layout, role, node, src string, now time.Time) (rec Seeded, changed bool, err error) {
	rec, ok := ReadSeeded(l, role)
	if ok && rec.State != SeedPending {
		return rec, false, nil
	}

	release, err := lockWithin(l, role, seedLockWait)
	if err != nil {
		return rec, false, err
	}
	defer release()

	if err := drainSpool(l, role); err != nil {
		return rec, false, err
	}

	// Read again under the lock: another start may have finished it meanwhile.
	if rec, ok = ReadSeeded(l, role); ok && rec.State != SeedPending {
		return rec, false, nil
	}

	if !ok {
		ran, err := ranHere(l, role)
		if err != nil {
			return rec, false, err
		}

		if ran {
			rec = Seeded{State: SeedSkipped, At: now, Why: "its copy here ran as a twin before seeding was there"}

			return rec, true, writeSeeded(l, role, rec)
		}

		// Recorded before the first file is copied: a seed that dies midway is taken up by the next start, from the same folder.
		rec = Seeded{State: SeedPending, From: src, At: now}
		if err := writeSeeded(l, role, rec); err != nil {
			return rec, false, err
		}
	}

	files, conflicts, err := seedFiles(l, role, node, rec.From, now)
	if err != nil {
		return rec, true, err
	}

	for _, chunk := range seedChunks(node, role, files, now) {
		e := Entry{ID: seedID(node, chunk), Kind: KindIdle, Node: node, Role: role, At: now, Memory: chunk}
		if err := Check(e); err != nil {
			return rec, true, err
		}

		if _, _, err := appendLocked(l, role, e); err != nil {
			return rec, true, err
		}
	}

	rec = Seeded{State: SeedDone, From: rec.From, At: now, Files: len(files), Conflicts: conflicts}

	return rec, true, writeSeeded(l, role, rec)
}

// ranHere reports whether the role's copy here has written an entry of its own that is no seed's: it ran as a twin. The caller
// holds the lock and has drained the spool.
func ranHere(l crew.Layout, role string) (bool, error) {
	all, err := readStream(l.TwinLog(role))
	if err != nil {
		return false, err
	}

	return slices.ContainsFunc(all, func(e Entry) bool { return !SeedEntry(e) }), nil
}

// seedFiles copies the memory files of src into the role's folder and returns each as the folder holds it now (its path there, what
// it holds), in src's order: a file whose path is free is written there; one whose path holds that content already (a seed before
// this one, or a twin that sent the same) is left; one whose path holds another (a twin's) is written beside it,
// name.conflict-<node>-<time>.md, unless such a copy of this node's holds that content already. A file that is no plain path, over
// MemoryFileMax, or a link is not copied; no file is written through a link or out of the folder. The caller holds the lock.
func seedFiles(l crew.Layout, role, node, src string, now time.Time) ([]MemoryFile, int, error) {
	if src == "" {
		return nil, 0, nil
	}

	srcFiles, err := memoryFiles(src)
	if err != nil {
		return nil, 0, err
	}

	if len(srcFiles) == 0 {
		return nil, 0, nil
	}

	dir := l.TwinMemory(role)
	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return nil, 0, err
	}

	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, 0, err
	}

	var (
		out       []MemoryFile
		conflicts int
	)

	for _, f := range srcFiles {
		path := filepath.Join(root, filepath.FromSlash(f.Path))
		if err := fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, 0, err
		}

		if parent, err := filepath.EvalSymlinks(filepath.Dir(path)); err != nil || !within(root, parent) {
			continue
		}

		at, conflict, err := seedOne(root, path, node, []byte(f.Content), now)
		if err != nil {
			return nil, 0, err
		}

		if at == "" {
			continue
		}

		if conflict {
			conflicts++
		}

		out = append(out, MemoryFile{Path: at, Content: f.Content})
	}

	return out, conflicts, nil
}

// seedOne puts content, a file of the project memory, at path in the folder root, never over another file: its path in the folder
// where it is now (or "" when the path is not a plain file here), and whether that is beside a different version.
func seedOne(root, path, node string, content []byte, now time.Time) (string, bool, error) {
	rel := func(p string) string {
		r, _ := filepath.Rel(root, p)

		return filepath.ToSlash(r)
	}

	fi, err := os.Lstat(path)

	switch {
	case errors.Is(err, os.ErrNotExist):
		return rel(path), false, fsx.WriteFile(path, content, 0o600)
	case err != nil:
		return "", false, err
	case !fi.Mode().IsRegular():
		return "", false, nil
	}

	here, err := os.ReadFile(path)
	if err != nil {
		return "", false, err
	}

	if sum(here) == sum(content) {
		return rel(path), false, nil
	}

	// A copy of this node's beside it from a seed before this one: the same content is not written twice.
	ext := filepath.Ext(path)
	if prior, _ := filepath.Glob(globQuote(strings.TrimSuffix(path, ext)+".conflict-"+node+"-") + "*" + globQuote(ext)); len(prior) > 0 {
		for _, p := range prior {
			if raw, err := os.ReadFile(p); err == nil && sum(raw) == sum(content) && PlainMemoryPath(rel(p)) {
				return rel(p), true, nil
			}
		}
	}

	conflict, err := conflictPath(root, path, node, now)
	if err != nil {
		return "", false, err
	}

	if !PlainMemoryPath(rel(conflict)) {
		return "", false, nil
	}

	return rel(conflict), true, fsx.WriteFile(conflict, content, 0o600)
}

// globQuote is s with the characters filepath.Match reads as a pattern escaped.
func globQuote(s string) string {
	var b strings.Builder

	for _, r := range s {
		if strings.ContainsRune(`*?[]\`, r) {
			b.WriteByte('\\')
		}

		b.WriteRune(r)
	}

	return b.String()
}

// memoryFiles are the files of a project memory folder that can be shared, with what they hold, by path: plain paths
// (PlainMemoryPath) of plain files of at most MemoryFileMax, at most seedFilesMax of them. A folder that is not there holds none.
func memoryFiles(src string) ([]MemoryFile, error) {
	// The folder itself may be a link (kept elsewhere): walked by its real path, every file below it then taken only as it is.
	if real, err := filepath.EvalSymlinks(src); err == nil {
		src = real
	}

	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		return nil, nil //nolint:nilerr // a project with no memory folder has nothing to seed
	}

	var out []MemoryFile

	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if len(out) == seedFilesMax {
			return fs.SkipAll
		}

		if p == src {
			return nil
		}

		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}

		rel = filepath.ToSlash(rel)

		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") || strings.Count(rel, "/") >= 3 {
				return fs.SkipDir
			}

			return nil
		}

		if !d.Type().IsRegular() || !PlainMemoryPath(rel) {
			return nil
		}

		fi, err := d.Info()
		if err != nil || fi.Size() > MemoryFileMax {
			return nil //nolint:nilerr // a file gone or too big is not seeded
		}

		raw, err := os.ReadFile(p)
		if err != nil || len(raw) > MemoryFileMax {
			return nil //nolint:nilerr // as above
		}

		out = append(out, MemoryFile{Path: rel, Content: string(raw)})

		return nil
	})

	return out, err
}

// seedChunks splits a seed's files into the memory of entries: at most MemoryFilesMax a chunk, and each entry within EntryMax.
func seedChunks(node, role string, files []MemoryFile, now time.Time) [][]MemoryFile {
	var (
		out [][]MemoryFile
		cur []MemoryFile
	)

	// Measured as the stream will hold it, each file with the base appendLocked gives it: an entry past EntryMax would lose files.
	fits := func(chunk []MemoryFile) bool {
		based := slices.Clone(chunk)
		for i := range based {
			based[i].Base = strings.Repeat("0", 64)
		}

		raw, err := json.Marshal(Entry{ID: seedPrefix + strings.Repeat("0", 24), Kind: KindIdle, Node: node, Role: role, At: now,
			Memory: based, Seq: 1 << 40})

		return err == nil && len(raw) <= EntryMax
	}

	for _, f := range files {
		next := append(slices.Clone(cur), f)
		if len(cur) > 0 && (len(next) > MemoryFilesMax || !fits(next)) {
			out = append(out, cur)
			next = []MemoryFile{f}
		}

		cur = next
	}

	if len(cur) > 0 {
		out = append(out, cur)
	}

	return out
}

// seedID names a seed's entry by the node and what it carries: a seed taken up again after a death writes the same entries, which
// the stream holds once.
func seedID(node string, chunk []MemoryFile) string {
	h := sha256.New()
	h.Write([]byte(node))

	for _, f := range chunk {
		h.Write([]byte{0})
		h.Write([]byte(f.Path))
		h.Write([]byte{0})
		h.Write([]byte(sum([]byte(f.Content))))
	}

	return seedPrefix + hex.EncodeToString(h.Sum(nil))[:24]
}
