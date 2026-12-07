package learn

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/fsx"
)

// Keep is how far back the history goes: sixteen weeks, enough for a verdict's window after a base of four.
const Keep = 16 * 7

// Row is one crew's day: what each signal counted, by role, and the denominators.
type Row struct {
	// Day is the day counted (2006-01-02, the counting crew's clock).
	Day string `json:"day"`
	// Crew is the crew's key (default, or the name of its ~/.zmina/<name>/ directory); Node the mesh node it is on,
	// "" for this one when it has no node.
	Crew string `json:"crew"`
	Node string `json:"node,omitempty"`
	// Version is the zmina that counted the day the morning after it; a day counted later (from what the log still
	// held) has none, as the zmina that ran it is not known.
	Version string `json:"version,omitempty"`
	// Counts are signal -> role -> how many; a signal or a role with none is left out.
	Counts map[string]map[string]int `json:"counts,omitempty"`
	// Den are the denominators: tasks closed as done, review verdicts.
	Den map[string]int `json:"den,omitempty"`
}

// Total is a signal's count over the roles.
func (r Row) Total(signal string) int {
	n := 0
	for _, c := range r.Counts[signal] {
		n += c
	}

	return n
}

// Days are the days from first to last, both counted, as 2006-01-02; none when last is before first.
func Days(first, last string) []string {
	a, err1 := time.Parse(time.DateOnly, first)
	b, err2 := time.Parse(time.DateOnly, last)

	if err1 != nil || err2 != nil {
		return nil
	}

	var out []string
	for d := a; !d.After(b); d = d.AddDate(0, 0, 1) {
		out = append(out, d.Format(time.DateOnly))
	}

	return out
}

// AddDays is day moved by n days.
func AddDays(day string, n int) string {
	d, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}

	return d.AddDate(0, 0, n).Format(time.DateOnly)
}

// Count makes one row per day from first to last (2006-01-02, both counted) out of a crew's events, the days cut at
// loc's midnight. A day with no event of any signal still gets its row: a zero is a count too.
//
// The first day the log holds is never counted: the log is cut by size, so that day is likely only its end. A day
// before it gets no row at all, as nothing about it is known.
func Count(evs []events.Event, loc *time.Location, crewKey, node, first, last string) []Row {
	if loc == nil {
		loc = time.Local
	}

	if len(evs) == 0 {
		return nil
	}

	oldest := evs[0].TS
	for _, e := range evs {
		if e.TS.Before(oldest) {
			oldest = e.TS
		}
	}

	if known := AddDays(oldest.In(loc).Format(time.DateOnly), 1); known > first {
		first = known
	}

	days := Days(first, last)
	if len(days) == 0 {
		return nil
	}

	rows := make(map[string]*Row, len(days))
	for _, d := range days {
		rows[d] = &Row{Day: d, Crew: crewKey, Node: node}
	}

	for _, e := range evs {
		r := rows[e.TS.In(loc).Format(time.DateOnly)]
		if r == nil {
			continue
		}

		signal, den := Classify(e)
		if signal != "" {
			if r.Counts == nil {
				r.Counts = map[string]map[string]int{}
			}

			if r.Counts[signal] == nil {
				r.Counts[signal] = map[string]int{}
			}

			r.Counts[signal][e.Role]++
		}

		if den != "" {
			if r.Den == nil {
				r.Den = map[string]int{}
			}

			r.Den[den]++
		}
	}

	out := make([]Row, 0, len(days))
	for _, d := range days {
		out = append(out, *rows[d])
	}

	return out
}

// Store is the history: counts.jsonl, one row a line, every crew counted from this node in one file.
type Store struct {
	Path string
}

// Load reads every row; a line that does not parse is skipped, a missing file is no rows.
func (s Store) Load() ([]Row, error) {
	f, err := os.Open(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("learn: %w", err)
	}

	defer func() { _ = f.Close() }()

	var out []Row

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)

	for sc.Scan() {
		var r Row
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.Day != "" && r.Crew != "" {
			out = append(out, r)
		}
	}

	return out, sc.Err()
}

// Last is the newest day the history holds for a crew on a node, "" when none.
func Last(rows []Row, crewKey, node string) string {
	last := ""

	for _, r := range rows {
		if r.Crew == crewKey && r.Node == node && r.Day > last {
			last = r.Day
		}
	}

	return last
}

// Add writes rows the history does not hold yet (by crew, node and day: a day is counted once) and drops the rows
// older than Keep days before today; it says how many were added. The file is written whole and swapped in, so a
// reader never sees half of it.
func (s Store) Add(rows []Row, today string) (int, error) {
	have, err := s.Load()
	if err != nil {
		return 0, err
	}

	type key struct{ crew, node, day string }

	seen := map[key]bool{}
	for _, r := range have {
		seen[key{r.Crew, r.Node, r.Day}] = true
	}

	added := 0

	for _, r := range rows {
		k := key{r.Crew, r.Node, r.Day}
		if !seen[k] {
			seen[k] = true
			have = append(have, r)
			added++
		}
	}

	oldest := AddDays(today, -Keep)
	have = slices.DeleteFunc(have, func(r Row) bool { return r.Day < oldest })

	slices.SortStableFunc(have, func(a, b Row) int {
		switch {
		case a.Day != b.Day:
			return cmp.Compare(a.Day, b.Day)
		case a.Node != b.Node:
			return cmp.Compare(a.Node, b.Node)
		default:
			return cmp.Compare(a.Crew, b.Crew)
		}
	})

	var buf bytes.Buffer

	for _, r := range have {
		raw, err := json.Marshal(r)
		if err != nil {
			return 0, err
		}

		buf.Write(append(raw, '\n'))
	}

	if err := fsx.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return 0, fmt.Errorf("learn: %w", err)
	}

	if err := fsx.WriteFile(s.Path, buf.Bytes(), 0o600); err != nil {
		return 0, fmt.Errorf("learn: %w", err)
	}

	return added, nil
}
