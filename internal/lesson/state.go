package lesson

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// Open is the lessons merge request that waits on the owner; while one is open, new lessons wait.
type Open struct {
	Branch string   `json:"branch"`
	Target string   `json:"target"`
	URL    string   `json:"url,omitempty"`
	Base   string   `json:"base"`
	Tip    string   `json:"tip"`
	IDs    []string `json:"ids"`
	// Applied are the lessons committed in it (IDs also holds the questions that ride with it): a squash merge is
	// recognized by the target's messages naming these.
	Applied []string  `json:"applied,omitempty"`
	Todo    string    `json:"todo,omitempty"`
	Opened  time.Time `json:"opened"`
	// Waiting is the count of new lessons the todo last said; the todo is rewritten when it changes.
	Waiting int `json:"waiting,omitempty"`
}

// RunState is the triage's own record, next to the lessons: the open merge request, the last run and its cost.
type RunState struct {
	Open    *Open     `json:"open,omitempty"`
	LastRun time.Time `json:"last_run,omitzero"`
	// LastError is why the last run failed, empty when it did not.
	LastError string  `json:"last_error,omitempty"`
	LastCost  float64 `json:"last_cost,omitempty"`
	// Running is when a run began; a run older than an hour is taken as gone.
	Running time.Time `json:"running,omitzero"`
	// Checked is when the open merge request was last looked at on the remote.
	Checked time.Time `json:"checked,omitzero"`
	// Catchup is the command the owner was given to bring the roles' checkout up to the merge, until it has it.
	Catchup string `json:"catchup,omitempty"`
	// Held is why scheduled runs wait: a push the remote or its pre-push hook refused would be refused again, the
	// seats paid each day for nothing. A run by hand tries again; one that pushes clears it.
	Held string `json:"held,omitempty"`
	// Asked are the questions the runs put to the owner, as QuestionKey has them: the same question is not asked again.
	Asked []string `json:"asked,omitempty"`
}

// askedKeep is how many asked questions the state remembers, the newest.
const askedKeep = 500

// QuestionKey is a question as two runs' are compared: the lesson id it starts with left out, case and spacing aside.
// The rule the run quotes after the id stays in it: the same question about another rule is another question, and only
// the same rule filed again (by another role, or after its lesson was settled) asks nothing new.
func QuestionKey(q string) string {
	q = leadingID.ReplaceAllString(strings.TrimSpace(q), "")

	return strings.ToLower(strings.Join(strings.Fields(q), " "))
}

var leadingID = regexp.MustCompile(`^LS-[0-9]+\s+`)

// Fresh is the questions not asked before, nor twice among them. It records nothing: Remember does, once they reached
// the owner's todo, so a question whose todo could not be written is asked again.
func (st *RunState) Fresh(questions []string) []string {
	seen := map[string]bool{}
	for _, k := range st.Asked {
		seen[k] = true
	}

	var out []string

	for _, q := range questions {
		k := QuestionKey(q)
		if seen[k] {
			continue
		}

		seen[k] = true

		out = append(out, q)
	}

	return out
}

// Remember records questions as asked, keeping the newest askedKeep.
func (st *RunState) Remember(questions []string) {
	for _, q := range questions {
		if k := QuestionKey(q); !slices.Contains(st.Asked, k) {
			st.Asked = append(st.Asked, k)
		}
	}

	if len(st.Asked) > askedKeep {
		st.Asked = st.Asked[len(st.Asked)-askedKeep:]
	}
}

func statePath(dir string) string { return filepath.Join(dir, "state.json") }

// LoadState reads the record; none yet is an empty one.
func LoadState(dir string) (RunState, error) {
	var st RunState

	raw, err := os.ReadFile(statePath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}

	if err != nil {
		return st, fmt.Errorf("lessons state: %w", err)
	}

	if err := json.Unmarshal(raw, &st); err != nil {
		return st, fmt.Errorf("lessons state %s: %w", statePath(dir), err)
	}

	return st, nil
}

// SaveState writes the record whole.
func SaveState(dir string, st RunState) error {
	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("lessons state: %w", err)
	}

	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("lessons state: %w", err)
	}

	if err := fsx.WriteFile(statePath(dir), append(raw, '\n'), 0o600); err != nil {
		return fmt.Errorf("lessons state: %w", err)
	}

	return nil
}
