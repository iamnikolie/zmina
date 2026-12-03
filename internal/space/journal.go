package space

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// Journal is the publications of one organization this node has made and not yet seen land: <org>/pending/<op_id>/,
// each written whole before anything is sent. A publication home refused moves to pending/rejected/<op_id>/ with
// why. A write a crash cut short is a hidden .staging- folder beside them, never a publication.
type Journal struct {
	Dir string
}

// Meta is what the journal keeps beside an operation: its hash, who made it (crew and node are what the envelope will
// carry; role is reported, as data) and when.
type Meta struct {
	V       int       `json:"v"`
	OpID    string    `json:"op_id"`
	Hash    string    `json:"hash"`
	Crew    string    `json:"crew"`
	Node    string    `json:"node"`
	Role    string    `json:"role"`
	Created time.Time `json:"created"`
}

// Entry is one publication in the journal.
type Entry struct {
	Op   Operation
	Meta Meta
	// Size is what the entry takes on disk: its operation, meta and blobs.
	Size int64
	// Rejected is why home refused it; empty for one that waits.
	Rejected string
}

// Rejection is the file a refused publication keeps beside it.
type Rejection struct {
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// ErrOpConflict is an operation id the journal already holds with other content: one id is one publication.
var ErrOpConflict = errors.New("an operation of this id is already journaled with other content")

const (
	opFile       = "op.json"
	metaFile     = "meta.json"
	reasonFile   = "rejected.json"
	blobDir      = "blobs"
	rejectedDir  = "rejected"
	stagingDirPf = ".staging-"
)

// Add writes op to the journal with the content of its puts (blobs, by SHA-256), whole or not at all: everything is
// staged and synced in a hidden folder that then takes the operation's name. An op_id the journal holds (waiting or
// refused) with the same hash is the same publication: Add returns it (replayed true) and writes nothing; with another
// hash it is ErrOpConflict.
func (j Journal) Add(op Operation, meta Meta, blobs map[string][]byte) (Entry, bool, error) {
	if err := op.Check(); err != nil {
		return Entry{}, false, err
	}

	hash, err := op.Hash()
	if err != nil {
		return Entry{}, false, err
	}

	meta.V, meta.OpID, meta.Hash = Version, op.OpID, hash

	if have, err := j.Get(op.OpID); err == nil {
		if have.Meta.Hash != hash {
			return Entry{}, false, fmt.Errorf("operation %s: %w", op.OpID, ErrOpConflict)
		}

		return have, true, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Entry{}, false, err
	}

	need := map[string]bool{}

	for _, it := range op.Items {
		if it.Action != ActionPut {
			continue
		}

		b, ok := blobs[it.SHA256]
		if !ok {
			return Entry{}, false, fmt.Errorf("operation %s: no content for %s", op.OpID, it.Path)
		}

		if int64(len(b)) != it.Size || Sum(b) != it.SHA256 {
			return Entry{}, false, fmt.Errorf("operation %s: the content of %s is not the %s bytes of sha256 %s it names", op.OpID, it.Path,
				FormatSize(it.Size), it.SHA256)
		}

		need[it.SHA256] = true
	}

	if err := fsx.MkdirAll(j.Dir, 0o700); err != nil {
		return Entry{}, false, err
	}

	stage, err := os.MkdirTemp(j.Dir, stagingDirPf+op.OpID+"-")
	if err != nil {
		return Entry{}, false, err
	}

	defer func() { _ = os.RemoveAll(stage) }()

	if len(need) > 0 {
		if err := os.Mkdir(filepath.Join(stage, blobDir), 0o700); err != nil {
			return Entry{}, false, err
		}

		for sum := range need {
			if err := fsx.WriteFile(filepath.Join(stage, blobDir, sum), blobs[sum], 0o600); err != nil {
				return Entry{}, false, err
			}
		}
	}

	rawOp, err := op.Encode()
	if err != nil {
		return Entry{}, false, err
	}

	rawMeta, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return Entry{}, false, err
	}

	if err := fsx.WriteFile(filepath.Join(stage, opFile), rawOp, 0o600); err != nil {
		return Entry{}, false, err
	}

	if err := fsx.WriteFile(filepath.Join(stage, metaFile), append(rawMeta, '\n'), 0o600); err != nil {
		return Entry{}, false, err
	}

	// The folder takes its name only when it is whole: a rename onto a name taken meanwhile fails, and the one there is
	// judged as above.
	if err := os.Rename(stage, j.path(op.OpID)); err != nil {
		if have, gerr := j.Get(op.OpID); gerr == nil {
			if have.Meta.Hash != hash {
				return Entry{}, false, fmt.Errorf("operation %s: %w", op.OpID, ErrOpConflict)
			}

			return have, true, nil
		}

		return Entry{}, false, err
	}

	if err := fsx.SyncDir(j.Dir); err != nil {
		return Entry{}, false, err
	}

	e, err := j.Get(op.OpID)

	return e, false, err
}

// Get reads the publication of id, waiting or refused; one the journal does not hold is fs.ErrNotExist. An entry
// whose operation does not read, or does not hash to what its meta says, is an error.
func (j Journal) Get(id string) (Entry, error) {
	if !ValidOpID(id) {
		return Entry{}, fmt.Errorf("operation id %q: 32 hex digits", id)
	}

	if e, err := j.read(j.path(id)); !errors.Is(err, fs.ErrNotExist) {
		return e, err
	}

	return j.read(filepath.Join(j.Dir, rejectedDir, id))
}

func (j Journal) path(id string) string { return filepath.Join(j.Dir, id) }

func (j Journal) read(dir string) (Entry, error) {
	rawOp, err := os.ReadFile(filepath.Join(dir, opFile))
	if err != nil {
		return Entry{}, err
	}

	op, err := Decode(rawOp)
	if err != nil {
		return Entry{}, fmt.Errorf("%s: %w", dir, err)
	}

	rawMeta, err := os.ReadFile(filepath.Join(dir, metaFile))
	if err != nil {
		return Entry{}, fmt.Errorf("%s: %w", dir, err)
	}

	var meta Meta
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		return Entry{}, fmt.Errorf("%s: %w", filepath.Join(dir, metaFile), err)
	}

	if hash := Sum(rawOp); meta.Hash != hash || meta.OpID != op.OpID || filepath.Base(dir) != op.OpID {
		return Entry{}, fmt.Errorf("%s: its operation is not the one its meta names", dir)
	}

	e := Entry{Op: op, Meta: meta}

	if raw, err := os.ReadFile(filepath.Join(dir, reasonFile)); err == nil {
		var r Rejection
		if json.Unmarshal(raw, &r) == nil {
			e.Rejected = r.Reason
		}

		if e.Rejected == "" {
			e.Rejected = "refused"
		}
	}

	e.Size, _ = dirSize(dir)

	return e, nil
}

// Blob is the content a put of e names by sum, checked against it.
func (j Journal) Blob(e Entry, sum string) ([]byte, error) {
	dir := j.path(e.Op.OpID)
	if e.Rejected != "" {
		dir = filepath.Join(j.Dir, rejectedDir, e.Op.OpID)
	}

	if !shaRe.MatchString(sum) {
		return nil, fmt.Errorf("sha256 %q is not 64 lowercase hex digits", sum)
	}

	b, err := os.ReadFile(filepath.Join(dir, blobDir, sum))
	if err != nil {
		return nil, err
	}

	if Sum(b) != sum {
		return nil, fmt.Errorf("operation %s: blob %s does not hash to its name", e.Op.OpID, sum)
	}

	return b, nil
}

// List is the publications that wait to land, oldest first; a folder that is not a whole entry is left out.
func (j Journal) List() ([]Entry, error) { return j.list(j.Dir) }

// Rejected is the publications home refused, oldest first.
func (j Journal) Rejected() ([]Entry, error) { return j.list(filepath.Join(j.Dir, rejectedDir)) }

func (j Journal) list(dir string) ([]Entry, error) {
	names, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var out []Entry

	for _, n := range names {
		if !n.IsDir() || !ValidOpID(n.Name()) {
			continue
		}

		e, err := j.read(filepath.Join(dir, n.Name()))
		if err != nil {
			return nil, err
		}

		out = append(out, e)
	}

	sort.SliceStable(out, func(a, b int) bool {
		if !out[a].Meta.Created.Equal(out[b].Meta.Created) {
			return out[a].Meta.Created.Before(out[b].Meta.Created)
		}

		return out[a].Op.OpID < out[b].Op.OpID
	})

	return out, nil
}

// Reject moves the waiting publication id to pending/rejected/ with why: the author's own file is not touched and
// nothing in the space is undone. A publication already refused stays as it is.
func (j Journal) Reject(id, reason string) error {
	e, err := j.Get(id)
	if err != nil {
		return err
	}

	if e.Rejected != "" {
		return nil
	}

	raw, err := json.MarshalIndent(Rejection{Reason: reason, At: time.Now().UTC()}, "", "  ")
	if err != nil {
		return err
	}

	if err := fsx.WriteFile(filepath.Join(j.path(id), reasonFile), append(raw, '\n'), 0o600); err != nil {
		return err
	}

	dir := filepath.Join(j.Dir, rejectedDir)
	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	if err := os.Rename(j.path(id), filepath.Join(dir, id)); err != nil {
		return err
	}

	if err := fsx.SyncDir(dir); err != nil {
		return err
	}

	return fsx.SyncDir(j.Dir)
}

// Usage is what the journal takes: its entries, waiting and refused, and the staging a crash left.
func (j Journal) Usage() (journal, staging int64, err error) {
	names, err := os.ReadDir(j.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, nil
	}

	if err != nil {
		return 0, 0, err
	}

	for _, n := range names {
		n2, err := dirSize(filepath.Join(j.Dir, n.Name()))
		if err != nil {
			return 0, 0, err
		}

		if strings.HasPrefix(n.Name(), stagingDirPf) {
			staging += n2
		} else {
			journal += n2
		}
	}

	return journal, staging, nil
}

// dirSize is the bytes of the regular files under dir (dir itself when it is a file).
func dirSize(dir string) (int64, error) {
	var n int64

	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}

			return err
		}

		if d.Type().IsRegular() {
			fi, err := d.Info()
			if err == nil {
				n += fi.Size()
			}
		}

		return nil
	})

	return n, err
}
