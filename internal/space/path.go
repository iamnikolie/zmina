// Package space is an organization's shared space: a folder with history whose home is the declaration's home node,
// with a full copy on every node of a member crew. Roles publish into it explicitly, one operation at a time; editing
// the copy does nothing.
//
// This package is the space's format on one machine: the operation a role publishes and its journal, the rules a
// path and a file must meet, the scanner run on the bytes published, the accounting against the space's budget, and a
// node's export of its crews' task cards (given to it as cards: it reads no ledger). It
// knows no crew file, no node and no network: the organization's name, the publishing crew and the declaration's budget
// are given to it.
package space

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	// MaxSegment is the longest a segment of a path may be, in bytes.
	MaxSegment = 255
	// MaxDepth is how many segments a path may have, its shelf included.
	MaxDepth = 16
	// Common is the shelf every member role publishes to.
	Common = "common"
	// Tasks is the reserved folder of a shelf, <shelf>/tasks/, written only by a node's task export.
	Tasks = "tasks"
	// Seats is the folder of a crew's shelf its roles' seat folders are kept in, <crew>/seats/<role>/: written by the sync of
	// each role's folder, never by a role's own publication.
	Seats = "seats"
)

// PathError is a path the space does not take, and why.
type PathError struct {
	Path string
	Why  string
}

func (e *PathError) Error() string { return fmt.Sprintf("path %q: %s", e.Path, e.Why) }

// CheckPath says whether p is a path the space can hold: a shelf and a name under it, segments of ASCII letters,
// digits, '.', '_', ' ' and '-' joined by '/', each at most MaxSegment bytes and at most MaxDepth of them; no '.' or
// '..' segment, no '.git' segment in any case, nothing absolute. Letters outside ASCII are refused: two names that
// differ only in their Unicode normalization (NFC and NFD) would look the same and be two files, so a path is NFC
// because it is ASCII. Whether p collides with a path the space already holds is Tree.Check's.
func CheckPath(p string) error {
	bad := func(why string, args ...any) error { return &PathError{Path: p, Why: fmt.Sprintf(why, args...)} }

	switch {
	case p == "":
		return bad("empty")
	case !utf8.ValidString(p):
		return bad("not UTF-8")
	case strings.HasPrefix(p, "/"):
		return bad("absolute: a path in the space starts with its shelf, <crew>/ or common/")
	case strings.Contains(p, `\`):
		return bad(`'\' is not a separator here: segments are joined by '/'`)
	}

	segs := strings.Split(p, "/")
	if len(segs) > MaxDepth {
		return bad("%d segments, and a path has at most %d", len(segs), MaxDepth)
	}

	if len(segs) < 2 {
		return bad("a file sits on a shelf: <crew>/<name> or common/<name>")
	}

	for _, s := range segs {
		if err := checkSegment(s); err != "" {
			return bad("%s", err)
		}
	}

	return nil
}

// checkSegment is why one segment of a path is refused, empty when it is not.
func checkSegment(s string) string {
	switch {
	case s == "":
		return "an empty segment ('//', or '/' at the end)"
	case s == "." || s == "..":
		return fmt.Sprintf("segment %q: no '.' or '..' (a path never leaves its shelf)", s)
	case strings.EqualFold(s, ".git"):
		return fmt.Sprintf("segment %q: .git is the history's, never a file's", s)
	case len(s) > MaxSegment:
		return fmt.Sprintf("a segment of %d bytes, and one has at most %d", len(s), MaxSegment)
	case s[0] == ' ' || s[len(s)-1] == ' ':
		return fmt.Sprintf("segment %q starts or ends with a space", s)
	}

	for _, r := range s {
		if allowed(r) {
			continue
		}

		if r >= utf8.RuneSelf {
			return fmt.Sprintf("segment %q has %q: names are ASCII letters, digits, '.', '_', ' ' and '-' (a letter outside ASCII can "+
				"look the same as another in a different Unicode normalization, NFC or NFD, and be another file)", s, r)
		}

		return fmt.Sprintf("segment %q has %q: names are ASCII letters, digits, '.', '_', ' ' and '-'", s, r)
	}

	return ""
}

func allowed(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == ' ' || r == '-'
}

// Shelf is the shelf p is on: its first segment.
func Shelf(p string) string {
	shelf, _, _ := strings.Cut(p, "/")

	return shelf
}

// Reserved reports whether p is a shelf's task export, <shelf>/tasks or anything under it, in any case.
func Reserved(p string) bool {
	segs := strings.Split(p, "/")

	return len(segs) >= 2 && strings.EqualFold(segs[1], Tasks)
}

// SeatPath reports whether p is in a crew's seat folders, <crew>/seats or anything under it, in any case; common/ has none.
func SeatPath(p string) bool {
	segs := strings.Split(p, "/")

	return len(segs) >= 2 && !strings.EqualFold(segs[0], Common) && strings.EqualFold(segs[1], Seats)
}

// SeatShelf is where the seat folder of crew's role is kept in the space.
func SeatShelf(crew, role string) string { return crew + "/" + Seats + "/" + role }

// CheckWrite says whether a role of crew may write p: its own shelf or common/, never a shelf's tasks/ folder (that is
// its node's task export). p must already pass CheckPath. Home checks the same again for every write; the check here
// only says it early.
func CheckWrite(crew, p string) error {
	if Reserved(p) {
		return &PathError{Path: p, Why: fmt.Sprintf("%s/%s/ is the task export's: only a node's exporter writes it, never a role", Shelf(p), Tasks)}
	}

	switch Shelf(p) {
	case crew, Common:
		return nil
	}

	return &PathError{Path: p, Why: fmt.Sprintf("shelf %s/ is crew %s's: a role of %s writes %s/ or %s/", Shelf(p), Shelf(p), crew, crew, Common)}
}

// fold is the key two paths collide on: the same letters in any case. A path is ASCII (CheckPath), so this is the whole
// of a case-insensitive file system's view of it, and NFC and NFD are the same.
func fold(p string) string { return strings.ToLower(p) }
