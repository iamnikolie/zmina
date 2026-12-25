package board

import (
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
)

// itemIDsMax is how many ids one request resolves.
const itemIDsMax = 200

var itemIDRe = regexp.MustCompile(`^(?:[TLASR]|LS)-[0-9]{1,7}$`)

// PlainID is an id of the families with no chain (see plainCard).
func PlainID(id string) bool {
	return strings.HasPrefix(id, "S-") || strings.HasPrefix(id, "R-") || strings.HasPrefix(id, "LS-")
}

// ItemStep is one item of a chain as the card shows it.
type ItemStep struct {
	ID   string `json:"id"`
	Kind string `json:"kind"` // task | later
	// Title is a task's headline (its title, else the start of what was asked) or a parked item's text.
	Title   string `json:"title"`
	State   string `json:"state"`
	Role    string `json:"role,omitempty"`
	On      string `json:"on,omitempty"`
	Project string `json:"project,omitempty"`
	// Note is a task's latest milestone, or a parked item's note; Result the summary of a task's result.
	Note    string    `json:"note,omitempty"`
	Result  string    `json:"result,omitempty"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
}

// ItemAsk is an ask as the card shows it.
type ItemAsk struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // decision | check | decided
	Title   string `json:"title"`
	Text    string `json:"text"`
	Rec     string `json:"rec,omitempty"`
	Reason  string `json:"reason,omitempty"`
	Instead string `json:"instead,omitempty"`
	// Checked is what a role that did not ask found of its facts (todo checked).
	Checked *asks.Checked `json:"checked,omitempty"`
	Role    string        `json:"role,omitempty"`
	Task    string        `json:"task,omitempty"`
	Project string        `json:"project,omitempty"`
	Open    bool          `json:"open"`
	Created time.Time     `json:"created"`
	// State is how the ask ended (open, done, yes, answered, parked, ignored); ClosedBy who closed it, empty when zmina
	// did.
	State    string `json:"state"`
	ClosedBy string `json:"closed_by,omitempty"`
	// Entered: added from a session of another crew (asks.Ask.Entered).
	Entered string `json:"entered,omitempty"`
	// To: the role the ask is addressed to, absent when it is the owner's (asks.Ask.To).
	To string `json:"to,omitempty"`
	// Rule is a typed ask's verdict in words (ruleWords), once it may be shown: absent while a shadow ask waits on its answer.
	Rule string `json:"rule,omitempty"`
}

// Decided reports whether the ask is a decided one.
func (q ItemAsk) Decided() bool { return q.Kind == string(asks.Decided) }

// ItemDecision is the one answer the card offers, only while the item waits on the owner: the page sends it as its
// todo answer would (POST /api/todo).
type ItemDecision struct {
	// ID is the todo item answered: the ask, or a task waiting on the owner without one.
	ID     string `json:"id"`
	Action string `json:"action"` // yes | done | answer
	// Text is what an answer says; Word what the button says (the recommendation, Mark checked, Yes).
	Text string `json:"text,omitempty"`
	Word string `json:"word"`
}

// AskDecision is an open ask's one answer: its recommendation, a check's (and a decided item's) Mark checked, else Yes. A crew
// push ask has none: its yes is bound to the diff a plugin showed, and a Yes here would close it with nothing pushed.
func AskDecision(a asks.Ask) *ItemDecision {
	switch {
	case a.Action != nil:
		return nil
	case a.Kind == asks.Check || a.Kind == asks.Decided:
		return &ItemDecision{ID: a.ID, Action: "done", Word: "Mark checked"}
	case a.Rec != "":
		return &ItemDecision{ID: a.ID, Action: "yes", Word: a.Rec}
	}

	return &ItemDecision{ID: a.ID, Action: "answer", Text: "Yes", Word: "Yes"}
}

// ItemIDs reads a request's comma-separated ids: each one T-n, L-n, A-n, S-n, R-n or LS-n, at most itemIDsMax, no
// repeats.
func ItemIDs(list string) ([]string, error) {
	var ids []string

	seen := map[string]bool{}

	for f := range strings.SplitSeq(list, ",") {
		id := strings.ToUpper(strings.TrimSpace(f))
		if id == "" || seen[id] {
			continue
		}

		if !itemIDRe.MatchString(id) {
			return nil, errors.New("ids: T-n, L-n, A-n, S-n, R-n or LS-n, comma-separated")
		}

		seen[id] = true
		ids = append(ids, id)
	}

	if len(ids) == 0 || len(ids) > itemIDsMax {
		return nil, errors.New("ids: 1 to 200")
	}

	return ids, nil
}
