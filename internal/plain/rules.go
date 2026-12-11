package plain

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// Rules are the texts of a crew's dispatch rules (each standing order's line and why, the notes, the routes' rows) said
// in the owner's language. One file a language, dispatch-<lang>.json, made once for each version of the crew file: Print
// says which. Said keeps each English text beside its translation, so a text the code words differently one day simply
// is not found and shows in English.
type Rules struct {
	Lang string `json:"lang"`
	// Print is the crew file's version (its sum) and the language the texts were made from.
	Print string    `json:"print"`
	At    time.Time `json:"at"`
	Cost  float64   `json:"cost,omitempty"`
	// Failed says why no text passed the checks; the version is not tried again until the crew file changes.
	Failed string            `json:"failed,omitempty"`
	Said   map[string]string `json:"said,omitempty"`
}

// OK reports whether the rules hold text (they did not fail).
func (r Rules) OK() bool { return r.Failed == "" }

var langRe = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{2,8})?$`)

func (s *Store) rulesPath(lang string) (string, error) {
	if !langRe.MatchString(lang) {
		return "", fmt.Errorf("plain: no language %q", lang)
	}

	return filepath.Join(s.Dir, "dispatch-"+lang+".json"), nil
}

// GetRules reads the rules kept for a language; ok is false when there are none (or they do not read).
func (s *Store) GetRules(lang string) (Rules, bool) {
	p, err := s.rulesPath(lang)
	if err != nil {
		return Rules{}, false
	}

	raw, err := os.ReadFile(p)
	if err != nil {
		return Rules{}, false
	}

	var r Rules
	if json.Unmarshal(raw, &r) != nil {
		return Rules{}, false
	}

	return r, true
}

// FreshRules are the rules of a language when they were made from this version (print).
func (s *Store) FreshRules(lang, print string) (Rules, bool) {
	r, ok := s.GetRules(lang)
	if !ok || r.Print != print {
		return Rules{}, false
	}

	return r, true
}

// PutRules writes the rules over their language's file.
func (s *Store) PutRules(r Rules) error {
	p, err := s.rulesPath(r.Lang)
	if err != nil {
		return err
	}

	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}

	if err := fsx.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(p, append(raw, '\n'), 0o600)
}
