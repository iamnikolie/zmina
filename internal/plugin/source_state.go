package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// SourceEntry is what the crew made of one item of a source: its task, or why it was refused.
type SourceEntry struct {
	Task string `json:"task,omitempty"`
	// Refused is why it was refused (a Refused word), empty for one that has a task. A refused item may be taken when it is
	// offered again.
	Refused string    `json:"refused,omitempty"`
	Rev     string    `json:"rev,omitempty"`
	At      time.Time `json:"at"`
}

// PullRun is how a source's last pull ended.
type PullRun struct {
	At    time.Time `json:"at"`
	OK    bool      `json:"ok"`
	Err   string    `json:"err,omitempty"`
	Items int       `json:"items,omitempty"`
}

// SourceState is what is remembered of a source (crew.Layout.PluginSource): its items, by their id there. It is written by the
// run that holds the plugin's lock. The task keeps the item too (task.Source); this file is what still knows it when an older
// zmina rewrote the task without a field it does not have.
type SourceState struct {
	V     int                     `json:"v"`
	Last  *PullRun                `json:"last,omitempty"`
	Items map[string]*SourceEntry `json:"items,omitempty"`
}

// LoadSource reads a source's file; an empty one when there is none. Unlike a told file, one that does not read is an error to stop
// on: taken for empty, it would let an item be filed twice.
func LoadSource(path string) (*SourceState, error) {
	st := &SourceState{V: Version, Items: map[string]*SourceEntry{}}

	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}

	if err != nil {
		return nil, err
	}

	if err := json.Unmarshal(raw, st); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	if st.Items == nil {
		st.Items = map[string]*SourceEntry{}
	}

	for id, e := range st.Items {
		if e == nil {
			delete(st.Items, id)
		}
	}

	return st, nil
}

// Save writes the file whole or not at all.
func (s *SourceState) Save(path string) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}

	if err := fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(path, append(raw, '\n'), 0o600)
}

// Refuse keeps that an item was refused, and reports whether that is news: the same refusal of the same revision is not. An item
// that has a task is left as it is.
func (s *SourceState) Refuse(id, rev, why string, now time.Time) bool {
	e := s.Items[id]
	if e != nil && (e.Task != "" || e.Refused == why && e.Rev == rev) {
		return false
	}

	s.Items[id] = &SourceEntry{Refused: why, Rev: rev, At: now}

	return true
}

// Prune forgets the refusals older than Keep. An item that has a task is never forgotten, however long ago the task was closed:
// forgotten, it would be filed again.
func (s *SourceState) Prune(now time.Time) {
	for id, e := range s.Items {
		if e.Task == "" && now.Sub(e.At) > Keep {
			delete(s.Items, id)
		}
	}
}
