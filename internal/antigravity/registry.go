// Package antigravity bridges Antigravity's ACP server (agy acp --stdio) to zmina's long-lived role contract.
package antigravity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/registry"
)

// Record is the bridge's snapshot, replaced whole after each lifecycle event.
type Record struct {
	registry.Session
	Turn registry.Turn `json:"turn"`
}

// Registry reads only this crew's Antigravity snapshots (<crew state>/antigravity/<pid>.json), never agy's own store.
type Registry struct{ Dir string }

func (r *Registry) read(path string) (*Record, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var rec Record
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, err
	}

	return &rec, nil
}

// ByPID finds the bridge process that owns a tmux pane.
func (r *Registry) ByPID(pid int) (*registry.Session, error) {
	rec, err := r.read(filepath.Join(r.Dir, strconv.Itoa(pid)+".json"))
	if err != nil || rec == nil {
		return nil, err
	}

	return &rec.Session, nil
}

// LiveByName finds a running bridge with the seat's session name.
func (r *Registry) LiveByName(name string) *registry.Session {
	files, _ := filepath.Glob(filepath.Join(r.Dir, "*.json"))
	for _, f := range files {
		rec, err := r.read(f)
		if err == nil && rec != nil && rec.Name == name && syscall.Kill(rec.PID, 0) == nil {
			return &rec.Session
		}
	}

	return nil
}

// Last returns the state of a session's latest turn.
func (r *Registry) Last(id string) (registry.Turn, error) {
	files, err := filepath.Glob(filepath.Join(r.Dir, "*.json"))
	if err != nil {
		return registry.Turn{}, err
	}

	for _, f := range files {
		rec, err := r.read(f)
		if err != nil {
			return registry.Turn{}, err
		}

		if rec != nil && rec.SessionID == id {
			return rec.Turn, nil
		}
	}

	return registry.Turn{}, nil
}

// Save publishes one complete snapshot; a partial write is never seen.
func (r *Registry) Save(rec Record) error {
	if err := fsx.MkdirAll(r.Dir, 0o700); err != nil {
		return err
	}

	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}

	return fsx.WriteFile(r.path(rec.PID), raw, 0o600)
}

// Remove drops the snapshot of the bridge with this pid, as the bridge ends.
func (r *Registry) Remove(pid int) error {
	err := os.Remove(r.path(pid))
	if os.IsNotExist(err) {
		return nil
	}

	return err
}

func (r *Registry) path(pid int) string { return filepath.Join(r.Dir, strconv.Itoa(pid)+".json") }
