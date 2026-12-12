// Package seatfolder keeps a role's seat folder one folder over the nodes of its place: what a copy writes there reaches the
// other nodes through the organization's shared space, on the crew's shelf <crew>/seats/<role>/, and what the space holds
// there reaches the folder. Each node syncs its own folder on its beat: a file changed here is published (the space's own
// checks), a file the space changed is written here, a file changed on both sides keeps both. It knows no crew file and no
// network: the space, the folder, the author and the caps are given to it.
package seatfolder

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// The kinds of a file the sync holds here, unpublished.
const (
	// KindRefused is a file the space's rules refuse (the scan, a path rule, home's refusal): doctor warns of it.
	KindRefused = "refused"
	// KindNotCarried is a file the folder does not carry by design (over the space's file limit, an archive, folder_skip):
	// listed, never an error.
	KindNotCarried = "not carried"
	// KindFull is a file that would take the shelf past its folder_max.
	KindFull = "shelf full"
	// KindUnwritable is a file of the space the sync cannot write here (a folder where it goes, a name another file holds in
	// another case): doctor warns of it.
	KindUnwritable = "cannot write here"
)

// Version is the state file's format.
const Version = 1

// Held is a file of the folder the sync keeps here unpublished, and why. It is not tried again until it changes: its
// content (SHA256) or, when it was never read, its size and modification time.
type Held struct {
	Kind  string    `json:"kind"`
	Why   string    `json:"why"`
	SHA   string    `json:"sha256,omitempty"`
	Size  int64     `json:"size"`
	MTime int64     `json:"mtime,omitempty"`
	At    time.Time `json:"at"`
}

// Pending is a publication of a file of the folder queued in the space's journal and not yet seen to land: its operation,
// the content it puts (empty for a rm) and when the file first waited.
type Pending struct {
	Op    string    `json:"op"`
	SHA   string    `json:"sha256,omitempty"`
	Size  int64     `json:"size,omitempty"`
	Since time.Time `json:"since"`
}

// Stamp is what the sync last read of a file here: its size, modification time, inode change time and inode, and the content
// they stood for. A write that keeps the size and sets the modification time back (cp -p, rsync -t) still moves the change
// time, and a file replaced by a rename has another inode.
type Stamp struct {
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
	CTime int64  `json:"ctime,omitempty"`
	Ino   uint64 `json:"ino,omitempty"`
	SHA   string `json:"sha256"`
}

// ConflictCopy is a version of a file kept beside it when the file changed on two nodes at once: From is the node whose version
// the copy holds; Over, when the copy holds this node's own, the node whose version took the path (it landed first).
type ConflictCopy struct {
	Path string    `json:"path"`
	Copy string    `json:"copy"`
	From string    `json:"from"`
	Over string    `json:"over,omitempty"`
	At   time.Time `json:"at"`
}

// maxConflicts is how many conflict copies the state remembers, the newest.
const maxConflicts = 50

// State is a role's seat folder sync on this node: the manifest it and the space last agreed on (path to SHA-256), the
// revision it was taken at, the publications waiting, the files held here and why.
type State struct {
	V int `json:"v"`
	// Rev is the space's revision the agreed manifest was last reconciled with; Synced when.
	Rev    string    `json:"rev,omitempty"`
	Synced time.Time `json:"synced,omitzero"`
	// Agreed is each file both sides held the same, path (relative to the folder) to SHA-256.
	Agreed  map[string]string  `json:"agreed"`
	Pending map[string]Pending `json:"pending,omitempty"`
	Held    map[string]Held    `json:"held,omitempty"`
	// Solo are files whose publication with others home refused: each goes alone next, so one bad file holds no other back.
	Solo      map[string]bool  `json:"solo,omitempty"`
	Cache     map[string]Stamp `json:"cache,omitempty"`
	Conflicts []ConflictCopy   `json:"conflicts,omitempty"`
	// Deferred is how many files the last sync left for the next, past its bound.
	Deferred int `json:"deferred,omitempty"`
	// Err is what stopped the last sync, or what it could not do for now (the space full); ErrAt when.
	Err   string    `json:"err,omitempty"`
	ErrAt time.Time `json:"err_at,omitzero"`
	// Guard says the removals the last sync held back, too many at once (MassRemoval); empty when it held none.
	Guard string `json:"guard,omitempty"`
}

// ReadState reads the state at p; none is an empty state.
func ReadState(p string) (State, error) {
	st := State{V: Version}

	raw, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		st.init()

		return st, nil
	}

	if err != nil {
		return st, err
	}

	if err := json.Unmarshal(raw, &st); err != nil {
		return st, fmt.Errorf("%s: %w", p, err)
	}

	if st.V != Version {
		return st, fmt.Errorf("%s: v %d, and this zmina reads v %d", p, st.V, Version)
	}

	st.init()

	return st, nil
}

func (st *State) init() {
	if st.Agreed == nil {
		st.Agreed = map[string]string{}
	}

	if st.Pending == nil {
		st.Pending = map[string]Pending{}
	}

	if st.Held == nil {
		st.Held = map[string]Held{}
	}

	if st.Solo == nil {
		st.Solo = map[string]bool{}
	}

	if st.Cache == nil {
		st.Cache = map[string]Stamp{}
	}
}

// write puts the state at p whole.
func (st *State) write(p string) error {
	if err := fsx.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}

	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}

	return fsx.WriteFile(p, append(raw, '\n'), 0o600)
}

// Waiting are the files whose publication waits, oldest first.
func (st State) Waiting() []WaitingFile {
	out := make([]WaitingFile, 0, len(st.Pending))

	for p, pe := range st.Pending {
		out = append(out, WaitingFile{Path: p, Since: pe.Since, Removal: pe.SHA == ""})
	}

	sort.Slice(out, func(a, b int) bool {
		if !out[a].Since.Equal(out[b].Since) {
			return out[a].Since.Before(out[b].Since)
		}

		return out[a].Path < out[b].Path
	})

	return out
}

// WaitingFile is a file whose publication waits: a put, or its removal.
type WaitingFile struct {
	Path    string    `json:"path"`
	Since   time.Time `json:"since"`
	Removal bool      `json:"removal,omitempty"`
}

// HeldOf are the files held here of the kind, by path.
func (st State) HeldOf(kind string) []string {
	var out []string

	for p, h := range st.Held {
		if h.Kind == kind {
			out = append(out, p)
		}
	}

	sort.Strings(out)

	return out
}
