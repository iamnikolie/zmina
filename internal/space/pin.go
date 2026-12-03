package space

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// A line naming a file at a revision goes to its role once this node keeps that file's content as it was at that
// revision, read-only and apart from the copy, so a later revision that changes or removes the file leaves it as named.
// pinned/ keeps each content once, whatever revisions and paths name it: pinned/<sha256>/<name>, the name that of the
// first file kept with it. It comes from the copy's view when the view holds the same content (a link to the view's
// file), else a refresh reads it from home at that revision, or copies it from the view. Either way it is kept only once
// the space has room for it whole (room, under the space's lock, before anything is written), and counts whole from
// then on, also while it is the same file as the view's; it is never pruned, as the history it comes from is not. What
// a line waits for and is not kept yet is written in want/, which the refresh reads (whatever crew of this node
// refreshes the copy), with why it still waits when the space had no room for it.
const (
	pinnedDir = "pinned"
	wantDir   = "want"
)

// ErrNoFile is a reference to a revision the copy has at which its path is no file.
var ErrNoFile = errors.New("no file at that revision in this node's copy of the log")

// Kept is where this node keeps the content of the file r names, and whether it does, whole.
func (o Org) Kept(r Ref) (string, bool) {
	f, ok, err := o.At(r.Rev, r.Path)
	if err != nil || !ok {
		return "", false
	}

	return o.kept(f)
}

// kept is the file of pinned/ that holds f's content whole, and whether there is one.
func (o Org) kept(f File) (string, bool) {
	dir, ok := o.contentDir(f)
	if !ok {
		return "", false
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}

	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}

		if p := filepath.Join(dir, e.Name()); sameContent(p, f) {
			return p, true
		}
	}

	return "", false
}

// contentDir is the folder of pinned/ for f's content; false when the log gives it no SHA-256.
func (o Org) contentDir(f File) (string, bool) {
	return filepath.Join(o.Dir, pinnedDir, f.SHA256), shaRe.MatchString(f.SHA256)
}

// Pin reports whether this node keeps the content of the file r names, whole: the size and SHA-256 the copy's log gives
// the file at r's revision. When it is not kept and the copy's view holds the same content, it is kept from there now,
// when the space has room for it within budget; else it is wanted, for the next refresh to keep, with why when the space
// has no room for it. A revision the copy does not have yet is not kept (false, and wanted); one at which the path is no
// file is ErrNoFile.
func (o Org) Pin(r Ref, budget int64) (bool, error) {
	if !r.Full() {
		return false, fmt.Errorf("%s: a revision named by a prefix of it is not kept", r)
	}

	_, ok, err := o.local(r, budget)

	var full *QuotaError

	switch {
	case errors.Is(err, ErrNoRevision) || (err == nil && !ok):
		return false, o.want(r, "")
	case errors.As(err, &full):
		return false, o.want(r, noRoom(full))
	case err == nil:
		// Kept now: what waited for it, and why, is over.
		_ = os.Remove(o.wantPath(r))
	}

	return ok, err
}

// local keeps r's content from what this node holds: kept already, or, when the space has room for it within budget (a
// QuotaError when not), a link to the copy's view holding the same content. It returns the file r names as the copy's
// log gives it, and whether its content is kept now.
func (o Org) local(r Ref, budget int64) (File, bool, error) {
	f, ok, err := o.At(r.Rev, r.Path)

	switch {
	case err != nil:
		return File{}, false, err
	case !ok:
		return File{}, false, fmt.Errorf("%s: %w", r, ErrNoFile)
	}

	if _, ok := o.kept(f); ok {
		return f, true, nil
	}

	if view := o.viewFile(r); sameContent(view, f) {
		var full *QuotaError

		switch err := o.linkPinned(f, filepath.Base(r.Path), view, budget); {
		case err == nil:
			return f, true, nil
		case errors.As(err, &full):
			return f, false, err
		}
	}

	return f, false, nil
}

func (o Org) viewFile(r Ref) string { return filepath.Join(o.View(), filepath.FromSlash(r.Path)) }

// PinWanted keeps what lines wait for and this node does not keep yet, read from home at its revision (or copied from
// the copy's view, when a link to it could not be made) once the space has room for it, within budget: one at a
// revision the copy does not have yet stays wanted; one the copy's log says is no file is wanted no more; one the
// space has no room for stays wanted with why, for the line's hold to say, and is not read. It returns how many it read
// from home; one it could not read stays wanted, and the first such error is returned after the rest were tried.
func (o Org) PinWanted(ctx context.Context, rm Remote, budget int64) (int, error) {
	dir := filepath.Join(o.Dir, wantDir)

	names, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}

	if err != nil {
		return 0, err
	}

	n := 0

	var first error

	for _, e := range names {
		if err := ctx.Err(); err != nil {
			return n, err
		}

		p := filepath.Join(dir, e.Name())

		w, r, err := readWant(p)
		if err != nil {
			_ = os.Remove(p)

			continue
		}

		read, err := o.pinFrom(ctx, rm, r, budget)

		var full *QuotaError

		switch {
		case errors.Is(err, ErrNoRevision):
		case errors.Is(err, ErrNoFile):
			_ = os.Remove(p)
		case errors.As(err, &full):
			if why := noRoom(full); w.Why != why {
				_ = writeWant(p, Wanted{Ref: w.Ref, Why: why})
			}
		case err != nil:
			first = cmp.Or(first, fmt.Errorf("%s: %w", r, err))

			if w.Why != "" {
				_ = writeWant(p, Wanted{Ref: w.Ref})
			}
		default:
			_ = os.Remove(p)

			if read {
				n++
			}
		}
	}

	return n, first
}

// noRoom is why a file a line names is not kept while the space has no room for it.
func noRoom(e *QuotaError) string {
	return fmt.Sprintf("the space has no room to keep it here: it holds %s of %s usable (budget %s, %d%% kept for metadata), "+
		"and the file is %s; history and the files kept for lines are never pruned, so it waits until the owner raises space_max", FormatSize(e.Have),
		FormatSize(e.Usable), FormatSize(e.Full), ReservePercent, FormatSize(e.Add))
}

// pinFrom keeps r's content, from what this node holds when it can, else read from home at r's revision, once the
// space has room for it. It reports whether it read from home.
func (o Org) pinFrom(ctx context.Context, rm Remote, r Ref, budget int64) (bool, error) {
	f, ok, err := o.local(r, budget)
	if err != nil || ok {
		return false, err
	}

	// Nothing is read for content the space has no room for now; the write checks again, under the lock.
	if _, err := o.room(budget, f.Size); err != nil {
		return false, err
	}

	read := false

	b, err := os.ReadFile(o.viewFile(r))
	if err != nil || int64(len(b)) != f.Size || Sum(b) != f.SHA256 {
		if b, err = rm.Read(ctx, r.Rev, f); err != nil {
			return false, err
		}

		read = true
	}

	if int64(len(b)) != f.Size || Sum(b) != f.SHA256 {
		return false, fmt.Errorf("what home sent is not the %s of sha256 %s revision %s names", FormatSize(f.Size),
			shortRev(f.SHA256), shortRev(r.Rev))
	}

	return read, o.keepCopy(f, filepath.Base(r.Path), b, budget)
}

// errLinkMoved is a link to the view's file that does not hold the content it was made for: a refresh replaced the view
// between the look and the link.
var errLinkMoved = errors.New("the copy's view changed while the file was linked")

// linkPinned keeps f's content as a link to src, the copy's view's file holding it, when the space has room for it
// whole within budget: it counts whole from then on, also while the view holds the same file. The link is checked
// against f's size and SHA-256 before it takes its name, so a view a refresh replaced meanwhile leaves nothing kept.
// Under the space's lock, so a content is kept once and two writes cannot both take the last of the room.
func (o Org) linkPinned(f File, name, src string, budget int64) error {
	dir, ok := o.contentDir(f)
	if !ok {
		return fmt.Errorf("%s: no SHA-256 to keep it by", f.Path)
	}

	return o.Lock(func() error {
		if _, ok := o.kept(f); ok {
			return nil
		}

		if _, err := o.room(budget, f.Size); err != nil {
			return err
		}

		if err := fsx.MkdirAll(dir, 0o700); err != nil {
			return err
		}

		dst := filepath.Join(dir, name)
		tmp := filepath.Join(dir, "."+name+".link")
		_ = os.Remove(tmp)

		if err := os.Link(src, tmp); err != nil {
			_ = os.Remove(dir)

			return err
		}

		if !sameContent(tmp, f) {
			_ = os.Remove(tmp)
			_ = os.Remove(dir)

			return fmt.Errorf("%s: %w", f.Path, errLinkMoved)
		}

		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			_ = os.Remove(dir)

			return err
		}

		return fsx.SyncDir(dir)
	})
}

// keepCopy writes b, f's content, read-only, as the one copy of it pinned/ keeps, when the space has room for it within
// budget: the check and the write are one step under the space's lock, so two at once (or a publication) cannot both
// take the last of it. The write's temporary file is within the room checked, and counts as pinned while it is there.
func (o Org) keepCopy(f File, name string, b []byte, budget int64) error {
	dir, ok := o.contentDir(f)
	if !ok {
		return fmt.Errorf("%s: no SHA-256 to keep it by", f.Path)
	}

	if int64(len(b)) != f.Size || Sum(b) != f.SHA256 {
		return fmt.Errorf("%s: the content is not the one its revision names", f.Path)
	}

	return o.Lock(func() error {
		if _, ok := o.kept(f); ok {
			return nil
		}

		if _, err := o.room(budget, f.Size); err != nil {
			return err
		}

		if err := fsx.MkdirAll(dir, 0o700); err != nil {
			return err
		}

		if err := fsx.WriteFile(filepath.Join(dir, name), b, 0o444); err != nil {
			_ = os.Remove(dir)

			return err
		}

		return nil
	})
}

// pinnedSize is the room pinned/ takes: each of its files whole and once (two names of one file count once), a
// temporary file a write left in it too; and shared, how much of it is the same file as one of the copy's view (a link
// to it), which the view's size counts as well.
func (o Org) pinnedSize() (n, shared int64, err error) {
	inView := map[fileID]bool{}

	if root, err := filepath.EvalSymlinks(o.View()); err == nil {
		if err := walkFiles(root, func(id fileID, _ int64) { inView[id] = true }); err != nil {
			return 0, 0, err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return 0, 0, err
	}

	seen := map[fileID]bool{}

	err = walkFiles(filepath.Join(o.Dir, pinnedDir), func(id fileID, size int64) {
		if seen[id] {
			return
		}

		seen[id] = true
		n += size

		if inView[id] {
			shared += size
		}
	})

	return n, shared, err
}

// fileID is a file on disk, whatever names it has.
type fileID struct{ dev, ino uint64 }

// walkFiles calls fn with each regular file under dir, by what it is and its size; no dir is none.
func walkFiles(dir string, fn func(fileID, int64)) error {
	return filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}

			return err
		}

		if !d.Type().IsRegular() {
			return nil
		}

		fi, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}

		if err != nil {
			return err
		}

		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("%s: no device and inode", fi.Name())
		}

		fn(fileID{dev: uint64(st.Dev), ino: st.Ino}, fi.Size()) //nolint:unconvert,gosec // int32 on darwin, uint64 on linux

		return nil
	})
}

// Wanted is a file a line names that this node does not keep yet: the reference, and why it still waits when the space
// had no room for it ("" when nothing was found in the way, or it was not looked at yet).
type Wanted struct {
	Ref string `json:"ref"`
	Why string `json:"why,omitempty"`
}

func (o Org) wantPath(r Ref) string {
	return filepath.Join(o.Dir, wantDir, Sum([]byte(r.String()))[:32]+".json")
}

// want writes r in want/, for a refresh to keep it, with why it waits when why says (a record there keeps its own
// otherwise).
func (o Org) want(r Ref, why string) error {
	p := o.wantPath(r)
	if w, _, err := readWant(p); err == nil && (why == "" || w.Why == why) {
		return nil
	}

	return writeWant(p, Wanted{Ref: r.String(), Why: why})
}

// Wanted are the files lines name that this node does not keep yet, by reference, and why each still waits.
func (o Org) Wanted() ([]Wanted, error) {
	names, err := os.ReadDir(filepath.Join(o.Dir, wantDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var out []Wanted

	for _, e := range names {
		if w, _, err := readWant(filepath.Join(o.Dir, wantDir, e.Name())); err == nil {
			out = append(out, w)
		}
	}

	slices.SortFunc(out, func(a, b Wanted) int { return strings.Compare(a.Ref, b.Ref) })

	return out, nil
}

// Waits is why the file r names is wanted and not kept yet, as the last refresh found: "" when it found nothing in the
// way, or did not look at it yet.
func (o Org) Waits(r Ref) string {
	w, _, err := readWant(o.wantPath(r))
	if err != nil {
		return ""
	}

	return w.Why
}

func writeWant(p string, w Wanted) error {
	if err := fsx.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}

	raw, err := json.Marshal(w)
	if err != nil {
		return err
	}

	return fsx.WriteFile(p, raw, 0o600)
}

// readWant is the record of a file of want/ and the reference it names: one, whole.
func readWant(p string) (Wanted, Ref, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return Wanted{}, Ref{}, err
	}

	var w Wanted
	if err := json.Unmarshal(raw, &w); err != nil {
		return Wanted{}, Ref{}, err
	}

	refs, err := ParseRefs(w.Ref)

	switch {
	case err != nil:
		return Wanted{}, Ref{}, err
	case len(refs) != 1 || refs[0].String() != w.Ref || !refs[0].Full():
		return Wanted{}, Ref{}, fmt.Errorf("%q is no reference to a file at a whole revision", w.Ref)
	}

	return w, refs[0], nil
}
