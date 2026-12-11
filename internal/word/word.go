// Package word is the owner's word, given once: what a role heard him decide in its own chat, recorded with the quote,
// the topic, where (role, session, task) and when, one JSON file per record under words/ next to the crew file; the
// owner's answers on his todo read as the same kind of record; and the rule that tells a new question to him that repeats
// one he already answered, by the same topic or nearly the same words.
package word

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
	"unicode"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/fsx"
)

// Word is one thing the owner said, as the role that heard it recorded it.
type Word struct {
	ID string `json:"id"`
	// Quote is his words, as he said them; About the topic they settle, a few words (the key a question is matched by).
	Quote string `json:"quote"`
	About string `json:"about,omitempty"`
	// Role heard it, in Session (the runtime's conversation id, when it says one), about Task when given.
	Role    string `json:"role,omitempty"`
	Session string `json:"session,omitempty"`
	Task    string `json:"task,omitempty"`
	// Entered is set when a session of another crew recorded it in this crew's files.
	Entered string    `json:"entered,omitempty"`
	At      time.Time `json:"at"`
}

var (
	idRe   = regexp.MustCompile(`^S-([0-9]+)$`)
	fileRe = regexp.MustCompile(`^S-([0-9]+)\.json$`)
)

// Store keeps one crew's records. Callers hold zmina's state lock while they write.
type Store struct {
	Dir string
}

// Add gives w the next id (S-<n>, above every file in the directory) and writes it; it never replaces a file. A record
// is never changed after.
func (s Store) Add(w Word) (Word, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return w, fmt.Errorf("words: %w", err)
	}

	n := 0

	for _, e := range entries {
		if m := fileRe.FindStringSubmatch(e.Name()); m != nil {
			if v, _ := strconv.Atoi(m[1]); v > n {
				n = v
			}
		}
	}

	w.ID = "S-" + strconv.Itoa(n+1)

	if err := fsx.MkdirAll(s.Dir, 0o700); err != nil {
		return w, fmt.Errorf("words: %w", err)
	}

	raw, err := json.MarshalIndent(w, "", "  ")
	if err != nil {
		return w, err
	}

	if err := fsx.CreateFile(filepath.Join(s.Dir, w.ID+".json"), raw, 0o600); err != nil {
		return w, fmt.Errorf("words: %w", err)
	}

	return w, nil
}

// Scan reads every record, oldest first, and names the files it could not read.
func (s Store) Scan() (out []Word, problems []string, err error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}

	if err != nil {
		return nil, nil, fmt.Errorf("words: %w", err)
	}

	for _, e := range entries {
		if !fileRe.MatchString(e.Name()) {
			continue
		}

		var w Word

		raw, err := os.ReadFile(filepath.Join(s.Dir, e.Name()))
		if err == nil {
			err = json.Unmarshal(raw, &w)
		}

		if err == nil && w.ID+".json" != e.Name() {
			err = fmt.Errorf("the file says it is %q", w.ID)
		}

		if err != nil {
			problems = append(problems, "word "+strings.TrimSuffix(e.Name(), ".json")+": "+err.Error())

			continue
		}

		out = append(out, w)
	}

	sort.Slice(out, func(i, j int) bool { return num(out[i].ID) < num(out[j].ID) })

	return out, problems, nil
}

func num(id string) int {
	v, _ := strconv.Atoi(strings.TrimPrefix(id, "S-"))

	return v
}

// ValidID reports whether id names a record (S-<n>).
func ValidID(id string) bool { return idRe.MatchString(id) }

// Kinds of Said.
const (
	// KindWord is a record a role made of what it heard (zmina said).
	KindWord = "word"
	// KindAnswer is the owner's answer to an ask on his todo.
	KindAnswer = "answer"
)

// Said is the owner's word as every node of an organization reads it: a record (KindWord) or an answer on the todo
// (KindAnswer). Crew and Node say where it lives; the crew's own read sets Crew, the organization's read the Node.
type Said struct {
	Ref  string `json:"ref"` // S-3, or the ask's A-3
	Kind string `json:"kind"`
	// About is the topic; Question the ask's text (an answer only); Words what the owner said: the quote, or his answer.
	About    string `json:"about,omitempty"`
	Question string `json:"question,omitempty"`
	Words    string `json:"words"`
	// Role is who heard it, or who asked; Session and Task where.
	Role    string    `json:"role,omitempty"`
	Session string    `json:"session,omitempty"`
	Task    string    `json:"task,omitempty"`
	At      time.Time `json:"at"`
	Crew    string    `json:"crew,omitempty"`
	Node    string    `json:"node,omitempty"`
}

// FromWord is a record as Said.
func FromWord(w Word, crew string) Said {
	return Said{Ref: w.ID, Kind: KindWord, About: w.About, Words: w.Quote, Role: w.Role, Session: w.Session, Task: w.Task,
		At: w.At, Crew: crew}
}

// closedByKept is when asks began to keep who closed them (ClosedBy): an ask closed before it with none may be the
// owner's answer; one closed after it with none was closed by zmina itself.
var closedByKept = time.Date(2026, 11, 13, 19, 26, 47, 0, time.UTC)

// ownersHand reports whether an ask closed by by, at, was answered by the owner himself: at the keyboard or on the page
// (owner, also "owner, entered by …"), or through a plugin he answered on. A role's close (a lead's answer, or the owner's
// words a role recorded) and zmina's own (no closer, since closers were kept) are not his: a role records what it heard
// him say with zmina said.
func ownersHand(by string, at time.Time) bool {
	switch {
	case by == "owner" || strings.HasPrefix(by, "owner, ") || strings.HasPrefix(by, "plugin "):
		return true
	case by == "":
		return at.Before(closedByKept)
	}

	return false
}

// FromAsk is the owner's answer to a, ok false when a is no question of his that he answered himself: still open,
// addressed to a role, closed by a role or by zmina (see ownersHand), a role's own decided item, a typed or acted ask
// (its words are zmina's, bound to one task or push), one parked or set aside, or one closed unanswered.
func FromAsk(a asks.Ask, crew string) (Said, bool) {
	if a.Open() || !a.ForOwner() || a.Kind == asks.Decided || a.Rule != nil || a.Action != nil || a.LapsedUnanswered() ||
		!ownersHand(a.ClosedBy, a.Updated) {
		return Said{}, false
	}

	var words string

	switch a.State {
	case asks.Yes:
		words = "yes"
		if a.Rec != "" {
			words += ": " + a.Rec
		}
	case asks.Answered:
		words = a.Answer
	case asks.Done:
		words = "done"
		if a.Answer != "" {
			words += ": " + a.Answer
		}
	default:
		return Said{}, false
	}

	return Said{Ref: a.ID, Kind: KindAnswer, About: a.About, Question: a.Text, Words: words, Role: a.Role, Task: a.Task,
		At: a.Updated, Crew: crew}, true
}

// Key is s folded for a match: lower case, letters and digits only, the words one space apart. "Ship on Friday?" and
// "ship on friday" are one key.
func Key(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}), " ")
}

// RefusedExit is zmina todo add's exit code when it refuses a question that repeats the owner's word: a caller that runs
// it (the dispatcher pass) tells such a refusal from a command that broke by the code, whatever its output.
const RefusedExit = 7

// MaxAge is how old the owner's word on a topic may be and still refuse a question on it: past it the question is asked.
const MaxAge = 30 * 24 * time.Hour

// minKey is how long a folded text must be to match on its words: a key shorter than that ("ok", "yes?") says too
// little to name a question by.
const minKey = 12

// Repeat is the newest of said on the topic about (the same key), at most MaxAge old at now, that a new question on that
// topic repeats; ok false for none. Only a topic a role named on purpose refuses a question: never its words.
func Repeat(about string, said []Said, now time.Time) (Said, bool) {
	k := Key(about)
	if k == "" {
		return Said{}, false
	}

	return newest(said, func(s Said) bool { return Key(s.About) == k && now.Sub(s.At) <= MaxAge })
}

// Like is the newest answer of the owner's to a question in nearly the same words as text (the same key, minKey long at
// least); ok false for none. It refuses nothing: the asker is told it beside the question it asked.
func Like(text string, said []Said) (Said, bool) {
	k := Key(text)
	if len(k) < minKey {
		return Said{}, false
	}

	return newest(said, func(s Said) bool { return s.Kind == KindAnswer && Key(s.Question) == k })
}

func newest(said []Said, hit func(Said) bool) (Said, bool) {
	var (
		best Said
		ok   bool
	)

	for _, s := range said {
		if hit(s) && (!ok || s.At.After(best.At)) {
			best, ok = s, true
		}
	}

	return best, ok
}
