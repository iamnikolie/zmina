// Package criteria keeps what the owner wrote for a kind of work read by meaning: the criteria a checker holds a draft to.
// One directory a kind, one file a version (v1.md, v2.md, ...), each written once and never rewritten, so a verdict that
// names a version and its sum names text that is still there. Beside each version Set keeps its record (set/v<n>.json: the
// number and the sum it wrote): a version file no record matches was not written by Set, and Owned says so. Who may call Set
// is the caller's check (zmina criteria set: the owner's hand); this package keeps files only: no crew file, no state, no
// clock.
package criteria

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// MaxSize is the most text one version holds: a checker reads it whole on every draft, under a budget.
const MaxSize = 64 << 10

// kindName is a kind's name: a short lowercase word, dashes inside, so it is a directory name everywhere.
var kindName = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// Store keeps every kind's criteria under Dir (a crew's criteria/).
type Store struct {
	Dir string
}

// Version is one version of a kind's criteria.
type Version struct {
	Kind string
	N    int
	Sum  string    // sha256 of Text, hex
	At   time.Time // when it was written (the file's time)
	Text []byte
}

// Short is the sum's first 12 characters, as zmina prints it.
func (v Version) Short() string { return v.Sum[:12] }

// ErrNone is a kind with no criteria written.
var ErrNone = errors.New("no criteria")

// CheckKind is nil for a name a kind may have.
func CheckKind(kind string) error {
	if len(kind) > 40 || !kindName.MatchString(kind) {
		return fmt.Errorf("%q is no kind's name: a lowercase word of letters and digits, dashes inside, at most 40 characters", kind)
	}

	return nil
}

// CheckText is nil for text a version may hold: not empty, UTF-8, at most MaxSize.
func CheckText(text []byte) error {
	switch {
	case len(bytes.TrimSpace(text)) == 0:
		return errors.New("the criteria are empty")
	case len(text) > MaxSize:
		return fmt.Errorf("the criteria are %d bytes, over the %d a version holds", len(text), MaxSize)
	case !utf8.Valid(text):
		return errors.New("the criteria are not UTF-8 text")
	}

	return nil
}

// Sum is the hex sha256 of text, the sum a verdict keeps.
func Sum(text []byte) string {
	h := sha256.Sum256(text)

	return hex.EncodeToString(h[:])
}

// Set writes text as the kind's next version, and its record, and gives it, changed true. Text equal to the latest
// version's writes no version and gives that one, changed false; its record is written when it has none (a set that
// stopped between the two files, or a version file Set never wrote: the caller vouches for the text now). Two writers at
// once never share a number: the one that finds its file taken takes the next.
func (s Store) Set(kind string, text []byte) (v Version, changed bool, err error) {
	if err := CheckKind(kind); err != nil {
		return Version{}, false, err
	}

	if err := CheckText(text); err != nil {
		return Version{}, false, err
	}

	dir := filepath.Join(s.Dir, kind)
	if err := fsx.MkdirAll(dir, 0o755); err != nil {
		return Version{}, false, err
	}

	// A few tries: each one that finds its number taken reads the versions again; a name taken by what is no version
	// (a directory v3.md) would be taken for ever.
	for range 8 {
		latest, err := s.Latest(kind)
		if err != nil && !errors.Is(err, ErrNone) {
			return Version{}, false, err
		}

		if err == nil && bytes.Equal(latest.Text, text) {
			if s.Owned(latest) == "" {
				return latest, false, nil
			}

			return latest, false, s.record(latest)
		}

		n := latest.N + 1

		err = fsx.CreateFile(versionPath(dir, n), text, 0o444)
		if errors.Is(err, os.ErrExist) {
			continue
		}

		if err != nil {
			return Version{}, false, err
		}

		v, err := s.Get(kind, n)
		if err != nil {
			return Version{}, false, err
		}

		return v, true, s.record(v)
	}

	return Version{}, false, fmt.Errorf("%s: no free version number in %s", kind, dir)
}

// Record is what Set kept of a version it wrote: its number and the sum of its text.
type Record struct {
	N   int    `json:"n"`
	Sum string `json:"sum"`
}

// record keeps v's record, written once. A record of v's number already there with v's sum is kept as it is; one with
// another sum is an error: the number's text is not the one Set was given.
func (s Store) record(v Version) error {
	dir := filepath.Join(s.Dir, v.Kind, "set")
	if err := fsx.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	data, err := json.Marshal(Record{N: v.N, Sum: v.Sum})
	if err != nil {
		return err
	}

	err = fsx.CreateFile(recordPath(s.Dir, v.Kind, v.N), append(data, '\n'), 0o444)
	if !errors.Is(err, os.ErrExist) {
		return err
	}

	if why := s.Owned(v); why != "" {
		return fmt.Errorf("%s v%d: %s", v.Kind, v.N, why)
	}

	return nil
}

// Owned says why v is not a version Set wrote, "" when it is: Set's record of its number must be there and name the sum
// of the text the file holds. A version file written by any other hand (a role's edit, a copy) has no record, and one
// rewritten since has another sum.
func (s Store) Owned(v Version) string {
	raw, err := os.ReadFile(recordPath(s.Dir, v.Kind, v.N))
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Sprintf("v%d was not written by zmina criteria set (no record of it)", v.N)
	}

	if err != nil {
		return fmt.Sprintf("v%d's record does not read: %v", v.N, err)
	}

	var r Record
	if err := json.Unmarshal(raw, &r); err != nil || r.N != v.N {
		return fmt.Sprintf("v%d's record does not read", v.N)
	}

	if r.Sum != v.Sum {
		return fmt.Sprintf("v%d is not the text zmina criteria set wrote (sum %s, written %s)", v.N, v.Short(), short(r.Sum))
	}

	return ""
}

// Latest is the kind's newest version; ErrNone when it has none.
func (s Store) Latest(kind string) (Version, error) {
	ns, err := s.numbers(kind)
	if err != nil {
		return Version{}, err
	}

	if len(ns) == 0 {
		return Version{}, fmt.Errorf("%s: %w", kind, ErrNone)
	}

	return s.Get(kind, ns[len(ns)-1])
}

// Get is version n of the kind.
func (s Store) Get(kind string, n int) (Version, error) {
	if err := CheckKind(kind); err != nil {
		return Version{}, err
	}

	path := versionPath(filepath.Join(s.Dir, kind), n)

	text, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Version{}, fmt.Errorf("%s has no criteria version %d", kind, n)
	}

	if err != nil {
		return Version{}, err
	}

	info, err := os.Stat(path)
	if err != nil {
		return Version{}, err
	}

	return Version{Kind: kind, N: n, Sum: Sum(text), At: info.ModTime(), Text: text}, nil
}

// Versions are the kind's versions, oldest first; none when it has none.
func (s Store) Versions(kind string) ([]Version, error) {
	ns, err := s.numbers(kind)
	if err != nil {
		return nil, err
	}

	vs := make([]Version, 0, len(ns))

	for _, n := range ns {
		v, err := s.Get(kind, n)
		if err != nil {
			return nil, err
		}

		vs = append(vs, v)
	}

	return vs, nil
}

// Kinds are the kinds with criteria written, by name. A directory whose name is no kind's, or that holds no version,
// is none.
func (s Store) Kinds() ([]string, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var kinds []string

	for _, e := range entries {
		if !e.IsDir() || CheckKind(e.Name()) != nil {
			continue
		}

		ns, err := s.numbers(e.Name())
		if err != nil {
			return nil, err
		}

		if len(ns) > 0 {
			kinds = append(kinds, e.Name())
		}
	}

	return kinds, nil
}

// numbers are the kind's version numbers, ascending; a file not named v<n>.md is none of them.
func (s Store) numbers(kind string) ([]int, error) {
	if err := CheckKind(kind); err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(filepath.Join(s.Dir, kind))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var ns []int

	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, "v") || !strings.HasSuffix(name, ".md") {
			continue
		}

		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "v"), ".md"))
		if err != nil || n < 1 || name != fmt.Sprintf("v%d.md", n) {
			continue
		}

		ns = append(ns, n)
	}

	sort.Ints(ns)

	return ns, nil
}

func versionPath(dir string, n int) string { return filepath.Join(dir, fmt.Sprintf("v%d.md", n)) }

func recordPath(dir, kind string, n int) string {
	return filepath.Join(dir, kind, "set", fmt.Sprintf("v%d.json", n))
}
