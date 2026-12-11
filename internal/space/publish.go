package space

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// Author is who publishes: the crew and node the envelope will carry, and the role, reported.
type Author struct {
	Crew string
	Node string
	Role string
}

// ScanError is a file the scan refused: its path and what was found, by rule and line, never the value.
type ScanError struct {
	Path     string
	Findings []Finding
}

func (e *ScanError) Error() string {
	parts := make([]string, 0, len(e.Findings))
	for _, f := range e.Findings {
		parts = append(parts, f.String())
	}

	return fmt.Sprintf("%s: %s: nothing is published (a key, a token or a password stays out of the space; the scan names the rule and the line, never the value)",
		e.Path, strings.Join(parts, ", "))
}

// ArchiveError is a file refused for being an archive or a compressed file.
type ArchiveError struct {
	Path string
	Kind string
}

func (e *ArchiveError) Error() string {
	return fmt.Sprintf("%s is an archive (%s): the scan cannot look inside one, so the space takes none; unpack it and publish the files", e.Path, e.Kind)
}

// Published is what a publication left: its journal entry, whether it was one already there (replayed), and the
// space's usage before and after it.
type Published struct {
	Entry         Entry
	Replayed      bool
	Before, After Usage
}

// Publish checks op as this node can and writes it to the journal, where it waits to land at home: every path is one
// the space can hold and the author may write, no put is an archive, over MaxFile or holds a secret the scan finds,
// the operation fits the space as it will be once the publications before it land, and the space stays within budget.
// blobs are the puts' content by SHA-256. op's base is what the copy was last refreshed to. Nothing is written when a
// check fails. Home checks all of it again.
func (o Org) Publish(a Author, op Operation, blobs map[string][]byte, budget int64) (Published, error) {
	return o.publish(a, op, blobs, budget, nil)
}

// PublishOn is Publish with op based on revision base, the copy's revision its author decided on (empty: no copy then),
// rather than the copy's revision now: a refresh between the decision and the publication must not hide from home what
// another node changed meanwhile. base must be a revision the copy has been at.
func (o Org) PublishOn(a Author, op Operation, blobs map[string][]byte, budget int64, base string) (Published, error) {
	return o.publish(a, op, blobs, budget, &base)
}

func (o Org) publish(a Author, op Operation, blobs map[string][]byte, budget int64, base *string) (Published, error) {
	if op.Org != o.Name {
		return Published{}, fmt.Errorf("operation %s is for organization %s, not %s", op.OpID, op.Org, o.Name)
	}

	if err := op.Check(); err != nil {
		return Published{}, err
	}

	for _, it := range op.Items {
		for _, p := range []string{it.Path, it.From} {
			if p == "" {
				continue
			}

			if err := op.CheckAuthor(a.Crew, a.Node, p); err != nil {
				return Published{}, err
			}
		}

		if it.Action != ActionRm {
			if err := CheckTarget(it.Path); err != nil {
				return Published{}, err
			}
		}

		if it.Action == ActionMv {
			if kind, ok := Archive(it.Path, nil); ok {
				return Published{}, &ArchiveError{Path: it.Path, Kind: kind}
			}
		}

		if it.Action != ActionPut {
			continue
		}

		if err := CheckContent(it.Path, blobs[it.SHA256]); err != nil {
			return Published{}, err
		}
	}

	var out Published

	err := o.Lock(func() error {
		head, err := o.Head()
		if err != nil {
			return err
		}

		op.BaseRev = head.Rev
		if base != nil {
			op.BaseRev = *base
		}

		tree, waiting, err := o.Tree()
		if err != nil {
			return err
		}

		// A move names the content its author moves, as the copy and the publications waiting have it: home moves that
		// content, whatever another did to the source meanwhile.
		op.Items = slices.Clone(op.Items)
		seen := o.contents(waiting)

		for i, it := range op.Items {
			if f, ok := seen[it.From]; ok && it.Action == ActionMv && it.SHA256 == "" {
				op.Items[i].SHA256, op.Items[i].Size = f.SHA256, f.Size
			}
		}

		was := tree.Size()

		if err := tree.Apply(op); err != nil {
			return err
		}

		// What the publication adds is all the journal writes for it (its operation, its meta and each distinct blob once,
		// so a rm or a mv counts too), and what landing it adds while the journal still holds it: the copy's growth and
		// each distinct content once more, as the history keeps it. The space never passes its usable part.
		meta := Meta{Crew: a.Crew, Node: a.Node, Role: a.Role, Created: now()}

		add, err := Footprint(op, meta, blobs)
		if err != nil {
			return err
		}

		add += max(tree.Size()-was, 0) + NewContent(op, func(string) bool { return false })

		// The same publication again adds nothing: the journal answers it as it was, whatever room is left.
		if _, gerr := o.Journal().Get(op.OpID); gerr == nil {
			out.Before, err = o.Usage()
		} else {
			out.Before, err = o.room(budget, add)
		}

		if err != nil {
			return err
		}

		if out.Entry, out.Replayed, err = o.Journal().Add(op, meta, blobs); err != nil {
			return err
		}

		out.After, err = o.Usage()

		return err
	})

	return out, err
}

// CheckContent says whether the space takes b as the content of a file at p: at most MaxFile bytes (ErrTooBig), no archive or
// compressed file (an ArchiveError), nothing the scan finds a secret in (a ScanError). Home checks the same again.
func CheckContent(p string, b []byte) error {
	if int64(len(b)) > MaxFile {
		return tooBig(p, int64(len(b)))
	}

	if kind, ok := Archive(p, b); ok {
		return &ArchiveError{Path: p, Kind: kind}
	}

	if found := Scan(b); len(found) > 0 {
		return &ScanError{Path: p, Findings: found}
	}

	return nil
}

// ReadSource reads the file a role publishes: a regular file of at most MaxFile bytes, never through a symbolic
// link, a device, a pipe or a folder. A file swapped between its look and its read is refused.
func ReadSource(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}

	switch {
	case fi.Mode()&os.ModeSymlink != 0:
		return nil, fmt.Errorf("%s is a symbolic link: the space takes regular files only; publish the file it leads to", path)
	case fi.IsDir():
		return nil, fmt.Errorf("%s is a folder: publish its files one by one", path)
	case !fi.Mode().IsRegular():
		return nil, fmt.Errorf("%s is not a regular file (%s): the space takes regular files only", path, fi.Mode().Type())
	case fi.Size() > MaxFile:
		return nil, tooBig(path, fi.Size())
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	if open, err := f.Stat(); err != nil || !os.SameFile(fi, open) {
		return nil, fmt.Errorf("%s changed while it was read: nothing is published", path)
	}

	b, err := io.ReadAll(io.LimitReader(f, MaxFile+1))
	if err != nil {
		return nil, err
	}

	if len(b) > MaxFile {
		return nil, tooBig(path, int64(len(b)))
	}

	return b, nil
}

// ErrTooBig is a file over MaxFile.
var ErrTooBig = errors.New("over the space's file size")

func tooBig(path string, n int64) error {
	return fmt.Errorf("%s is %s, and the space takes files of %s at most: big data stays where it is, ask the role next to it: %w",
		path, FormatSize(n), FormatSize(MaxFile), ErrTooBig)
}

// contents is what each file of the space holds as this node will see it once waiting lands: the copy's view, with each
// publication waiting played over it. A copy whose view says nothing of its files gives none.
func (o Org) contents(waiting []Entry) map[string]File {
	out := map[string]File{}

	_, view := o.current()
	for _, f := range view.Files {
		out[f.Path] = f
	}

	for _, e := range waiting {
		for _, it := range e.Op.Items {
			switch it.Action {
			case ActionPut:
				out[it.Path] = File{Path: it.Path, Size: it.Size, SHA256: it.SHA256}
			case ActionRm:
				delete(out, it.Path)
			case ActionMv:
				if f, ok := out[it.From]; ok {
					delete(out, it.From)
					f.Path = it.Path
					out[it.Path] = f
				}
			}
		}
	}

	return out
}
