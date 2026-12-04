package space

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/iamnikolie/zmina/internal/org"
)

// A handoff names a published file at a revision of the space in the text of a line: space:<org>@<rev>:<path>. The line
// waits where it is to be read until that node's copy has the revision. The path runs to the first blank, a quote or a
// bracket; a '.', ',', ';', ':', '!' or '?' that ends it is the sentence's, not the path's. So a path with a blank in it,
// or one that ends in one of those, cannot be named in a line.

// Ref is a file of the space named at a revision.
type Ref struct {
	Org  string
	Rev  string
	Path string
}

// String is the reference as a line names it.
func (r Ref) String() string { return "space:" + r.Org + "@" + r.Rev + ":" + r.Path }

// Full reports whether the reference names its revision whole, not by a prefix of it.
func (r Ref) Full() bool { return revRe.MatchString(r.Rev) }

// MinRevPrefix is the shortest prefix of a revision a writer may name it by; the writer's node makes it whole before the
// line goes.
const MinRevPrefix = 7

var (
	refRe     = regexp.MustCompile("space:([^\\s@:/]*)@([^\\s:]*):([^\\s\"'`<>()\\[\\]{}«»]*)")
	revPrefix = regexp.MustCompile(`^[0-9a-f]+$`)
)

// RefError is a reference a line names that does not read.
type RefError struct {
	Ref string
	Why string
}

func (e *RefError) Error() string { return fmt.Sprintf("%s: %s", e.Ref, e.Why) }

// ParseRefs are the references text names, each once, in the order it names them. A word of the form space:...@...:...
// that is not a reference (an organization's name, a revision of hex digits or a path the space can hold) is a
// RefError: a line naming a file it cannot point to is not a line naming none. A revision is whole (40 or 64 hex digits)
// or a prefix of at least MinRevPrefix; Full tells which.
func ParseRefs(text string) ([]Ref, error) {
	var out []Ref

	seen := map[Ref]bool{}

	for _, m := range refRe.FindAllStringSubmatchIndex(text, -1) {
		// space: inside a longer word (workspace:) names nothing.
		if m[0] > 0 && wordByte(text[m[0]-1]) {
			continue
		}

		path := strings.TrimRight(text[m[6]:m[7]], ".,;:!?")
		r := Ref{Org: text[m[2]:m[3]], Rev: text[m[4]:m[5]], Path: path}
		word := r.String()

		switch {
		case !org.ValidName(r.Org):
			return nil, &RefError{Ref: word, Why: fmt.Sprintf("%q is not an organization's name", r.Org)}
		case !revPrefix.MatchString(r.Rev) || len(r.Rev) > 64:
			return nil, &RefError{Ref: word, Why: fmt.Sprintf("%q is not a revision: hex digits, as zmina org space log shows them", r.Rev)}
		case len(r.Rev) < MinRevPrefix:
			return nil, &RefError{Ref: word, Why: fmt.Sprintf("revision %q is too short to name one: at least %d hex digits",
				r.Rev, MinRevPrefix)}
		}

		if err := CheckPath(r.Path); err != nil {
			return nil, &RefError{Ref: word, Why: err.Error()}
		}

		if !seen[r] {
			seen[r] = true

			out = append(out, r)
		}
	}

	return out, nil
}

func wordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-' || b == '.' || b == '/'
}

// ErrNoRevision is a revision the copy does not have: not in its log up to its head.
var ErrNoRevision = errors.New("not a revision this node's copy has")

// held are the revisions of the copy's log up to and including its head, oldest first: what a refresh brought whole. A
// copy never refreshed holds none; a head its log does not list is a copy whose revisions are not known, and holds none
// either (the log is written before the head, so this is a copy cut short, not one ahead of its log).
func (o Org) held() ([]Revision, Head, error) {
	head, err := o.Head()
	if err != nil || head.Rev == "" {
		return nil, head, err
	}

	log, err := o.Log()
	if err != nil {
		return nil, head, err
	}

	for i, r := range log {
		if r.Rev == head.Rev {
			return log[:i+1], head, nil
		}
	}

	return nil, head, nil
}

// Holds reports whether the copy has revision rev (whole): its log lists rev at or before its head. It returns the head the
// copy is at.
func (o Org) Holds(rev string) (bool, Head, error) {
	revs, head, err := o.held()
	if err != nil {
		return false, head, err
	}

	for _, r := range revs {
		if r.Rev == rev {
			return true, head, nil
		}
	}

	return false, head, nil
}

// Find is the revision of the copy that rev names, whole or by a prefix of it, and whether p is a file at that revision: the
// revisions up to it played in order. A prefix two revisions share names neither; one the copy does not have is
// ErrNoRevision.
func (o Org) Find(rev, p string) (Revision, bool, error) {
	revs, _, err := o.held()
	if err != nil {
		return Revision{}, false, err
	}

	at := -1

	for i, r := range revs {
		if !strings.HasPrefix(r.Rev, rev) {
			continue
		}

		if at >= 0 {
			return Revision{}, false, fmt.Errorf("revision %s: %s and %s both start so; name more of it", rev, revs[at].Rev, r.Rev)
		}

		at = i
	}

	if at < 0 {
		return Revision{}, false, fmt.Errorf("revision %s: %w", rev, ErrNoRevision)
	}

	_, ok := filesAt(revs[:at+1])[p]

	return revs[at], ok, nil
}

// At is the file p at revision rev (whole) of the copy: its size and SHA-256, as the revisions up to it, played in order,
// give them; false when p is no file there. A revision the copy does not have is ErrNoRevision.
func (o Org) At(rev, p string) (File, bool, error) {
	revs, _, err := o.held()
	if err != nil {
		return File{}, false, err
	}

	for i, r := range revs {
		if r.Rev == rev {
			f, ok := filesAt(revs[:i+1])[p]

			return f, ok, nil
		}
	}

	return File{}, false, fmt.Errorf("revision %s: %w", shortRev(rev), ErrNoRevision)
}

// filesAt are the files the revisions given leave, played in order: a put sets a file's content, a rm takes it away, a mv
// moves it with its content.
func filesAt(revs []Revision) map[string]File {
	files := map[string]File{}

	for _, r := range revs {
		for _, it := range r.Items {
			switch it.Action {
			case ActionPut:
				files[it.Path] = File{Path: it.Path, Size: it.Size, SHA256: it.SHA256}
			case ActionRm:
				delete(files, it.Path)
			case ActionMv:
				if f, ok := files[it.From]; ok {
					delete(files, it.From)

					f.Path = it.Path
					files[it.Path] = f
				}
			}
		}
	}

	return files
}
