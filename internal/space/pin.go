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

	"github.com/iamnikolie/zmina/internal/fsx"
)

// A line naming a file at a revision goes to its role once this node keeps that file's content as it was at that
// revision: pinned/<rev>/<path>, read-only, kept apart from the copy, so a later revision that changes or removes the file
// leaves it as named. It comes from the copy's view when the view holds the same content, else a refresh reads it from
// home at that revision. What a line waits for and is not kept yet is written in want/, which the refresh reads (whatever
// crew of this node refreshes the copy).
const (
	pinnedDir = "pinned"
	wantDir   = "want"
)

// ErrNoFile is a reference to a revision the copy has at which its path is no file.
var ErrNoFile = errors.New("no file at that revision in this node's copy of the log")

// Pinned is where this node keeps the content of the file r names, as it was at r's revision.
func (o Org) Pinned(r Ref) string {
	return filepath.Join(o.Dir, pinnedDir, r.Rev, filepath.FromSlash(r.Path))
}

// Kept is where this node keeps the content of the file r names, and whether it does, whole.
func (o Org) Kept(r Ref) (string, bool) {
	f, ok, err := o.At(r.Rev, r.Path)

	return o.Pinned(r), err == nil && ok && sameContent(o.Pinned(r), f)
}

// Pin reports whether this node keeps the content of the file r names, whole: the size and SHA-256 the copy's log gives
// the file at r's revision. When it is not kept and the copy's view holds the same content, it is kept from there now;
// else it is wanted, for the next refresh to read from home. A revision the copy does not have yet is not kept (false,
// and wanted); one at which the path is no file is ErrNoFile.
func (o Org) Pin(r Ref) (bool, error) {
	if !r.Full() {
		return false, fmt.Errorf("%s: a revision named by a prefix of it is not kept", r)
	}

	_, ok, err := o.local(r)
	if errors.Is(err, ErrNoRevision) || (err == nil && !ok) {
		return false, o.want(r)
	}

	return ok, err
}

// local keeps r's content from what this node holds, without home: kept already, or the copy's view holding the same
// content. It returns the file r names as the copy's log gives it, and whether its content is kept now.
func (o Org) local(r Ref) (File, bool, error) {
	f, ok, err := o.At(r.Rev, r.Path)

	switch {
	case err != nil:
		return File{}, false, err
	case !ok:
		return File{}, false, fmt.Errorf("%s: %w", r, ErrNoFile)
	case sameContent(o.Pinned(r), f):
		return f, true, nil
	}

	if view := filepath.Join(o.View(), filepath.FromSlash(r.Path)); sameContent(view, f) {
		if o.keepPinned(r, f, view, nil) == nil {
			return f, true, nil
		}
	}

	return f, false, nil
}

// PinWanted keeps what lines wait for and this node does not keep yet, reading each from home at its revision: one at a
// revision the copy does not have yet stays wanted; one the copy's log says is no file is wanted no more. It returns how
// many it read from home; one it could not read stays wanted, and the first such error is returned after the rest were
// tried.
func (o Org) PinWanted(ctx context.Context, rm Remote) (int, error) {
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

		r, err := readWant(p)
		if err != nil {
			_ = os.Remove(p)

			continue
		}

		read, err := o.pinFrom(ctx, rm, r)

		switch {
		case errors.Is(err, ErrNoRevision):
		case errors.Is(err, ErrNoFile):
			_ = os.Remove(p)
		case err != nil:
			first = cmp.Or(first, fmt.Errorf("%s: %w", r, err))
		default:
			_ = os.Remove(p)

			if read {
				n++
			}
		}
	}

	return n, first
}

// pinFrom keeps r's content, from what this node holds when it can, else read from home at r's revision. It reports
// whether it read from home.
func (o Org) pinFrom(ctx context.Context, rm Remote, r Ref) (bool, error) {
	f, ok, err := o.local(r)
	if err != nil || ok {
		return false, err
	}

	b, err := rm.Read(ctx, r.Rev, f)
	if err != nil {
		return false, err
	}

	if int64(len(b)) != f.Size || Sum(b) != f.SHA256 {
		return false, fmt.Errorf("what home sent is not the %s of sha256 %s revision %s names", FormatSize(f.Size),
			shortRev(f.SHA256), shortRev(r.Rev))
	}

	return true, o.keepPinned(r, f, "", b)
}

// keepPinned puts r's content in its place, read-only: a link to the file src when it can, else a copy of src or b.
func (o Org) keepPinned(r Ref, f File, src string, b []byte) error {
	dst := o.Pinned(r)
	if err := fsx.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}

	if src != "" {
		tmp := dst + ".link"
		_ = os.Remove(tmp)

		if os.Link(src, tmp) == nil {
			if err := os.Rename(tmp, dst); err != nil {
				_ = os.Remove(tmp)

				return err
			}

			return nil
		}

		got, err := os.ReadFile(src)
		if err != nil {
			return err
		}

		b = got
	}

	if int64(len(b)) != f.Size || Sum(b) != f.SHA256 {
		return fmt.Errorf("%s: the content is not the one its revision names", r)
	}

	return fsx.WriteFile(dst, b, 0o444)
}

type wantRecord struct {
	Ref string `json:"ref"`
}

// want writes r in want/, for a refresh to keep it.
func (o Org) want(r Ref) error {
	p := filepath.Join(o.Dir, wantDir, Sum([]byte(r.String()))[:32]+".json")
	if _, err := os.Stat(p); err == nil {
		return nil
	}

	if err := fsx.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}

	raw, err := json.Marshal(wantRecord{Ref: r.String()})
	if err != nil {
		return err
	}

	return fsx.WriteFile(p, raw, 0o600)
}

// readWant is the reference a file of want/ names: one, whole.
func readWant(p string) (Ref, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return Ref{}, err
	}

	var w wantRecord
	if err := json.Unmarshal(raw, &w); err != nil {
		return Ref{}, err
	}

	refs, err := ParseRefs(w.Ref)

	switch {
	case err != nil:
		return Ref{}, err
	case len(refs) != 1 || refs[0].String() != w.Ref || !refs[0].Full():
		return Ref{}, fmt.Errorf("%q is no reference to a file at a whole revision", w.Ref)
	}

	return refs[0], nil
}
