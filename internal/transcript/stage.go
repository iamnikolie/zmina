package transcript

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// plainTransfer is the id of one sending of a conversation: what zmina makes (tr- and twelve hex digits), never a path.
var plainTransfer = regexp.MustCompile(`^tr-[0-9a-f]{12}$`)

// PlainTransfer reports whether id can be a transfer's id.
func PlainTransfer(id string) bool { return plainTransfer.MatchString(id) }

// partKeep is how long the chunks of a transfer nobody went on with are kept: a new transfer clears older ones.
const partKeep = 24 * time.Hour

// Stage is where a node gathers the chunks of the conversations other nodes send it, until a whole one is there and checked:
// <dir>/<transfer>.part with what came so far, <transfer>.json with what the first chunk said of it, and once it is placed
// <transfer>.done.json with where.
type Stage struct{ Dir string }

// Transfer is what the first chunk of a transfer says of the whole, which every next chunk must say again.
type Transfer struct {
	ID      string `json:"id"`
	Session string `json:"session"`
	Sum     string `json:"sha256"`
	Size    int64  `json:"size"`
	// From and Role are the node that sends it and the role it is of, for whoever reads the stage.
	From string `json:"from"`
	Role string `json:"role"`
}

// Done is a transfer placed: its receipt, what a chunk of it sent again is answered.
type Done struct {
	Transfer Transfer  `json:"transfer"`
	Placed   Placed    `json:"placed"`
	At       time.Time `json:"at"`
}

// Put adds a chunk at offset to transfer t and returns how many bytes of it the stage holds. A transfer over Max, or a chunk past the
// size the first one gave, is refused before a byte of it is written. A chunk that does not start where the stage's copy ends is not
// written: the answer says where it ends, and the sender goes on from there. A transfer already placed answers its receipt.
func (s Stage) Put(t Transfer, offset int64, data []byte) (have int64, done *Done, err error) {
	switch {
	case !PlainTransfer(t.ID):
		return 0, nil, fmt.Errorf("transfer %q: tr- and twelve hex digits", t.ID)
	case !PlainSession(t.Session):
		return 0, nil, fmt.Errorf("conversation %q: an id of letters, digits and dashes", t.Session)
	case len(t.Sum) != 64:
		return 0, nil, errors.New("sha256: 64 hex digits")
	case t.Size <= 0 || t.Size > Max:
		return 0, nil, fmt.Errorf("a conversation of %d bytes: 1 to %d travel", t.Size, Max)
	case offset < 0 || offset+int64(len(data)) > t.Size:
		return 0, nil, fmt.Errorf("a chunk of %d bytes at %d is past the %d bytes of the conversation", len(data), offset, t.Size)
	}

	if err := fsx.MkdirAll(s.Dir, 0o700); err != nil {
		return 0, nil, err
	}

	unlock, err := lock(filepath.Join(s.Dir, ".lock"))
	if err != nil {
		return 0, nil, err
	}

	defer unlock()

	if d, err := s.receipt(t.ID); err != nil || d != nil {
		if d != nil && !d.Transfer.same(t) {
			return 0, nil, fmt.Errorf("transfer %s was another conversation", t.ID)
		}

		return t.Size, d, err
	}

	meta, part := s.path(t.ID, ".json"), s.path(t.ID, ".part")

	var held Transfer

	raw, err := os.ReadFile(meta)

	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.clearOld(time.Now())

		if err := fsx.WriteFile(meta, mustJSON(t), 0o600); err != nil {
			return 0, nil, err
		}

		_ = os.Remove(part)
	case err != nil:
		return 0, nil, err
	default:
		if err := json.Unmarshal(raw, &held); err != nil || !held.same(t) {
			return 0, nil, fmt.Errorf("transfer %s was begun with another conversation, sum or size", t.ID)
		}
	}

	have, err = size(part)
	if err != nil || offset != have || len(data) == 0 {
		return have, nil, err
	}

	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return have, nil, err
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Truncate(part, have)

		return have, nil, err
	}

	if err := f.Close(); err != nil {
		return have, nil, err
	}

	return have + int64(len(data)), nil, nil
}

// Data is the whole of transfer t once the stage holds all of it, checked against its sum.
func (s Stage) Data(t Transfer) ([]byte, error) {
	data, err := os.ReadFile(s.path(t.ID, ".part"))
	if err != nil {
		return nil, err
	}

	if int64(len(data)) != t.Size || Sum(data) != t.Sum {
		_ = os.Remove(s.path(t.ID, ".part"))

		return nil, fmt.Errorf("transfer %s: the %d bytes that came do not match its sha256; it is sent again from the start", t.ID, len(data))
	}

	return data, nil
}

// Finish keeps the receipt of transfer t placed as p, then lets its chunks go. A chunk of it sent again is answered the receipt.
func (s Stage) Finish(t Transfer, p Placed, now time.Time) (Done, error) {
	d := Done{Transfer: t, Placed: p, At: now.UTC()}
	if err := fsx.WriteFile(s.path(t.ID, ".done.json"), mustJSON(d), 0o600); err != nil {
		return Done{}, err
	}

	_ = os.Remove(s.path(t.ID, ".part"))
	_ = os.Remove(s.path(t.ID, ".json"))

	return d, nil
}

// Receipt is the receipt of transfer id, nil when it was not placed (or its receipt was cleared as old): a hop's take resumes the role
// only on a conversation this node placed.
func (s Stage) Receipt(id string) (*Done, error) {
	if !PlainTransfer(id) {
		return nil, fmt.Errorf("transfer %q: tr- and twelve hex digits", id)
	}

	return s.receipt(id)
}

func (s Stage) receipt(id string) (*Done, error) {
	raw, err := os.ReadFile(s.path(id, ".done.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var d Done
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("the receipt of transfer %s does not read: %w", id, err)
	}

	return &d, nil
}

// clearOld removes the chunks of transfers nobody went on with for partKeep, and their receipts as old.
func (s Stage) clearOld(now time.Time) {
	entries, _ := os.ReadDir(s.Dir)
	for _, e := range entries {
		id, _, _ := strings.Cut(e.Name(), ".")
		if !PlainTransfer(id) {
			continue
		}

		if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > partKeep {
			_ = os.Remove(filepath.Join(s.Dir, e.Name()))
		}
	}
}

func (s Stage) path(id, ext string) string { return filepath.Join(s.Dir, id+ext) }

func (t Transfer) same(o Transfer) bool {
	return t.ID == o.ID && t.Session == o.Session && t.Sum == o.Sum && t.Size == o.Size && t.From == o.From && t.Role == o.Role
}

func size(p string) (int64, error) {
	st, err := os.Stat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}

	if err != nil {
		return 0, err
	}

	return st.Size(), nil
}

func mustJSON(v any) []byte {
	raw, _ := json.MarshalIndent(v, "", "  ")

	return append(raw, '\n')
}
