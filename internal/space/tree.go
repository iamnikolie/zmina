package space

import (
	"fmt"
	"maps"
	"sort"
	"strings"
)

// Tree is the files of the space as one node sees them: each path and its size. It says whether a new path collides
// with one held, and plays an operation over it.
type Tree struct {
	files map[string]int64
}

// NewTree is a tree of files, path to size.
func NewTree(files map[string]int64) *Tree {
	t := &Tree{files: map[string]int64{}}
	maps.Copy(t.files, files)

	return t
}

// Has reports whether the tree holds a file at p.
func (t *Tree) Has(p string) bool {
	_, ok := t.files[p]

	return ok
}

// Paths are the tree's files, sorted.
func (t *Tree) Paths() []string {
	out := make([]string, 0, len(t.files))
	for p := range t.files {
		out = append(out, p)
	}

	sort.Strings(out)

	return out
}

// Size is the sum of the tree's file sizes.
func (t *Tree) Size() int64 {
	var n int64
	for _, s := range t.files {
		n += s
	}

	return n
}

// Check says whether a file may be at p in this tree: p itself or a folder on its way must not be the same letters in
// another case as a path held (a case-insensitive file system would make the two one), a file may not stand where a
// folder is, nor a folder where a file is. A file already at p exactly is no collision: writing p replaces it.
func (t *Tree) Check(p string) error {
	held := map[string]string{} // fold → the path as held, files and folders
	dirs := map[string]bool{}

	for f := range t.files {
		held[fold(f)] = f

		for d := parent(f); d != ""; d = parent(d) {
			held[fold(d)] = d
			dirs[d] = true
		}
	}

	for d := parent(p); d != ""; d = parent(d) {
		switch h, ok := held[fold(d)]; {
		case !ok:
		case h != d:
			return &PathError{Path: p, Why: fmt.Sprintf("folder %q is %q in the space: the same letters in another case are the same folder on a case-insensitive disk", d, h)}
		case !dirs[d]:
			return &PathError{Path: p, Why: fmt.Sprintf("%q is a file in the space, not a folder", d)}
		}
	}

	switch h, ok := held[fold(p)]; {
	case !ok:
	case h != p:
		return &PathError{Path: p, Why: fmt.Sprintf("the space holds %q: the same letters in another case are the same file on a case-insensitive disk", h)}
	case dirs[p]:
		return &PathError{Path: p, Why: "a folder in the space, not a file"}
	}

	return nil
}

// Apply plays op over the tree, every item or none: a put adds or replaces a file that does not collide (Check), a
// rm takes away a file held, a mv moves a file held to a path that is free and does not collide. When Apply fails
// the tree is as it was.
func (t *Tree) Apply(op Operation) error {
	next := NewTree(t.files)

	for _, it := range op.Items {
		switch it.Action {
		case ActionPut:
			if err := next.Check(it.Path); err != nil {
				return err
			}

			next.files[it.Path] = it.Size
		case ActionRm:
			if !next.Has(it.Path) {
				return &PathError{Path: it.Path, Why: "not in the space, nor in a publication waiting to land"}
			}

			delete(next.files, it.Path)
		case ActionMv:
			n, ok := next.files[it.From]
			if !ok {
				return &PathError{Path: it.From, Why: "not in the space, nor in a publication waiting to land"}
			}

			if next.Has(it.Path) {
				return &PathError{Path: it.Path, Why: "a file is there already: rm it first, or mv to a free name"}
			}

			delete(next.files, it.From)

			if err := next.Check(it.Path); err != nil {
				return err
			}

			next.files[it.Path] = n
		default:
			return fmt.Errorf("operation %s: action %q", op.OpID, it.Action)
		}
	}

	t.files = next.files

	return nil
}

// Play is Apply for a publication that waits to land: the tree shows what it will hold once the operation lands, and
// an item the tree cannot take (a rm of a path no longer there) is passed over: it is home's to judge.
func (t *Tree) Play(op Operation) {
	for _, it := range op.Items {
		switch it.Action {
		case ActionPut:
			t.files[it.Path] = it.Size
		case ActionRm:
			delete(t.files, it.Path)
		case ActionMv:
			if n, ok := t.files[it.From]; ok {
				delete(t.files, it.From)
				t.files[it.Path] = n
			}
		}
	}
}

// parent is the folder p is in, empty for a path of one segment.
func parent(p string) string {
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return ""
	}

	return p[:i]
}
