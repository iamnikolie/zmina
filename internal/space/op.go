package space

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/iamnikolie/zmina/internal/org"
)

// Version is the operation format this zmina reads and writes; an operation of another is refused.
const Version = 1

// MaxItems is how many items one operation may carry.
const MaxItems = 1000

// The actions an item takes.
const (
	ActionPut = "put"
	ActionRm  = "rm"
	ActionMv  = "mv"
)

// Operation is one publication: every item lands, or none does. Who sent it (node and crew) is the signed envelope's,
// never a field here; the role is reported beside it, as data, never as identity. BaseRev is the revision of the space
// the author's copy had when it was made: home judges conflicts against it, not against a clock. Empty is no copy yet.
// Export marks a node's task export (export.go): it writes only <crew>/tasks/<node>/ of the crew and node that send it,
// where a role's operation never writes; it puts and removes, never moves. A role's operation leaves it out, and its
// encoding is the same as before the field was.
type Operation struct {
	V       int    `json:"v"`
	OpID    string `json:"op_id"`
	Org     string `json:"org"`
	BaseRev string `json:"base_rev"`
	Export  bool   `json:"export,omitempty"`
	Items   []Item `json:"items"`
}

// Item is one change: put a file's content at Path, rm the file at Path, or mv the file at From to Path. A put names
// its content by SHA256 and Size (the decoded bytes); a rm or a mv may name the content its author saw.
type Item struct {
	Action string `json:"action"`
	Path   string `json:"path"`
	From   string `json:"from,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Size   int64  `json:"size,omitempty"`
}

var (
	opIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
	shaRe  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	revRe  = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
)

// NewOpID is a fresh operation id: 128 random bits in hex.
func NewOpID() string {
	var b [16]byte

	_, _ = rand.Read(b[:])

	return hex.EncodeToString(b[:])
}

// ValidOpID reports whether s is an operation id: it names a folder of the journal, so nothing else is taken.
func ValidOpID(s string) bool { return opIDRe.MatchString(s) }

// Sum is the SHA-256 of data in hex, as an item names its content.
func Sum(data []byte) string {
	s := sha256.Sum256(data)

	return hex.EncodeToString(s[:])
}

// Check says whether the operation is well formed: its version, id, organization and base, and each item's action,
// paths and content; no two items touch the same path, in any case. Whether it fits the space it lands in is
// Tree.Apply's, and whether its author may write its paths CheckAuthor's.
func (op Operation) Check() error {
	switch {
	case op.V != Version:
		return fmt.Errorf("operation v %d: this zmina reads v %d only", op.V, Version)
	case !ValidOpID(op.OpID):
		return fmt.Errorf("operation id %q: 32 hex digits", op.OpID)
	case !org.ValidName(op.Org):
		return fmt.Errorf("operation %s: organization name %q", op.OpID, op.Org)
	case op.BaseRev != "" && !revRe.MatchString(op.BaseRev):
		return fmt.Errorf("operation %s: base revision %q is not a revision", op.OpID, op.BaseRev)
	case len(op.Items) == 0:
		return fmt.Errorf("operation %s: no items", op.OpID)
	case len(op.Items) > MaxItems:
		return fmt.Errorf("operation %s: %d items, and one carries at most %d", op.OpID, len(op.Items), MaxItems)
	}

	touched := map[string]string{}

	touch := func(p string) error {
		if prev, ok := touched[fold(p)]; ok {
			return fmt.Errorf("operation %s: %q and %q are the same path; an item touches a path once", op.OpID, prev, p)
		}

		touched[fold(p)] = p

		return nil
	}

	for i, it := range op.Items {
		if err := it.check(); err != nil {
			return fmt.Errorf("operation %s item %d: %w", op.OpID, i+1, err)
		}

		if op.Export && it.Action == ActionMv {
			return fmt.Errorf("operation %s item %d: an export puts and removes cards, never moves one", op.OpID, i+1)
		}

		if err := touch(it.Path); err != nil {
			return err
		}

		if it.Action == ActionMv {
			if err := touch(it.From); err != nil {
				return err
			}
		}
	}

	return nil
}

func (it Item) check() error {
	if err := CheckPath(it.Path); err != nil {
		return err
	}

	switch it.Action {
	case ActionPut:
		if it.From != "" {
			return errors.New("a put has no from")
		}

		if !shaRe.MatchString(it.SHA256) {
			return fmt.Errorf("put %s: sha256 %q is not 64 lowercase hex digits", it.Path, it.SHA256)
		}
	case ActionRm:
		if it.From != "" {
			return errors.New("a rm has no from")
		}
	case ActionMv:
		if err := CheckPath(it.From); err != nil {
			return err
		}
	default:
		return fmt.Errorf("action %q: put, rm or mv", it.Action)
	}

	if it.Action != ActionPut && it.SHA256 != "" && !shaRe.MatchString(it.SHA256) {
		return fmt.Errorf("%s %s: sha256 %q is not 64 lowercase hex digits", it.Action, it.Path, it.SHA256)
	}

	if it.Size < 0 || it.Size > MaxFile {
		return fmt.Errorf("%s %s: size %d; a file is at most %s", it.Action, it.Path, it.Size, FormatSize(MaxFile))
	}

	return nil
}

// CheckAuthor says whether a may write p in op: a role's operation its own shelf or common/ (CheckWrite), an export its
// node's export folder of its crew (CheckExport). Home checks the same again for every write, with the node and crew the
// session proved.
func (op Operation) CheckAuthor(crew, node, p string) error {
	if op.Export {
		return CheckExport(crew, node, p)
	}

	return CheckWrite(crew, p)
}

// Encode is the operation as the journal and the wire hold it.
func (op Operation) Encode() ([]byte, error) {
	raw, err := json.Marshal(op)
	if err != nil {
		return nil, err
	}

	return append(raw, '\n'), nil
}

// Hash is the SHA-256 of the operation's encoding: the same id with the same hash is one publication, replayed; the
// same id with another hash is refused.
func (op Operation) Hash() (string, error) {
	raw, err := op.Encode()
	if err != nil {
		return "", err
	}

	return Sum(raw), nil
}

// Decode reads an operation strictly: a v this zmina does not read is refused before anything else, then an unknown
// field, a missing one or anything after the object; then Check.
func Decode(raw []byte) (Operation, error) {
	var probe struct {
		V *int `json:"v"`
	}

	if err := json.Unmarshal(raw, &probe); err != nil {
		return Operation{}, fmt.Errorf("operation: %w", err)
	}

	if probe.V == nil {
		return Operation{}, errors.New("operation: no v")
	}

	if *probe.V != Version {
		return Operation{}, fmt.Errorf("operation v %d: this zmina reads v %d only", *probe.V, Version)
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Operation{}, fmt.Errorf("operation: %w", err)
	}

	for _, k := range []string{"op_id", "org", "base_rev", "items"} {
		if _, ok := fields[k]; !ok {
			return Operation{}, fmt.Errorf("operation: no %s", k)
		}
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()

	var op Operation
	if err := dec.Decode(&op); err != nil {
		return Operation{}, fmt.Errorf("operation: %w", err)
	}

	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Operation{}, errors.New("operation: something after the object")
	}

	if err := op.Check(); err != nil {
		return Operation{}, err
	}

	return op, nil
}

// Describe is the operation in a few words for people: each item's action and path.
func (op Operation) Describe() string {
	parts := make([]string, 0, len(op.Items))

	for _, it := range op.Items {
		switch it.Action {
		case ActionPut:
			parts = append(parts, fmt.Sprintf("put %s (%s)", it.Path, FormatSize(it.Size)))
		case ActionMv:
			parts = append(parts, fmt.Sprintf("mv %s %s", it.From, it.Path))
		default:
			parts = append(parts, it.Action+" "+it.Path)
		}
	}

	return strings.Join(parts, ", ")
}
