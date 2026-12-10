package learn

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/fsx"
)

// A crew that carries learn keeps its count, its state and its lock under learn/ next to the crew file; the ticker's beat
// counts every crew of the node into it. This file is the crew's side of it: the history's place, the state, the lock and
// the day's count of one crew. The beat and the commands are cmd's.

// Dir is where a crew that carries learn keeps its count: counts.jsonl, state.json and a lock.
func Dir(c *crew.Crew) string { return filepath.Join(c.Layout().Dir, "learn") }

func StoreOf(c *crew.Crew) Store {
	return Store{Path: filepath.Join(Dir(c), "counts.jsonl")}
}

// State is the count's own record: the last day the beat counted, and the count each signal was last reported
// at (a rise sleeps until it passes it).
type State struct {
	Counted string         `json:"counted,omitempty"`
	Snoozed map[string]int `json:"snoozed,omitempty"`
	// Passed is the Monday of the last week's pass; Running when one began; LastError why the last one failed.
	Passed string `json:"passed,omitempty"`
	// Checked is the last day the picks were looked at: once a day is enough for a verdict.
	Checked   string    `json:"checked,omitempty"`
	Running   time.Time `json:"running,omitzero"`
	LastError string    `json:"last_error,omitempty"`
	// Reserved is the budget the running pass was given, held before its seat starts: a pass that never comes back
	// is counted at it when the next one finds it gone. With no pass running it is a cost the log did not take: the
	// next pass writes it before it starts, or does not start.
	Reserved float64 `json:"reserved,omitempty"`
	// Weeks is what the passes of each week cost, keyed by its Monday, kept here as well as in the log: the log's lines
	// go with its rotation. A week's total is only ever raised (by a pass's cost, or to the log's sum when a pass
	// starts), never reset or written over: a clock that steps into another week and back finds the week as it left it.
	Weeks map[string]float64 `json:"weeks,omitempty"`
	// Week and Spent are the one week an older zmina kept: read into Weeks, never written again.
	Week  string  `json:"week,omitempty"`
	Spent float64 `json:"spent,omitempty"`
	// Open is the week's question while it waits; Picks the candidates the owner picked; Past every candidate
	// offered and how it was answered, for the next passes.
	Open  *Open  `json:"open,omitempty"`
	Picks []Pick `json:"picks,omitempty"`
	Past  []Past `json:"past,omitempty"`
}

func LoadState(c *crew.Crew) State {
	st, _ := ReadState(c)

	return st
}

// ReadState is LoadState for a writer: a state that does not read is an error, never an empty state written
// over it (it holds the week's spend). None yet is the empty state.
func ReadState(c *crew.Crew) (State, error) {
	var st State

	raw, err := os.ReadFile(filepath.Join(Dir(c), "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}

	if err != nil {
		return State{}, fmt.Errorf("learn/state.json: %w", err)
	}

	if err := json.Unmarshal(raw, &st); err != nil {
		return State{}, fmt.Errorf("learn/state.json: %w", err)
	}

	// An older zmina's one week folds into Weeks: its spend kept, the pair not written again.
	if st.Week != "" {
		st.Raise(st.Week, st.Spent)
	}

	st.Week, st.Spent = "", 0

	return st, nil
}

// KeepWeeks is how many weeks the state keeps the spend of: the newest by their Monday. A clock stepped far
// ahead adds one week, and does not push out the ones before it.
const KeepWeeks = 104

// WeekSpent is what the state holds the week of monday cost.
func (st State) WeekSpent(monday string) float64 { return st.Weeks[monday] }

// Charge adds a cost to the week of monday.
func (st *State) Charge(monday string, usd float64) {
	st.Raise(monday, st.Weeks[monday]+usd)
}

// Raise takes the week of monday up to usd, when it holds less: a week's total never goes down.
func (st *State) Raise(monday string, usd float64) {
	if monday == "" || usd <= st.Weeks[monday] {
		return
	}

	if st.Weeks == nil {
		st.Weeks = map[string]float64{}
	}

	st.Weeks[monday] = usd

	if len(st.Weeks) > KeepWeeks {
		keys := make([]string, 0, len(st.Weeks))
		for k := range st.Weeks {
			keys = append(keys, k)
		}

		sort.Strings(keys)

		for _, k := range keys[:len(keys)-KeepWeeks] {
			delete(st.Weeks, k)
		}
	}
}

func SaveState(c *crew.Crew, st State) error {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}

	if err := fsx.MkdirAll(Dir(c), 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(filepath.Join(Dir(c), "state.json"), append(raw, '\n'), 0o600)
}

// Crew is one crew this node counts: its key, its events and its clock.
type Crew struct {
	Key    string
	Events string
	Loc    *time.Location
}

// CountCrew counts one crew's days from first to last out of its event log.
func CountCrew(lc Crew, first, last string) ([]Row, error) {
	log := events.Log{Path: lc.Events}

	evs, err := log.Read(events.Filter{})
	if err != nil {
		return nil, err
	}

	return Count(evs, lc.Loc, lc.Key, "", first, last), nil
}

// Yesterday is the last whole day on a clock.
func Yesterday(now time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}

	return now.In(loc).AddDate(0, 0, -1).Format(time.DateOnly)
}

// VerdictsDue says whether a pick still waits for its task or its verdict: the beat looks once a day for it.
func VerdictsDue(st State) bool {
	for _, p := range st.Picks {
		if p.Verdict == "" || p.Verdict == Helped {
			return true
		}
	}

	return false
}

// Lock takes the history's lock without waiting: a beat that finds it taken leaves the count to the holder.
func Lock(c *crew.Crew) (func(), bool) {
	if err := fsx.MkdirAll(Dir(c), 0o700); err != nil {
		return nil, false
	}

	f, err := os.OpenFile(filepath.Join(Dir(c), "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}

	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		_ = f.Close()

		return nil, false
	}

	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, true
}

// Cells is what a node answers a peer's learn counts --cells with: its crews' rows, numbers only.
type Cells struct {
	Rows     []Row    `json:"rows"`
	Problems []string `json:"problems,omitempty"`
}
