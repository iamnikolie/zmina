// Package plain keeps the owner's layer of the ledger: each work, step and ask said again in a few short lines in the
// owner's language, with no ids, paths or role jargon. The roles' own text stays as it is and is what they read; this
// layer is made by zmina (a small model, once for each version of a record) and is what the board shows the owner.
//
// One JSON file a record under plain/ in the crew's state: work-W-3.json, step-T-12.json, ask-A-5.json. Each says which
// version of its record it was made from (Print), so a record that changed reads as stale and is made again. The
// dispatcher's rule texts are kept the same way, a file a language for the whole crew file (rules.go).
package plain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// The kinds of record the layer is kept for.
const (
	Work = "work"
	Step = "step"
	Ask  = "ask"
)

// Check is one line of a work's done check: as a requirement for the roles (EARS: "When …, … shall …"), how it is
// checked, and the same in the owner's words.
type Check struct {
	EARS  string `json:"ears"`
	How   string `json:"how,omitempty"`
	Plain string `json:"plain"`
}

// Entry is one record said for the owner. Which fields are set depends on its kind.
type Entry struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	// Lang is the language it is written in; Print the version of the record (and language) it was made from.
	Lang  string    `json:"lang"`
	Print string    `json:"print"`
	At    time.Time `json:"at"`
	Cost  float64   `json:"cost,omitempty"`
	// Failed says why no text passed the checks; the record is not tried again until it changes.
	Failed string `json:"failed,omitempty"`

	// A work: what the owner gets, its done check line by line, and why the check is unclear when it is.
	// DoneWhen is the done check as it read when Checks were made from it: the roles are given Checks only while it reads so.
	Gets     string  `json:"gets,omitempty"`
	DoneWhen string  `json:"done_when,omitempty"`
	Checks   []Check `json:"checks,omitempty"`
	Unclear  string  `json:"unclear,omitempty"`

	// A step: what is being done (while it is open) or what was done (once it closed), and which of its work's checks
	// its handoff shows met (their indexes in the work's Checks).
	Now string `json:"now,omitempty"`
	Did string `json:"did,omitempty"`
	Met []int  `json:"met,omitempty"`
	// A closed step is interpreted separately for each work. Indexes have meaning only
	// within the exact ordered checklist that was supplied to the model.
	WorkID    string `json:"work_id,omitempty"`
	Checklist string `json:"checklist,omitempty"`

	// An ask: the question, its options in the same order as the asker's, and the recommended answer.
	Question string   `json:"question,omitempty"`
	Options  []string `json:"options,omitempty"`
	Rec      string   `json:"rec,omitempty"`
}

// CheckRevision identifies the source work and the generated lines. A new interpretation
// of the same done check can split or reorder lines without changing the source print.
func (e Entry) CheckRevision() string {
	if e.Kind != Work || e.ID == "" || e.Print == "" || !e.OK() || len(e.Checks) == 0 {
		return ""
	}

	raw, _ := json.Marshal(e.Checks)
	return Print(e.ID, e.Print, e.DoneWhen, string(raw))
}

// ChecksFor is the work's done check as lines for the roles, while they were made from doneWhen as it reads now.
func (s *Store) ChecksFor(id, doneWhen string) []Check {
	e, ok := s.Get(Work, id)
	if !ok || !e.OK() || e.DoneWhen != doneWhen {
		return nil
	}

	return e.Checks
}

// OK reports whether the entry holds text (it did not fail).
func (e Entry) OK() bool { return e.Failed == "" }

// Store keeps the entries of one crew.
type Store struct {
	Dir    string
	workID string
}

// ForWork selects the cache of closed steps for one work. The empty ID keeps
// the original task-wide cache for active steps.
func (s *Store) ForWork(workID string) *Store {
	return &Store{Dir: s.Dir, workID: workID}
}

// In is the store under a crew's state directory.
func In(stateDir string) *Store { return &Store{Dir: filepath.Join(stateDir, "plain")} }

var idRe = regexp.MustCompile(`^[A-Za-z]+-[0-9]+$`)

func (s *Store) path(kind, id string) (string, error) {
	if kind != Work && kind != Step && kind != Ask || !idRe.MatchString(id) {
		return "", fmt.Errorf("plain: no record %s %q", kind, id)
	}

	if s.workID != "" {
		if kind != Step || !idRe.MatchString(s.workID) || !strings.HasPrefix(s.workID, "W-") {
			return "", fmt.Errorf("plain: invalid step scope %q", s.workID)
		}
		id += "-" + s.workID
	}
	return filepath.Join(s.Dir, kind+"-"+id+".json"), nil
}

// Get reads one entry; ok is false when there is none (or it does not read).
func (s *Store) Get(kind, id string) (Entry, bool) {
	p, err := s.path(kind, id)
	if err != nil {
		return Entry{}, false
	}

	raw, err := os.ReadFile(p)
	if err != nil {
		return Entry{}, false
	}

	var e Entry
	if json.Unmarshal(raw, &e) != nil {
		return Entry{}, false
	}

	return e, true
}

// Fresh is the entry when it was made from this version of its record, in this language.
func (s *Store) Fresh(kind, id, print string) (Entry, bool) {
	e, ok := s.Get(kind, id)
	if !ok || e.Print != print {
		return Entry{}, false
	}

	return e, true
}

// Put writes an entry over its file.
func (s *Store) Put(e Entry) error {
	p, err := s.path(e.Kind, e.ID)
	if err != nil {
		return err
	}

	raw, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}

	if err := fsx.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(p, append(raw, '\n'), 0o600)
}

// Print is the version of a record in a language: a hash of the language and the record's text, part by part.
func Print(lang string, parts ...string) string {
	h := sha256.New()
	h.Write([]byte(lang))

	for _, p := range parts {
		h.Write([]byte{0})
		h.Write([]byte(p))
	}

	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Ledger is what the layer cost on one day, kept in one file for every crew of a machine, so that the owner's daily cap
// holds for them all.
type Ledger struct{ Path string }

type spend struct {
	Day  string  `json:"day"`
	Cost float64 `json:"cost"`
}

func (l Ledger) read(day string) float64 {
	raw, err := os.ReadFile(l.Path)
	if err != nil {
		return 0
	}

	var sp spend
	if json.Unmarshal(raw, &sp) != nil || sp.Day != day {
		return 0
	}

	return sp.Cost
}

// Spent is what the layer cost on day (2006-01-02).
func (l Ledger) Spent(day string) float64 { return l.read(day) }

// Spend adds cost to day's spend, under a lock: crews of one machine write it alike.
func (l Ledger) Spend(day string, cost float64) error {
	if err := fsx.MkdirAll(filepath.Dir(l.Path), 0o700); err != nil {
		return err
	}

	f, err := os.OpenFile(l.Path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}

	defer func() { _ = f.Close() }()

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}

	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()

	raw, err := json.Marshal(spend{Day: day, Cost: l.read(day) + cost})
	if err != nil {
		return err
	}

	return fsx.WriteFile(l.Path, append(raw, '\n'), 0o600)
}

var (
	idsRe  = regexp.MustCompile(`\b[A-Z]{1,2}-[0-9]+\b`)
	hashRe = regexp.MustCompile(`\b[0-9a-f]{7,40}\b`)
	pathRe = regexp.MustCompile(`(^|[\s(])(~|\.{1,2})?/[\w.-]+/|\b[\w-]+\.(go|ts|tsx|js|mjs|json|md|yaml|yml|sh|py|css|html|toml|sql)\b`)
	cmdRe  = regexp.MustCompile("`|--[a-z][a-z-]+")
	digit  = regexp.MustCompile(`[0-9]`)
	letter = regexp.MustCompile(`[a-f]`)
)

// Lint says what is wrong with a line written for the owner: a task or ask id, a commit hash, a path or file name, a
// command, or more than max characters. Empty means it passes.
func Lint(text string, max int) []string {
	var out []string

	if strings.TrimSpace(text) == "" {
		return []string{"it is empty"}
	}

	if m := idsRe.FindString(text); m != "" {
		out = append(out, "it names an id ("+m+")")
	}

	for _, m := range hashRe.FindAllString(text, -1) {
		if digit.MatchString(m) && letter.MatchString(m) {
			out = append(out, "it names a commit hash ("+m+")")

			break
		}
	}

	if m := pathRe.FindString(text); m != "" {
		out = append(out, "it names a path or a file ("+strings.TrimSpace(m)+")")
	}

	if cmdRe.MatchString(text) {
		out = append(out, "it quotes a command or a flag")
	}

	if n := utf8.RuneCountInString(text); n > max {
		out = append(out, fmt.Sprintf("it is %d characters long, more than %d", n, max))
	}

	return out
}

// Lengths of the owner's lines, in characters.
const (
	MaxLine     = 160
	MaxQuestion = 300
	MaxOption   = 60
)

// LintEntry is every problem of an entry's owner lines, each named by its field.
func LintEntry(e Entry) []string {
	var out []string

	add := func(field, text string, max int) {
		for _, p := range Lint(text, max) {
			out = append(out, field+": "+p)
		}
	}

	switch e.Kind {
	case Work:
		add("gets", e.Gets, MaxLine)

		for i, c := range e.Checks {
			add(fmt.Sprintf("checks[%d].plain", i), c.Plain, MaxLine)
		}

		if e.Unclear != "" {
			add("unclear", e.Unclear, MaxLine)
		}
	case Step:
		if e.Did != "" {
			add("did", e.Did, MaxLine)
		} else {
			add("now", e.Now, MaxLine)
		}
	case Ask:
		add("question", e.Question, MaxQuestion)

		for i, o := range e.Options {
			add(fmt.Sprintf("options[%d]", i), o, MaxOption)
		}

		if e.Rec != "" {
			add("rec", e.Rec, MaxLine)
		}
	}

	return out
}
