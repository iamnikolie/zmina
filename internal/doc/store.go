// Package doc keeps a crew's documents: reports, memos and decisions written in Markdown for the owner to read. A
// document is the sequence of its revisions, each kept whole and never rewritten; what is read on a phone, printed
// as a PDF or sent is always one revision of it. No crew state, no clock: the caller passes the time.
package doc

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// recordVersion is the format of a revision file; a reader refuses a higher one.
const recordVersion = 1

// MaxBody bounds the Markdown of one revision.
const MaxBody = 1 << 20

// Revision is one version of a document, as it was saved.
type Revision struct {
	Version int       `json:"version"`
	Doc     string    `json:"doc"`
	N       int       `json:"n"`
	Rev     string    `json:"rev"`
	Parent  string    `json:"parent,omitempty"`
	Title   string    `json:"title"`
	Body    string    `json:"body"`
	By      string    `json:"by"`
	Session string    `json:"session,omitempty"`
	Task    string    `json:"task,omitempty"`
	Note    string    `json:"note,omitempty"`
	At      time.Time `json:"at"`
}

// Short is the revision's hash as it is shown: twelve hex digits.
func (r Revision) Short() string { return short(r.Rev) }

func short(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}

	return rev
}

// Seen is the revision the owner last opened.
type Seen struct {
	N   int       `json:"n"`
	Rev string    `json:"rev"`
	At  time.Time `json:"at"`
}

// Store is the documents of one crew, under dir (the crew's docs directory).
type Store struct {
	Dir string
}

// SaveOpts is who saves a revision and against which one.
type SaveOpts struct {
	// Base is the revision the new text was written from (a hash or its start, or the number). An existing document
	// takes a save only from its latest revision, unless Force: a text built on an older one would quietly undo what
	// was saved since.
	Base    string
	Force   bool
	By      string
	Session string
	Task    string
	Note    string
	At      time.Time
}

// StaleError is a save whose base is not the document's latest revision.
type StaleError struct {
	Doc  string
	Head Revision
	Base string
}

func (e *StaleError) Error() string {
	if e.Base == "" {
		return fmt.Sprintf("%s exists (revision %d, %s): say which revision the text was written from with --base %s, "+
			"or --force to save over it", e.Doc, e.Head.N, e.Head.Short(), e.Head.Short())
	}

	return fmt.Sprintf("%s: the text was written from %s, but the latest revision is %d (%s, by %s): read it "+
		"(zmina doc show %s), merge, and save with --base %s", e.Doc, e.Base, e.Head.N, e.Head.Short(), e.Head.By, e.Doc,
		e.Head.Short())
}

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// ValidSlug says whether s can name a document: lower-case letters, digits and dashes, at most 64.
func ValidSlug(s string) error {
	if !slugRe.MatchString(s) {
		return fmt.Errorf("document name %q: use lower-case letters, digits and dashes (at most 64), e.g. acme-review", s)
	}

	return nil
}

func (s Store) docDir(slug string) string  { return filepath.Join(s.Dir, slug) }
func (s Store) revsDir(slug string) string { return filepath.Join(s.Dir, slug, "revs") }
func (s Store) seenPath(slug string) string {
	return filepath.Join(s.Dir, slug, "seen.json")
}

func revName(n int) string { return fmt.Sprintf("%04d.json", n) }

// Save adds a revision with body. The same text as the latest revision adds nothing and returns that one with
// changed false.
func (s Store) Save(slug, body string, o SaveOpts) (Revision, bool, error) {
	if err := ValidSlug(slug); err != nil {
		return Revision{}, false, err
	}

	body = normalizeBody(body)
	if strings.TrimSpace(body) == "" {
		return Revision{}, false, errors.New("a document needs text")
	}

	if len(body) > MaxBody {
		return Revision{}, false, fmt.Errorf("the text is %d bytes, over the %d a revision takes", len(body), MaxBody)
	}

	head, err := s.Head(slug)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Revision{}, false, err
	}

	exists := err == nil
	if exists && head.Body == body {
		return head, false, nil
	}

	if exists && !o.Force {
		if o.Base == "" || !head.Matches(o.Base) {
			return Revision{}, false, &StaleError{Doc: slug, Head: head, Base: o.Base}
		}
	}

	r := Revision{Version: recordVersion, Doc: slug, N: 1, Title: TitleOf(body, slug), Body: body, By: o.By,
		Session: o.Session, Task: o.Task, Note: strings.TrimSpace(o.Note), At: o.At.UTC().Truncate(time.Second)}
	if exists {
		r.N, r.Parent = head.N+1, head.Rev
	}

	r.Rev = revHash(r.Parent, body)

	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return Revision{}, false, err
	}

	if err := fsx.MkdirAll(s.revsDir(slug), 0o700); err != nil {
		return Revision{}, false, err
	}

	// The number is the compare-and-swap: two saves from the same base race for one name, and the second is told
	// the document moved on.
	if err := fsx.CreateFile(filepath.Join(s.revsDir(slug), revName(r.N)), append(data, '\n'), 0o600); err != nil {
		if errors.Is(err, os.ErrExist) {
			if now, herr := s.Head(slug); herr == nil {
				return Revision{}, false, &StaleError{Doc: slug, Head: now, Base: o.Base}
			}
		}

		return Revision{}, false, err
	}

	return r, true, nil
}

// revHash names a revision by its text and the revision it follows, so a text brought back is a new revision.
func revHash(parent, body string) string {
	h := sha256.New()
	h.Write([]byte(parent))
	h.Write([]byte{0})
	h.Write([]byte(body))

	return hex.EncodeToString(h.Sum(nil))
}

// normalizeBody keeps the text as written, with line ends made \n and one newline at the end.
func normalizeBody(b string) string {
	b = strings.ReplaceAll(b, "\r\n", "\n")
	b = strings.TrimRight(b, "\n") + "\n"

	return b
}

// Matches says whether ref names this revision: its number, r<number>, or its hash or a start of it (4 hex at least).
func (r Revision) Matches(ref string) bool {
	ref = strings.ToLower(strings.TrimSpace(ref))
	if n, ok := revNumber(ref); ok {
		return n == r.N
	}

	return len(ref) >= 4 && strings.HasPrefix(r.Rev, ref)
}

func revNumber(ref string) (int, bool) {
	ref = strings.TrimPrefix(ref, "r")
	if ref == "" || len(ref) > 6 {
		return 0, false
	}

	n, err := strconv.Atoi(ref)
	if err != nil || n < 1 {
		return 0, false
	}

	return n, true
}

// Log is every revision of a document, oldest first. A document that does not exist is os.ErrNotExist.
func (s Store) Log(slug string) ([]Revision, error) {
	if err := ValidSlug(slug); err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(s.revsDir(slug))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("no document %s: %w", slug, os.ErrNotExist)
		}

		return nil, err
	}

	var out []Revision

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}

		r, err := readRev(filepath.Join(s.revsDir(slug), e.Name()))
		if err != nil {
			return nil, err
		}

		out = append(out, r)
	}

	if len(out) == 0 {
		return nil, fmt.Errorf("no document %s: %w", slug, os.ErrNotExist)
	}

	sort.Slice(out, func(i, j int) bool { return out[i].N < out[j].N })

	return out, nil
}

func readRev(path string) (Revision, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Revision{}, err
	}

	var r Revision
	if err := json.Unmarshal(raw, &r); err != nil {
		return Revision{}, fmt.Errorf("%s: %w", path, err)
	}

	if r.Version > recordVersion {
		return Revision{}, fmt.Errorf("%s: written by a newer zmina (format %d)", path, r.Version)
	}

	return r, nil
}

// Head is the latest revision.
func (s Store) Head(slug string) (Revision, error) {
	log, err := s.Log(slug)
	if err != nil {
		return Revision{}, err
	}

	return log[len(log)-1], nil
}

// Get is the revision ref names (see Matches); empty ref is the latest. A hash start two revisions share is refused.
func (s Store) Get(slug, ref string) (Revision, error) {
	log, err := s.Log(slug)
	if err != nil {
		return Revision{}, err
	}

	return Find(log, slug, ref)
}

// Find is Get within one read of the log, so that what a caller takes from it agrees with itself.
func Find(log []Revision, slug, ref string) (Revision, error) {
	if len(log) == 0 {
		return Revision{}, fmt.Errorf("no document %s: %w", slug, os.ErrNotExist)
	}

	if strings.TrimSpace(ref) == "" {
		return log[len(log)-1], nil
	}

	var found []Revision

	for _, r := range log {
		if r.Matches(ref) {
			found = append(found, r)
		}
	}

	switch len(found) {
	case 0:
		return Revision{}, fmt.Errorf("%s has no revision %s (it has 1 to %d)", slug, ref, len(log))
	case 1:
		return found[0], nil
	default:
		return Revision{}, fmt.Errorf("%s: %s starts more than one revision; give more of it", slug, ref)
	}
}

// Since is the revision a page of cur marks what changed against, taken from the same read of the log as cur: the
// one ref names when given, else the one the owner read last (seen, the same number and hash). Nil when there is
// none older than cur, or when seen names no revision of log: a mark recorded after log was read (a revision saved
// and opened since) or one of another history.
func Since(log []Revision, cur Revision, ref string, seen Seen) *Revision {
	var r Revision

	if ref != "" {
		got, err := Find(log, cur.Doc, ref)
		if err != nil {
			return nil
		}

		r = got
	} else {
		i := slices.IndexFunc(log, func(r Revision) bool { return r.N == seen.N && r.Rev == seen.Rev })
		if i < 0 {
			return nil
		}

		r = log[i]
	}

	if r.N >= cur.N {
		return nil
	}

	return &r
}

// Docs is the latest revision of every document, the most recently changed first.
func (s Store) Docs() ([]Revision, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}

		return nil, err
	}

	var out []Revision

	for _, e := range entries {
		if !e.IsDir() || ValidSlug(e.Name()) != nil {
			continue
		}

		h, err := s.Head(e.Name())
		if errors.Is(err, os.ErrNotExist) {
			continue
		}

		if err != nil {
			return nil, err
		}

		out = append(out, h)
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })

	return out, nil
}

// Seen is the revision the owner last opened; zero when never.
func (s Store) Seen(slug string) (Seen, error) {
	raw, err := os.ReadFile(s.seenPath(slug))
	if errors.Is(err, os.ErrNotExist) {
		return Seen{}, nil
	}

	if err != nil {
		return Seen{}, err
	}

	var v Seen
	if err := json.Unmarshal(raw, &v); err != nil {
		return Seen{}, fmt.Errorf("%s: %w", s.seenPath(slug), err)
	}

	return v, nil
}

// MarkSeen records that the owner opened r. An older revision opened after a newer one does not move the mark back,
// also when the two are recorded at once (two tabs, two processes): the read and the write hold the document's lock.
func (s Store) MarkSeen(r Revision, at time.Time) error {
	if err := fsx.MkdirAll(s.docDir(r.Doc), 0o700); err != nil {
		return err
	}

	lock, err := os.OpenFile(filepath.Join(s.docDir(r.Doc), "seen.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}

	defer func() { _ = lock.Close() }()

	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}

	defer func() { _ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN) }()

	cur, err := s.Seen(r.Doc)
	if err != nil {
		return err
	}

	if cur.N >= r.N {
		return nil
	}

	data, err := json.Marshal(Seen{N: r.N, Rev: r.Rev, At: at.UTC().Truncate(time.Second)})
	if err != nil {
		return err
	}

	return fsx.WriteFile(s.seenPath(r.Doc), append(data, '\n'), 0o600)
}
