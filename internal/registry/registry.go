// Package registry reads Claude Code's own session registry: <namespace>/sessions/<pid>.json, one file per running
// claude, with its session id, name and idle/busy status.
package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// Session is one entry of the registry.
type Session struct {
	PID             int    `json:"pid"`
	SessionID       string `json:"sessionId"`
	Name            string `json:"name"`
	Cwd             string `json:"cwd"`
	Status          string `json:"status"`
	StatusUpdatedAt int64  `json:"statusUpdatedAt"`
	// WaitingFor is what a session whose status is waiting waits on: "permission prompt" or "input needed" (a question
	// put to the owner). Claude Code writes it only while the status is waiting; empty otherwise and in a file from a
	// Claude Code that does not write it.
	WaitingFor string `json:"waitingFor,omitempty"`
	// MessagingSocketPath is the session's inbox socket (cross-session messaging), PeerProtocol its version.
	MessagingSocketPath string `json:"messagingSocketPath,omitempty"`
	PeerProtocol        int    `json:"peerProtocol,omitempty"`
	ProcStart           string `json:"procStart,omitempty"`
	Version             string `json:"version,omitempty"`
	// BridgeSessionID is the Remote Control session a claude is reachable through; empty when it is not open to it.
	BridgeSessionID string `json:"bridgeSessionId,omitempty"`
	// Inbox is a zmina Codex bridge's queue of lines (codex.Inbox), empty for a claude.
	Inbox string `json:"zminaInbox,omitempty"`
}

// StatusSince is when the status last changed.
func (s *Session) StatusSince() time.Time { return time.UnixMilli(s.StatusUpdatedAt) }

// Registry reads one namespace's registry.
type Registry struct {
	// Namespace is the CLAUDE_CONFIG_DIR.
	Namespace string
}

// ByPID returns the entry of a running claude, or nil when it has not written one yet.
func (r *Registry) ByPID(pid int) (*Session, error) {
	s, err := read(filepath.Join(r.Namespace, "sessions", strconv.Itoa(pid)+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	return s, err
}

// LiveByName returns a running session with that name, or nil. Entries of dead processes are skipped.
func (r *Registry) LiveByName(name string) *Session {
	files, _ := filepath.Glob(filepath.Join(r.Namespace, "sessions", "*.json"))
	for _, f := range files {
		s, err := read(f)
		if err != nil || s.Name != name || !alive(s.PID) {
			continue
		}

		return s
	}

	return nil
}

// LiveBySession returns a running claude whose conversation is id, or nil. Entries of dead processes are skipped.
func (r *Registry) LiveBySession(id string) *Session {
	files, _ := filepath.Glob(filepath.Join(r.Namespace, "sessions", "*.json"))
	for _, f := range files {
		s, err := read(f)
		if err != nil || s.SessionID != id || !alive(s.PID) {
			continue
		}

		return s
	}

	return nil
}

func read(path string) (*Session, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var s Session
	if err := decode(path, raw, &s); err != nil {
		return nil, err
	}

	return &s, nil
}

// BadFileError is a session file that exists but holds no entry: it is empty (0 bytes, or blanks, or no field at all),
// or it does not parse. Claude Code writes such files when the disk it writes to is full, and the role stays as it is
// until it is restarted, so the message says that instead of a bare parse error.
type BadFileError struct {
	Path string
	// Empty is a file with nothing in it; otherwise Err is why it does not parse.
	Empty bool
	Err   error
}

// What says what is wrong with the file, without what to do about it.
func (e *BadFileError) What() string {
	if e.Empty {
		return fmt.Sprintf("session file %s is empty", e.Path)
	}

	return fmt.Sprintf("session file %s does not parse (%v): a file cut short or damaged reads like this", e.Path, e.Err)
}

func (e *BadFileError) Error() string {
	return e.What() + ", likely written while the disk was full; restart the role to get a fresh one"
}

func (e *BadFileError) Unwrap() error { return e.Err }

// decode reads the JSON of a session file into v; a file with nothing in it, or one that does not parse, is a
// *BadFileError.
func decode(path string, raw []byte, v any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return &BadFileError{Path: path, Empty: true}
	}

	if err := json.Unmarshal(raw, v); err != nil {
		return &BadFileError{Path: path, Err: err}
	}

	return nil
}

// ReadEntry reads one session file as the loose set of fields Claude Code wrote, for a look at its shape (doctor): the
// file's own error when it cannot be read, a *BadFileError when it is empty, holds no field or does not parse.
func ReadEntry(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var entry map[string]any
	if err := decode(path, raw, &entry); err != nil {
		return nil, err
	}

	if len(entry) == 0 {
		return nil, &BadFileError{Path: path, Empty: true}
	}

	return entry, nil
}

func alive(pid int) bool {
	if pid <= 0 {
		return false
	}

	err := syscall.Kill(pid, 0)

	return err == nil || errors.Is(err, syscall.EPERM)
}
