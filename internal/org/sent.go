package org

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// Sent is what the owner's node knows of one node it sent an organization's declaration to: the rev that node said it
// holds in its last signed answer (0 before any), the rev of a push to it that has no answer (yet, or ever: the node may
// hold it, or not), and when either was noted. A node stays a recipient whatever it answered, so a later rev that drops
// its crews still goes to it.
type Sent struct {
	Rev     int64     `json:"rev,omitempty"`
	Sending int64     `json:"sending,omitempty"`
	At      time.Time `json:"at"`
}

// SentPath is where the owner's node keeps the nodes it sent the declaration of name to.
func (s Store) SentPath(name string) string { return filepath.Join(s.Dir, name, "sent.json") }

// Sent are the nodes the declaration of name was sent to from this node, by name; none when it was sent nowhere.
func (s Store) Sent(name string) (map[string]Sent, error) {
	if !ValidName(name) {
		return nil, fmt.Errorf("organization name %q: use letters, digits, '.', '_' and '-'", name)
	}

	raw, err := os.ReadFile(s.SentPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]Sent{}, nil
	}

	if err != nil {
		return nil, err
	}

	out := map[string]Sent{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", s.SentPath(name), err)
	}

	return out, nil
}

// NoteSending records a push of rev of the declaration of name to node that has no answer: before anything is sent, and
// again when the push ends without one. It keeps what an earlier answer said; the node is known as one that may hold rev.
func (s Store) NoteSending(name, node string, rev int64, at time.Time) error {
	return s.noteSent(name, node, func(had Sent) Sent { return Sent{Rev: had.Rev, Sending: rev, At: at} })
}

// NoteAnswer records the rev node said, in its signed answer, it holds of the declaration of name.
func (s Store) NoteAnswer(name, node string, rev int64, at time.Time) error {
	return s.noteSent(name, node, func(Sent) Sent { return Sent{Rev: rev, At: at} })
}

func (s Store) noteSent(name, node string, next func(had Sent) Sent) error {
	return s.locked(name, func() error {
		all, err := s.Sent(name)
		if err != nil {
			return err
		}

		had := all[node]
		all[node] = next(had)

		raw, err := json.MarshalIndent(all, "", "  ")
		if err != nil {
			return err
		}

		return fsx.WriteFile(s.SentPath(name), append(raw, '\n'), 0o600)
	})
}
