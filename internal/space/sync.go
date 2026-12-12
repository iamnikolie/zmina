package space

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/org"
)

// Remote is the space's home as this node reaches it: over the mesh, or here when this node is home (Local). Publish
// hands a publication of the journal over (its content too, as home asks for it) and returns what home decided; Head,
// Log and Read are what a refresh reads. Read is a file of the head, or of revision rev on the way to it.
type Remote interface {
	Publish(ctx context.Context, e Entry, blob func(sum string) ([]byte, error)) (Outcome, error)
	Head(ctx context.Context) (HeadInfo, error)
	Log(ctx context.Context, since string) ([]Revision, bool, error)
	Read(ctx context.Context, rev string, f File) ([]byte, error)
}

// Local is home on this node: the declaration it holds, this node's name, and the crew that refreshes. Decl reads the
// declaration this node holds now: each call reads it again, so a publication or a read is checked against the
// declaration current when it reaches home, as one over the mesh is, never against one read at the refresh's start.
type Local struct {
	Home Home
	Decl func() (org.Declaration, error)
	Here string
	Crew string
}

// Publish decides e at home here: the publication's crew is the one its journal entry names, its node this one.
func (l Local) Publish(ctx context.Context, e Entry, blob func(string) ([]byte, error)) (Outcome, error) {
	raw, err := e.Op.Encode()
	if err != nil {
		return Outcome{}, err
	}

	d, err := l.Decl()
	if err != nil {
		return Outcome{}, err
	}

	out, err := l.Home.Publish(ctx, d, l.Here, Caller{Node: l.Here, Crew: e.Meta.Crew, Role: e.Meta.Role}, raw, blob)
	if err == nil && out.Status == Need {
		return Outcome{}, fmt.Errorf("operation %s: the journal holds not all of its content", e.Op.OpID)
	}

	return out, err
}

func (l Local) caller() Caller { return Caller{Node: l.Here, Crew: l.Crew} }

// Head is home's head here.
func (l Local) Head(ctx context.Context) (HeadInfo, error) {
	d, err := l.Decl()
	if err != nil {
		return HeadInfo{}, err
	}

	return l.Home.Head(ctx, d, l.Here, l.caller(), "")
}

// Log is home's history here.
func (l Local) Log(ctx context.Context, since string) ([]Revision, bool, error) {
	d, err := l.Decl()
	if err != nil {
		return nil, false, err
	}

	return l.Home.Log(ctx, d, l.Here, l.caller(), since)
}

// Read is a file of home's head here, or of revision rev.
func (l Local) Read(ctx context.Context, rev string, f File) ([]byte, error) {
	d, err := l.Decl()
	if err != nil {
		return nil, err
	}

	b, _, err := l.Home.Read(ctx, d, l.Here, l.caller(), rev, f.SHA256, 0, MaxFile)

	return b, err
}

// Synced is what a refresh did: the publications it handed over and what home said of each, why it stopped handing them
// over (home unreachable, or not serving this node: they wait), and the revision the copy is at after it.
type Synced struct {
	Landed  []Outcome
	Refused []Outcome
	// Waiting is how many publications still wait, SendErr why the first of them was not decided.
	Waiting int
	SendErr error
	// Was and Rev are the copy's revision before and after; Fetched the files read from home for it, Revisions the new
	// revisions of its log.
	Was, Rev  string
	Fetched   int
	Revisions int
	// Pinned is how many files lines name at a revision were read and kept (PinWanted).
	Pinned int
}

// ErrBusy is a refresh that found another one running.
var ErrBusy = errors.New("another refresh of this space is running")

// Sync is one refresh: the publications of the journal go to home oldest first (the roles' before the exports), until home cannot be asked (they wait);
// what home refused moves to pending/rejected/ with why; then the copy and its log come from home's head. A publication
// that landed leaves the journal once the copy holds it. Another refresh at the same time is ErrBusy.
func (o Org) Sync(ctx context.Context, r Remote) (Synced, error) {
	var s Synced

	err := o.trySync(func() error {
		head, err := o.Head()
		if err != nil {
			return err
		}

		s.Was = head.Rev

		// What a crash cut short is finished first: a refusal written but not yet moved, a removal, a staging.
		if err := o.Journal().Tidy(time.Now()); err != nil {
			return err
		}

		pending, err := o.Journal().List()
		if err != nil {
			return err
		}

		// Exports go after the roles' publications: they touch no path a role's does, so the order between them changes
		// nothing at home, and an export home cannot take yet (a home whose zmina does not know them) holds no role's
		// publication back.
		slices.SortStableFunc(pending, func(a, b Entry) int {
			switch {
			case a.Op.Export == b.Op.Export:
				return 0
			case b.Op.Export:
				return -1
			}

			return 1
		})

		var landed []string

		for i, e := range pending {
			out, err := r.Publish(ctx, e, func(sum string) ([]byte, error) { return o.Journal().Blob(e, sum) })
			if err != nil {
				s.SendErr, s.Waiting = err, len(pending)-i

				break
			}

			switch out.Status {
			case Landed:
				s.Landed = append(s.Landed, out)
				landed = append(landed, e.Op.OpID)
			case Refused:
				if err := o.Journal().Reject(e.Op.OpID, out.Reason); err != nil {
					return err
				}

				s.Refused = append(s.Refused, out)
			default:
				s.SendErr, s.Waiting = fmt.Errorf("home answered %q for operation %s", out.Status, e.Op.OpID), len(pending)-i
			}

			if s.SendErr != nil {
				break
			}
		}

		info, err := r.Head(ctx)
		if err != nil {
			return err
		}

		if s.Revisions, err = o.syncLog(ctx, r); err != nil {
			return err
		}

		if s.Fetched, err = o.writeView(ctx, info, r); err != nil {
			return err
		}

		for _, id := range landed {
			if err := o.Journal().Remove(id); err != nil {
				return err
			}
		}

		s.Rev = info.Rev

		return o.writeHead(Head{V: 1, Rev: info.Rev, At: now(), History: info.History})
	})

	return s, err
}

// trySync runs fn holding the space's refresh lock, or returns ErrBusy when another holds it.
func (o Org) trySync(fn func() error) error {
	if err := fsx.MkdirAll(o.Dir, 0o700); err != nil {
		return err
	}

	f, err := os.OpenFile(filepath.Join(o.Dir, "refresh.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrBusy
		}

		return err
	}

	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()

	return fn()
}

func (o Org) writeHead(h Head) error {
	raw, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return err
	}

	return fsx.WriteFile(filepath.Join(o.Dir, "head.json"), append(raw, '\n'), 0o600)
}

// Remove takes a publication that landed out of the journal: the copy holds it now. The entry first takes a hidden name
// in one step, so a removal a crash cuts short leaves no half entry in the journal, only a hidden folder Tidy takes away.
func (j Journal) Remove(id string) error {
	if !ValidOpID(id) {
		return fmt.Errorf("operation id %q: 32 hex digits", id)
	}

	gone := filepath.Join(j.Dir, removingDirPf+id)
	if err := os.Rename(j.path(id), gone); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}

		return err
	}

	if err := fsx.SyncDir(j.Dir); err != nil {
		return err
	}

	return os.RemoveAll(gone)
}

// The copy: shared is a symbolic link to views/<name>, a folder of read-only files built whole beside the one it replaces;
// views/<name>.json says which revision it is and what each of its files holds. A refresh moves the link in one step.
const (
	viewsDir = "views"
	cacheDir = "cache"
)

// viewManifest is what a view of the copy holds.
type viewManifest struct {
	Rev   string `json:"rev"`
	Files []File `json:"files"`
}

// current is the view shared points to and its manifest; none is an empty name.
func (o Org) current() (string, viewManifest) {
	target, err := os.Readlink(o.View())
	if err != nil {
		return "", viewManifest{}
	}

	name := filepath.Base(target)

	raw, err := os.ReadFile(filepath.Join(o.Dir, viewsDir, name+".json"))
	if err != nil {
		return name, viewManifest{}
	}

	var m viewManifest
	if json.Unmarshal(raw, &m) != nil {
		return name, viewManifest{}
	}

	return name, m
}

// Copy is the copy as one view: the revision it is at, the folder of that view and its files. A copy never refreshed has no
// view: an empty Dir. A later refresh puts another view in its place and takes this one's folder away, so a reader of Dir
// checks what it reads against Files and reads the next view when a file is gone.
type Copy struct {
	Rev   string
	Dir   string
	Files []File
}

// Copy is the view the copy is now.
func (o Org) Copy() Copy {
	name, m := o.current()
	if name == "" {
		return Copy{}
	}

	return Copy{Rev: m.Rev, Dir: filepath.Join(o.Dir, viewsDir, name), Files: m.Files}
}

// writeView makes the copy home's head info: the files the current view holds already are linked into the new one, the
// rest read from home (each checked against its size and SHA-256, and kept in cache/ until the view is whole, so a
// refresh cut short goes on where it stopped). It returns how many files it read from home. It is the one write to the
// space that does not ask room first: the copy follows home, whose checks held what it holds to the space's budget, and
// what it adds is counted after; a node it takes past the budget (with the files lines name kept here, and its own
// journal, which home does not count) publishes nothing and keeps no new file a line names until there is room.
func (o Org) writeView(ctx context.Context, info HeadInfo, r Remote) (int, error) {
	name, cur := o.current()
	if name != "" && cur.Rev == info.Rev && (info.Rev != "" || len(cur.Files) == 0) {
		return 0, nil
	}

	views := filepath.Join(o.Dir, viewsDir)
	cache := filepath.Join(o.Dir, cacheDir)

	for _, d := range []string{views, cache} {
		if err := fsx.MkdirAll(d, 0o700); err != nil {
			return 0, err
		}
	}

	had := map[string]string{} // sha256 → a file of the current view that holds it
	for _, f := range cur.Files {
		had[f.SHA256] = filepath.Join(views, name, filepath.FromSlash(f.Path))
	}

	next, err := os.MkdirTemp(views, shortRev(info.Rev)+"-")
	if err != nil {
		return 0, err
	}

	keep := false

	defer func() {
		if !keep {
			_ = removeTree(next)
		}
	}()

	if err := os.Chmod(next, 0o755); err != nil {
		return 0, err
	}

	fetched := 0
	seen := map[string]bool{}

	for _, f := range info.Files {
		if err := CheckPath(f.Path); err != nil {
			return fetched, fmt.Errorf("home's head holds %w", err)
		}

		if !shaRe.MatchString(f.SHA256) || f.Size < 0 || f.Size > MaxFile {
			return fetched, fmt.Errorf("home's head names %s with sha256 %q and %d bytes", f.Path, f.SHA256, f.Size)
		}

		if seen[fold(f.Path)] {
			return fetched, fmt.Errorf("home's head names %s twice", f.Path)
		}

		seen[fold(f.Path)] = true

		dst := filepath.Join(next, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fetched, err
		}

		src, ok := had[f.SHA256]
		if !ok || !sameContent(src, f) {
			src = filepath.Join(cache, f.SHA256)

			if !sameContent(src, f) {
				b, err := r.Read(ctx, "", f)
				if err != nil {
					return fetched, fmt.Errorf("%s: %w", f.Path, err)
				}

				if int64(len(b)) != f.Size || Sum(b) != f.SHA256 {
					return fetched, fmt.Errorf("%s: what home sent is not the %s of sha256 %s its head names", f.Path, FormatSize(f.Size), shortRev(f.SHA256))
				}

				if err := fsx.WriteFile(src, b, 0o444); err != nil {
					return fetched, err
				}

				fetched++
			}
		}

		if err := os.Link(src, dst); err != nil {
			if err := copyFile(src, dst); err != nil {
				return fetched, err
			}
		}
	}

	raw, err := json.Marshal(viewManifest{Rev: info.Rev, Files: info.Files})
	if err != nil {
		return fetched, err
	}

	newName := filepath.Base(next)
	if err := fsx.WriteFile(filepath.Join(views, newName+".json"), raw, 0o600); err != nil {
		return fetched, err
	}

	if err := readOnly(next); err != nil {
		return fetched, err
	}

	if err := o.point(filepath.Join(viewsDir, newName)); err != nil {
		return fetched, err
	}

	keep = true

	// What the new view does not need any more: the views before it, and the content read for it.
	entries, _ := os.ReadDir(views)
	for _, e := range entries {
		if e.Name() != newName && e.Name() != newName+".json" {
			_ = removeTree(filepath.Join(views, e.Name()))
		}
	}

	_ = removeTree(cache)

	return fetched, nil
}

// point moves shared to target (relative to the space's folder) in one step.
func (o Org) point(target string) error {
	tmp := filepath.Join(o.Dir, ".shared-"+NewOpID())
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}

	if fi, err := os.Lstat(o.View()); err == nil && fi.IsDir() {
		// A folder where the link goes (made by hand): it was never the copy, and goes.
		if err := removeTree(o.View()); err != nil {
			_ = os.Remove(tmp)

			return err
		}
	}

	if err := os.Rename(tmp, o.View()); err != nil {
		_ = os.Remove(tmp)

		return err
	}

	return fsx.SyncDir(o.Dir)
}

// sameContent reports whether the file at p is f's content: its size and SHA-256.
func sameContent(p string, f File) bool {
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != f.Size {
		return false
	}

	b, err := os.ReadFile(p)

	return err == nil && Sum(b) == f.SHA256
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}

	return os.WriteFile(dst, b, 0o444)
}

// readOnly makes the files under dir 0444 and its folders 0555, the deepest first.
func readOnly(dir string) error {
	var dirs []string

	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() {
			dirs = append(dirs, p)

			return nil
		}

		return os.Chmod(p, 0o444)
	})
	if err != nil {
		return err
	}

	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))

	for _, d := range dirs {
		if err := os.Chmod(d, 0o555); err != nil {
			return err
		}
	}

	return nil
}

// removeTree removes dir and what it holds, read-only folders too.
func removeTree(dir string) error {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}

		return nil
	})

	return os.RemoveAll(dir)
}

// The log: every revision of the space this node's copy has seen, oldest first, one JSON line each in log.jsonl. A
// refresh adds what came after the last one; a log that is not the start of home's history any more is written again.
const logFile = "log.jsonl"

// Log is the revisions of the space this node holds, oldest first.
func (o Org) Log() ([]Revision, error) {
	f, err := os.Open(filepath.Join(o.Dir, logFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	var out []Revision

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)

	for sc.Scan() {
		var r Revision
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil || r.Rev == "" {
			continue
		}

		out = append(out, r)
	}

	return out, sc.Err()
}

// syncLog brings the log up to home's history and returns how many revisions it added.
func (o Org) syncLog(ctx context.Context, r Remote) (int, error) {
	have, err := o.Log()
	if err != nil {
		return 0, err
	}

	since := ""
	if len(have) > 0 {
		since = have[len(have)-1].Rev
	}

	var got []Revision

	for {
		revs, more, err := r.Log(ctx, since)
		if err != nil {
			return 0, err
		}

		if len(revs) == 0 {
			break
		}

		got = append(got, revs...)
		since = revs[len(revs)-1].Rev

		if !more {
			break
		}
	}

	if len(got) == 0 {
		return 0, nil
	}

	// Home's history from its start, not after the last revision held: the log held is no part of it, and goes.
	if len(have) > 0 && got[0].Parent != have[len(have)-1].Rev {
		have = nil
	}

	var b strings.Builder

	for _, rev := range append(have, got...) {
		raw, err := json.Marshal(rev)
		if err != nil {
			return 0, err
		}

		b.Write(raw)
		b.WriteByte('\n')
	}

	if err := fsx.WriteFile(filepath.Join(o.Dir, logFile), []byte(b.String()), 0o600); err != nil {
		return 0, err
	}

	return len(got), nil
}

// Touches reports whether the revision changed p: put it, removed it, moved it away or onto it; or, for a folder, a
// path under it.
func (r Revision) Touches(p string) bool {
	p = strings.TrimSuffix(p, "/")

	under := func(q string) bool { return q != "" && (q == p || strings.HasPrefix(q, p+"/")) }

	for _, it := range r.Items {
		if under(it.Path) || under(it.From) {
			return true
		}
	}

	for _, c := range r.Conflicts {
		if under(c.Path) || under(c.Copy) {
			return true
		}
	}

	return false
}

// Describe is what the revision changed, in a few words, and the conflicts home settled in it.
func (r Revision) Describe() string {
	parts := []string{}
	if len(r.Items) > 0 {
		parts = append(parts, Operation{Items: r.Items}.Describe())
	}

	for _, c := range r.Conflicts {
		parts = append(parts, c.Describe())
	}

	if len(parts) == 0 {
		return "no change"
	}

	return strings.Join(parts, "; ")
}

// refreshNote is when this node last tried to refresh its copy, and what stopped it.
type refreshNote struct {
	At  time.Time `json:"at"`
	Err string    `json:"err,omitempty"`
}

// NoteRefresh keeps when a refresh ran and what stopped it, for space status and for the beat to wait between tries.
func (o Org) NoteRefresh(at time.Time, err error) error {
	n := refreshNote{At: at.UTC()}
	if err != nil {
		n.Err = err.Error()
	}

	raw, merr := json.Marshal(n)
	if merr != nil {
		return merr
	}

	if err := fsx.MkdirAll(o.Dir, 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(filepath.Join(o.Dir, "refresh.json"), append(raw, '\n'), 0o600)
}

// LastRefresh is when this node last tried to refresh its copy and what stopped it; zero when it never did.
func (o Org) LastRefresh() (time.Time, string) {
	raw, err := os.ReadFile(filepath.Join(o.Dir, "refresh.json"))
	if err != nil {
		return time.Time{}, ""
	}

	var n refreshNote
	if json.Unmarshal(raw, &n) != nil {
		return time.Time{}, ""
	}

	return n.At, n.Err
}
