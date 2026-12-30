package plugin

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// SourceEntry is what the crew made of one item of a source: its task, the question to the owner it waits on, or why it was
// refused.
type SourceEntry struct {
	Task string `json:"task,omitempty"`
	// Ask is the question to the owner an item waits on, Item the item as he is asked about it.
	Ask  string      `json:"ask,omitempty"`
	Item *SourceItem `json:"item,omitempty"`
	// Refused is why it was refused (a Refused word), empty for one that has a task. A refused item may be taken when it is
	// offered again.
	Refused string    `json:"refused,omitempty"`
	Rev     string    `json:"rev,omitempty"`
	At      time.Time `json:"at"`
	// Messages is task.Source.Messages, for a task an older zmina took them from.
	Messages []string `json:"messages,omitempty"`
	// Lost: the claim is another crew's now, and nothing is told of the item any more. Ignored is the last change of it that was
	// not taken, so that the same one is logged once.
	Lost    bool   `json:"lost,omitempty"`
	Ignored string `json:"ignored,omitempty"`

	// What the source was told of it. Taken: that it was taken. Told is the key of the last work it took, ToldResult of the last
	// result.
	Taken      bool   `json:"taken,omitempty"`
	Told       string `json:"told,omitempty"`
	ToldResult string `json:"told_result,omitempty"`
	// Seq is the number of the last report sent, Trying the key it went under while the source has not taken it: the same report
	// again has the same number, another one the next. Tries, Next and Err are of a report that failed.
	Seq    int       `json:"seq,omitempty"`
	Trying string    `json:"trying,omitempty"`
	Tries  int       `json:"tries,omitempty"`
	Next   time.Time `json:"next,omitzero"`
	Err    string    `json:"err,omitempty"`
}

// workKey reports whether a report's key is a work's: it has its fields' bars, which a result's (a hash, a note's hash) never has.
func workKey(key string) bool { return strings.Contains(key, "|") }

// Try is the number a report goes under.
func (e *SourceEntry) Try(key string) int {
	if e.Trying != key {
		e.Seq++
		e.Trying, e.Tries = key, 0
	}

	return e.Seq
}

// Took records that the source took the report that was being tried, or that the owner gave it up.
func (e *SourceEntry) Took() {
	switch {
	case !workKey(e.Trying):
		e.ToldResult = e.Trying
	default:
		e.Told = e.Trying
		e.Taken = e.Taken || e.Task != ""
	}

	e.Trying, e.Tries, e.Next, e.Err = "", 0, time.Time{}, ""
}

// Fail records that the source did not take the report being tried: it is tried again after Backoff, for as long as it takes.
func (e *SourceEntry) Fail(now time.Time, why string) {
	e.Tries++
	e.Next, e.Err = now.Add(Backoff(e.Tries)), why
}

// ReportOrder is the items in the order they are reported: the oldest first, so that none waits behind new ones.
func (s *SourceState) ReportOrder() []string {
	ids := slices.Collect(maps.Keys(s.Items))
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Or(s.Items[a].Next.Compare(s.Items[b].Next), s.Items[a].At.Compare(s.Items[b].At), cmp.Compare(a, b))
	})

	return ids
}

// Stuck is the items whose report has failed MaxTries times or more, in the order of their ids.
func (s *SourceState) Stuck() []string {
	var out []string

	for id, e := range s.Items {
		if e.Tries >= MaxTries {
			out = append(out, id)
		}
	}

	slices.Sort(out)

	return out
}

// Failing is how many items have a report that failed and waits for its next try.
func (s *SourceState) Failing() int {
	n := 0

	for _, e := range s.Items {
		if e.Tries > 0 {
			n++
		}
	}

	return n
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
	if e != nil && e.Task != "" {
		return false
	}

	news := e == nil || e.Refused != why || e.Rev != rev
	if e == nil {
		e = &SourceEntry{}
		s.Items[id] = e
	}

	// Offered again, it was claimed again: the source hears the refusal once more, to let it go.
	e.Refused, e.Rev, e.At, e.Told, e.Ask, e.Item = why, rev, now, "", "", nil

	return news
}

// Take keeps the task an item became. The numbers of the reports go on from those of its refusals.
func (s *SourceState) Take(id, rev, taskID string, at time.Time) {
	e := s.Items[id]
	if e == nil {
		e = &SourceEntry{}
		s.Items[id] = e
	}

	e.Task, e.Refused, e.Rev, e.At, e.Told, e.Item = taskID, "", rev, at, "", nil
}

// Asked keeps an item that waits for the owner's answer to the question ask.
func (s *SourceState) Asked(it SourceItem, ask string, now time.Time) {
	e := s.Items[it.ID]
	if e == nil {
		e = &SourceEntry{}
		s.Items[it.ID] = e
	}

	if e.Ask == "" {
		e.At = now
	}

	e.Refused, e.Rev, e.Ask, e.Item = "", it.Rev, ask, &it
}

// WithAsk is the items that have a question to the owner, in the order of their ids.
func (s *SourceState) WithAsk() []string {
	var out []string

	for id, e := range s.Items {
		if e.Ask != "" {
			out = append(out, id)
		}
	}

	slices.Sort(out)

	return out
}

// Again has the source told once more how an item that has a task stands: it offered the item as if it did not know.
func (s *SourceState) Again(id string) {
	if e := s.Items[id]; e != nil && (e.Task != "" || e.Ask != "") && e.Trying == "" {
		e.Told = ""
	}
}

// Prune forgets the refusals older than Keep. An item that has a task is never forgotten, however long ago the task was closed:
// forgotten, it would be filed again.
func (s *SourceState) Prune(now time.Time) {
	for id, e := range s.Items {
		if e.Task == "" && e.Ask == "" && e.Tries == 0 && now.Sub(e.At) > Keep {
			delete(s.Items, id)
		}
	}
}
