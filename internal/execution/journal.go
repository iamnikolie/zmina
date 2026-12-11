// Package execution records the steps of a long-running task. The stream is
// the source for this workflow. The ordinary crew event log is only telemetry.
package execution

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/task"
)

const (
	Version = 1
	Save    = "checkpoint"
	Observe = "observe"
	Start   = "start"
	Finish  = "finish"
	Absent  = "absent"
	Pending = "uncertain"
	Applied = "applied"
	Missing = "absent"
)

type Checkpoint struct {
	Cursor  string            `json:"cursor"`
	Next    string            `json:"next"`
	Pins    map[string]string `json:"pins"`
	Handoff string            `json:"handoff,omitempty"`
}

type Operation struct {
	// ID stays fixed at the provider. Token identifies just this attempt,
	// so a late "absent" cannot authorize another retry after a new start.
	ID      string `json:"operation_id"`
	Key     string `json:"key"`
	Input   string `json:"input"`
	Token   string `json:"token"`
	Undo    string `json:"undo,omitempty"`
	Status  string `json:"status"`
	Receipt string `json:"receipt,omitempty"`
	Output  string `json:"output,omitempty"`
	Owner   string `json:"owner"`
}

type State struct {
	Task         string               `json:"task"`
	Seq          int                  `json:"seq"`
	Checkpoint   *Checkpoint          `json:"checkpoint,omitempty"`
	Observations map[string]string    `json:"observations,omitempty"`
	Operations   map[string]Operation `json:"operations,omitempty"`
	Order        []string             `json:"order,omitempty"`
}

type Event struct {
	Version    int         `json:"version"`
	Task       string      `json:"task"`
	Seq        int         `json:"seq"`
	Previous   string      `json:"previous,omitempty"`
	Kind       string      `json:"kind"`
	By         string      `json:"by"`
	At         time.Time   `json:"at"`
	Key        string      `json:"key,omitempty"`
	Token      string      `json:"token,omitempty"`
	Input      string      `json:"input,omitempty"`
	Undo       string      `json:"undo,omitempty"`
	Receipt    string      `json:"receipt,omitempty"`
	Data       string      `json:"data,omitempty"`
	Checkpoint *Checkpoint `json:"checkpoint,omitempty"`
	StateHash  string      `json:"state_hash"`
}

type Journal struct {
	Version  int     `json:"version"`
	Task     string  `json:"task"`
	Events   []Event `json:"events"`
	Head     string  `json:"head"`
	Snapshot *State  `json:"snapshot,omitempty"`
}

func Sum(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// Digest covers JSON-native records of the versioned stream.
func Digest(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return Sum(raw)
}

var keyRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}$`)

func (s State) Uncertain() string {
	for _, k := range s.Order {
		if s.Operations[k].Status == Pending {
			return k
		}
	}
	return ""
}

func (s State) LastApplied() string {
	for i := len(s.Order) - 1; i >= 0; i-- {
		k := s.Order[i]
		op := s.Operations[k]
		if op.Undo == "" && op.Status == Applied && s.Operations["undo:"+k].Status != Applied {
			return k
		}
	}
	return ""
}

func (s State) clone() State {
	s.Order = slices.Clone(s.Order)
	s.Observations = maps.Clone(s.Observations)
	s.Operations = maps.Clone(s.Operations)
	if s.Checkpoint != nil {
		c := *s.Checkpoint
		c.Pins = maps.Clone(c.Pins)
		s.Checkpoint = &c
	}
	return s
}

// apply never reads a clock, agent, tool, network or filesystem. Unknown
// versions, gaps and illegal transitions stop replay at the first mismatch.
func (s *State) apply(e Event) error {
	if e.Version != Version || e.Task != s.Task || e.Seq != s.Seq+1 || e.At.IsZero() || e.By == "" {
		return errors.New("invalid event header")
	}
	if !utf8.ValidString(e.Data) || !utf8.ValidString(e.Receipt) {
		return errors.New("receipt or observation must be UTF-8")
	}
	if len(e.Data) > 1<<20 || len(e.Receipt) > 8192 {
		return errors.New("receipt or observation too large")
	}
	if e.Kind != Save && !keyRE.MatchString(strings.TrimPrefix(e.Key, "undo:")) {
		return errors.New("invalid execution key")
	}
	switch e.Kind {
	case Save:
		c := e.Checkpoint
		if c == nil || strings.TrimSpace(c.Cursor) == "" || strings.TrimSpace(c.Next) == "" || c.Pins[s.Task] == "" {
			return errors.New("a checkpoint needs a cursor, next step and task revision")
		}
		if k := s.Uncertain(); k != "" {
			return fmt.Errorf("resolve operation %s before checkpointing", k)
		}
		s.Checkpoint = c
	case Observe:
		if !keyRE.MatchString(e.Key) || e.Data == "" {
			return errors.New("an observation needs a key and value")
		}
		if s.Observations == nil {
			s.Observations = map[string]string{}
		}
		if _, ok := s.Observations[e.Key]; ok {
			return errors.New("observation key already used")
		}
		s.Observations[e.Key] = e.Data
	case Start:
		if e.Token == "" || e.Input == "" || s.Uncertain() != "" {
			return errors.New("operation identity missing or another action is uncertain")
		}
		if e.Undo != "" {
			if e.Key != "undo:"+e.Undo || s.LastApplied() != e.Undo {
				return errors.New("compensate the most recent outstanding effect first")
			}
		} else if !keyRE.MatchString(e.Key) {
			return errors.New("reserved action key")
		}
		if s.Operations == nil {
			s.Operations = map[string]Operation{}
		}
		id := e.Token
		if old, ok := s.Operations[e.Key]; ok {
			id = old.ID
			if old.Status != Missing || old.Token == e.Token || old.Input != e.Input || old.Undo != e.Undo {
				return errors.New("action identity or state changed")
			}
			s.Order = slices.DeleteFunc(s.Order, func(k string) bool { return k == e.Key })
		}
		s.Order = append(s.Order, e.Key)
		s.Operations[e.Key] = Operation{ID: id, Key: e.Key, Input: e.Input, Token: e.Token, Status: Pending, Undo: e.Undo, Owner: e.By}
	case Finish, Absent:
		op := s.Operations[e.Key]
		if op.Status != Pending || e.Token != op.Token || strings.TrimSpace(e.Receipt) == "" {
			return errors.New("expected the matching outstanding operation and its receipt")
		}
		op.Status = Applied
		if e.Kind == Absent {
			op.Status = Missing
		}
		op.Receipt, op.Output = e.Receipt, e.Data
		s.Operations[e.Key] = op
	default:
		return fmt.Errorf("unknown execution transition %q", e.Kind)
	}
	s.Seq = e.Seq
	return nil
}

// Replay validates every link, including the prefix when restoring a snapshot.
// full compares every intermediate projection against its original digest.
func (j Journal) Replay(full bool) (State, error) {
	s := State{Task: j.Task}
	if j.Version != Version || !task.ValidID(j.Task) {
		return s, errors.New("invalid execution stream version or task")
	}
	if snap := j.Snapshot; snap != nil {
		if snap.Seq < 1 || snap.Seq > len(j.Events) || snap.Task != j.Task || j.Events[snap.Seq-1].Kind != Save || Digest(*snap) != j.Events[snap.Seq-1].StateHash {
			return s, errors.New("invalid execution snapshot")
		}
		if !full {
			s = snap.clone()
		}
	}
	prev := ""
	for i, e := range j.Events {
		if e.Seq != i+1 || e.Version != Version || e.Task != j.Task || e.Previous != prev {
			return s, fmt.Errorf("execution history diverged at event %d", i+1)
		}
		prev = Digest(e)
		if prev == "" {
			return s, fmt.Errorf("unreadable event %d", i+1)
		}
		if e.Seq <= s.Seq {
			continue
		}
		if err := s.apply(e); err != nil {
			return s, fmt.Errorf("event %d: %w", i+1, err)
		}
		if Digest(s) != e.StateHash {
			return s, fmt.Errorf("execution state differs after event %d", i+1)
		}
	}
	if prev != j.Head {
		return s, errors.New("execution history head mismatch")
	}
	return s, nil
}

func location(root, id string) string { return filepath.Join(root, "executions", id+".json") }

func Read(root, id string) (Journal, error) {
	if !task.ValidID(id) {
		return Journal{}, errors.New("invalid task ID")
	}
	raw, err := os.ReadFile(location(root, id))
	if errors.Is(err, os.ErrNotExist) {
		return Journal{Version: Version, Task: id}, nil
	}
	if err != nil {
		return Journal{}, err
	}
	var j Journal
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&j); err != nil {
		return Journal{}, fmt.Errorf("execution %s: %w", id, err)
	}
	if dec.Decode(new(any)) != io.EOF || j.Task != id || len(j.Events) == 0 {
		return Journal{}, fmt.Errorf("invalid execution stream for %s", id)
	}
	return j, nil
}

// Append is called under the crew lock. All facts, the checkpoint snapshot
// and its position commit in one synced replacement. No side effect can
// begin until the matching Start is on disk.
func Append(root, id string, e Event) (State, error) {
	return AppendGuarded(root, id, e, nil)
}

// AppendGuarded admits a validated, new transition before persisting it.
func AppendGuarded(root, id string, e Event, admit func() error) (State, error) {
	j, err := Read(root, id)
	if err != nil {
		return State{}, err
	}
	s, err := j.Replay(false)
	if err != nil {
		return s, err
	}
	if e.Kind == Observe {
		if v, ok := s.Observations[e.Key]; ok && v == e.Data {
			return s, nil
		}
	}
	if e.Kind == Save && e.Checkpoint != nil && Digest(s.Checkpoint) == Digest(e.Checkpoint) && s.Uncertain() == "" && len(j.Events) > 0 && j.Events[len(j.Events)-1].Kind == Save {
		return s, nil
	}
	if e.Kind == Start && e.Token == "" {
		e.Token = rand.Text()
	}
	e.Seq, e.Task, e.Version, e.Previous = s.Seq+1, id, Version, j.Head
	if err = s.apply(e); err != nil {
		return State{}, err
	}
	e.StateHash = Digest(s)
	j.Events = append(j.Events, e)
	j.Head = Digest(e)
	if e.Kind == Save {
		j.Snapshot = &s
	}
	raw, err := json.Marshal(j)
	if err != nil {
		return State{}, err
	}
	file := location(root, id)
	if err := fsx.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return State{}, err
	}
	if admit != nil {
		if err := admit(); err != nil {
			return State{}, err
		}
	}
	if err := fsx.WriteFile(file, raw, 0600); err != nil {
		return State{}, err
	}
	return s, nil
}
