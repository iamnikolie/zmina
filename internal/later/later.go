// Package later is the owner's parked list: decisions and ideas put aside to come back to, held by no role. One
// JSON file per item under later/ next to the crew file, like the task ledger: an item is written alone, so a
// damaged file loses one item and two writers never rewrite each other's lines. A closed item stays on disk with
// its state, so a taken one still says which task it became.
package later

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
)

// State is where an item is.
type State string

const (
	// Parked items wait to be come back to.
	Parked State = "parked"
	// Done items were dealt with outside the ledger.
	Done State = "done"
	// Dropped items were given up.
	Dropped State = "dropped"
	// Taken items became a task; Item.Task names it.
	Taken State = "taken"
)

// Item is one parked thing.
type Item struct {
	Execution     string              `json:"execution,omitempty"`
	Checkpoint    *record.Ref         `json:"checkpoint,omitempty"`
	Incomplete    bool                `json:"incomplete,omitempty"`
	Conversations []task.Conversation `json:"conversations,omitempty"`
	ID            string              `json:"id"`
	Text          string              `json:"text"`
	Note          string              `json:"note,omitempty"`
	// State is parked until the item is closed; an unknown state is taken as parked, so nothing is lost.
	State State `json:"state"`
	// Task is the task the item became, when it was taken.
	Task string `json:"task,omitempty"`
	// From is the task the item was parked from when its role was released, Role that role and Session its
	// conversation, so later take --resume continues it.
	From    string `json:"from,omitempty"`
	Role    string `json:"role,omitempty"`
	Session string `json:"session,omitempty"`
	By      string `json:"by,omitempty"`
	// Back is when its alarm (later add --until) brought it back: from then on, while it is parked, it is on the
	// owner's todo.
	Back time.Time `json:"back,omitzero"`
	// Reviewed is when a sweep last found the item still standing (later keep); zero when none has. A file written
	// before it was kept reads as never reviewed.
	Reviewed time.Time `json:"reviewed,omitzero"`
	// KeptFor is the sweep task the last keep answered, when the item was in an open sweep then: it is how a sweep counts
	// its verdicts by what was answered, not by a clock. Empty for a keep outside any sweep.
	KeptFor string `json:"kept_for,omitempty"`
	// Key names an item zmina keeps one of for a purpose and files into (Append): the minor findings of the reviews of one
	// repository. Empty for every item a person or a role parked.
	Key     string    `json:"key,omitempty"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// Open reports whether the item is still on the list.
func (i Item) Open() bool { return i.State != Done && i.State != Dropped && i.State != Taken }

// StateText is parked, done, dropped, or taken with the task it became.
func StateText(it Item) string {
	if it.State == Taken && it.Task != "" {
		return "taken " + it.Task
	}

	return string(it.State)
}

var (
	idRe   = regexp.MustCompile(`^L-([0-9]+)$`)
	fileRe = regexp.MustCompile(`^L-([0-9]+)\.json$`)
)

// Store keeps one crew's parked list. Callers hold zmina's state lock while they write.
type Store struct {
	Dir string
}

// Add gives the item the next id — above every L-<n>.json in the directory, readable or not — and writes it. It
// never replaces an existing file.
func (s *Store) Add(it Item, now time.Time) (Item, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return it, fmt.Errorf("later: %w", err)
	}

	n := 0

	for _, e := range entries {
		if m := fileRe.FindStringSubmatch(e.Name()); m != nil {
			if v, _ := strconv.Atoi(m[1]); v > n {
				n = v
			}
		}
	}

	it.ID = "L-" + strconv.Itoa(n+1)
	it.State = Parked
	it.Created, it.Updated = now, now

	return it, s.write(it, true)
}

// Append files lines into the open item with it.Key, one line each at the end of its text; when none is open (none was
// ever filed, or it is done, dropped or taken) it parks a new one from it, its text the title and the lines under it. A line
// the item has already is not added again. It returns the item and how many lines it added; none added writes nothing.
func (s *Store) Append(it Item, lines []string, now time.Time) (Item, int, error) {
	if it.Key == "" {
		return it, 0, errors.New("later: append needs a key")
	}

	items, _, err := s.Scan()
	if err != nil {
		return it, 0, err
	}

	// The oldest open item of the key takes the lines; the lines it has are not added again.
	have := map[string]bool{}
	into := -1

	for i, old := range items {
		if old.Key == it.Key && old.Open() {
			into = i

			for _, line := range strings.Split(old.Text, "\n") {
				have[line] = true
			}

			break
		}
	}

	var fresh []string

	for _, line := range lines {
		if !have[line] {
			have[line] = true
			fresh = append(fresh, line)
		}
	}

	switch {
	case len(fresh) == 0 && into >= 0:
		return items[into], 0, nil
	case len(fresh) == 0:
		return it, 0, nil
	case into < 0:
		it.Text = strings.Join(append([]string{it.Text}, fresh...), "\n")
		it, err = s.Add(it, now)

		return it, len(fresh), err
	}

	old := items[into]
	old.Text, old.Updated = old.Text+"\n"+strings.Join(fresh, "\n"), now

	return old, len(fresh), s.Put(old)
}

// Put writes an item over its file.
func (s *Store) Put(it Item) error { return s.write(it, false) }

func (s *Store) write(it Item, fresh bool) error {
	if !idRe.MatchString(it.ID) {
		return fmt.Errorf("later: bad id %q", it.ID)
	}

	if err := fsx.MkdirAll(s.Dir, 0o700); err != nil {
		return fmt.Errorf("later: %w", err)
	}

	raw, err := json.MarshalIndent(it, "", "  ")
	if err != nil {
		return err
	}

	path := filepath.Join(s.Dir, it.ID+".json")

	write := fsx.WriteFile
	if fresh {
		// A new one takes its name with its content, and only when the name is free.
		write = fsx.CreateFile
	}

	if err := write(path, raw, 0o600); err != nil {
		return fmt.Errorf("later: %w", err)
	}

	return nil
}

// Get reads one item; "3", "l-3" and "L-3" are L-3.
func (s *Store) Get(id string) (Item, error) {
	id = Normalize(id)
	if !idRe.MatchString(id) {
		return Item{}, fmt.Errorf("no item %s", id)
	}

	it, err := read(filepath.Join(s.Dir, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return it, fmt.Errorf("no item %s", id)
	}

	return it, err
}

func read(path string) (Item, error) {
	var it Item

	raw, err := os.ReadFile(path)
	if err != nil {
		return it, err
	}

	name := strings.TrimSuffix(filepath.Base(path), ".json")

	if err := json.Unmarshal(raw, &it); err != nil {
		return it, fmt.Errorf("later %s: %w", name, err)
	}

	if it.ID != name {
		return it, fmt.Errorf("later %s: the file says it is %q", name, it.ID)
	}

	return it, nil
}

// Scan reads every item, oldest first, and names the files it could not read.
func (s *Store) Scan() (items []Item, problems []string, err error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}

	if err != nil {
		return nil, nil, fmt.Errorf("later: %w", err)
	}

	for _, e := range entries {
		if !fileRe.MatchString(e.Name()) {
			continue
		}

		it, err := read(filepath.Join(s.Dir, e.Name()))
		if err != nil {
			problems = append(problems, err.Error())

			continue
		}

		items = append(items, it)
	}

	sort.Slice(items, func(i, j int) bool { return num(items[i].ID) < num(items[j].ID) })

	return items, problems, nil
}

// Parked is every item still on the list, oldest first.
func (s *Store) Parked() []Item {
	all, _, _ := s.Scan()

	var out []Item

	for _, it := range all {
		if it.Open() {
			out = append(out, it)
		}
	}

	return out
}

// Close takes an open item off the list as done, dropped or taken; note, when given, replaces its note.
func (s *Store) Close(id string, st State, note string, now time.Time) (Item, error) {
	it, err := s.Get(id)
	if err != nil {
		return it, err
	}

	if !it.Open() {
		return it, fmt.Errorf("%s is already %s", it.ID, it.State)
	}

	it.State, it.Updated = st, now
	if note != "" {
		it.Note = note
	}

	return it, s.Put(it)
}

// Keep stamps an open item as reviewed and still standing; note, when given, replaces its note, as Close's does. sweep is the
// open sweep task that lists the item, "" when none does: the keep is its verdict.
func (s *Store) Keep(id, note, sweep string, now time.Time) (Item, error) {
	it, err := s.Get(id)
	if err != nil {
		return it, err
	}

	if !it.Open() {
		return it, fmt.Errorf("%s is already %s", it.ID, it.State)
	}

	it.Reviewed, it.KeptFor, it.Updated = now, sweep, now
	if note != "" {
		it.Note = note
	}

	return it, s.Put(it)
}

// Normalize turns 3, l-3 and L-3 into L-3.
func Normalize(id string) string {
	id = strings.ToUpper(strings.TrimSpace(id))
	if _, err := strconv.Atoi(id); err == nil {
		return "L-" + id
	}

	return id
}

func num(id string) int {
	v, _ := strconv.Atoi(strings.TrimPrefix(id, "L-"))

	return v
}
