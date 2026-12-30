package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/task"
)

// The events of a source (crew.PluginSource), a plugin that brings work in: Pull asks it for work and is the one event whose
// stdout is read, Work says what became of an item, SourceResult hands over the result of its task.
const (
	Pull         = "pull"
	Work         = "work"
	SourceResult = "result"
)

// The states of an item's task as a source is told them (WorkEvent.State).
const (
	WorkTaken   = "taken"
	WorkAsked   = "asked"
	WorkRefused = "refused"
	WorkStarted = "started"
	WorkWaiting = "waiting"
	WorkReview  = "review"
	WorkDone    = "done"
	WorkDropped = "dropped"
	WorkParked  = "parked"
)

// Why an item was refused (WorkEvent.Reason): words of zmina's own, never of the item.
const (
	RefusedRole    = "role"
	RefusedRepo    = "repo"
	RefusedFull    = "full"
	RefusedInvalid = "invalid"
	RefusedOwner   = "owner"
)

// RefusedCancelled marks an item the source took back before the owner answered (SourceEntry.Refused): it is told as dropped.
const RefusedCancelled = "cancelled"

// What a pull may say of an item the crew holds (Change.Change).
const (
	ChangeEdited    = "edited"
	ChangeMessage   = "message"
	ChangeCancelled = "cancelled"
	ChangeLost      = "lost"
)

// The bounds of what a pull may print. An item over one is refused, never cut: a task cut short is another task.
const (
	PullMax         = 1 << 20
	ItemIDMax       = 200
	ItemWordMax     = 100
	ItemTextMax     = 20000
	ItemURLMax      = 2000
	ItemCriteriaMax = 20
	pullItemsMax    = 200
)

// Held is an item the crew holds: its id at the source, the revision the crew has, and its task here, none while it waits for
// the owner's yes.
type Held struct {
	ID   string `json:"id"`
	Rev  string `json:"rev,omitempty"`
	Task string `json:"task,omitempty"`
	// Messages is the last HeldMessages messages of it the crew has taken: one that is not here is offered again.
	Messages []string `json:"messages,omitempty"`
}

// HeldMessages is how many message ids a held item names.
const HeldMessages = 50

// PullEvent asks a source for work: Roles are the seats an item may name, Free how many items more the crew takes now (nil: no limit),
// Held those it has, which renews its claim on them.
type PullEvent struct {
	V     int      `json:"v"`
	Event string   `json:"event"`
	Test  bool     `json:"test,omitempty"`
	ID    string   `json:"id"`
	Roles []string `json:"roles"`
	Free  *int     `json:"free,omitempty"`
	Held  []Held   `json:"held"`
}

// WorkEvent tells a source what became of an item. Seq grows by one with each report of the item, so that a repeat is known.
type WorkEvent struct {
	V     int    `json:"v"`
	Event string `json:"event"`
	Test  bool   `json:"test,omitempty"`
	ID    string `json:"id"`
	Seq   int    `json:"seq"`
	Task  string `json:"task,omitempty"`
	State string `json:"state"`
	Role  string `json:"role,omitempty"`
	At    string `json:"at"`
	// On is who a waiting task waits on: owner, other or pace.
	On string `json:"on,omitempty"`
	// Reason is why an item was refused.
	Reason string `json:"reason,omitempty"`
}

// ResultEvent hands a source the result of an item's task: the sections of the role's own handoff shape, or the note alone of a
// task closed without one.
type ResultEvent struct {
	V        int               `json:"v"`
	Event    string            `json:"event"`
	Test     bool              `json:"test,omitempty"`
	ID       string            `json:"id"`
	Seq      int               `json:"seq"`
	Task     string            `json:"task"`
	Revision string            `json:"revision,omitempty"`
	Sections map[string]string `json:"sections,omitempty"`
	Note     string            `json:"note,omitempty"`
	URL      string            `json:"url,omitempty"`
	Refs     []string          `json:"refs,omitempty"`
	At       string            `json:"at"`
}

// SourceItem is a piece of work as a source gives it: an order, which says itself how it runs. What it leaves out the crew's routes and
// defaults say. Only ID and Title are needed.
type SourceItem struct {
	ID       string   `json:"id"`
	Rev      string   `json:"rev"`
	Kind     string   `json:"kind"`
	Project  string   `json:"project"`
	Title    string   `json:"title"`
	Text     string   `json:"text"`
	URL      string   `json:"url"`
	By       string   `json:"by"`
	Criteria []string `json:"criteria"`
	Due      string   `json:"due"`
	// These are task new's.
	Role     string  `json:"role"`
	Repo     string  `json:"repo"`
	Worktree bool    `json:"worktree"`
	Check    string  `json:"check"`
	Class    string  `json:"class"`
	Budget   float64 `json:"budget"`

	// Ignored are the keys the item carried that are no part of one: read by nothing, and logged.
	Ignored []string `json:"-"`
	// Problem is why the item cannot be taken, empty when it can.
	Problem string `json:"-"`
}

// Change is what a source says of an item the crew holds.
type Change struct {
	ID        string `json:"id"`
	Change    string `json:"change"`
	Rev       string `json:"rev"`
	MessageID string `json:"message_id"`
	By        string `json:"by"`
	Title     string `json:"title"`
	Text      string `json:"text"`

	// Problem is why the change cannot be taken, empty when it can.
	Problem string `json:"-"`
}

// PullReply is what a pull printed, read: the items in their order, each id once, and the changes.
type PullReply struct {
	Items   []SourceItem
	Changes []Change
}

// itemKeys are the keys of an item.
var itemKeys = []string{"id", "rev", "kind", "project", "title", "text", "url", "by", "criteria", "due",
	"role", "repo", "worktree", "check", "class", "budget"}

// ParsePull reads what a pull printed: one JSON object with items and changes, or nothing at all, which is no news. An error is
// a reply of which nothing is taken. An item or a change that cannot be taken is returned with its Problem, and one whose id
// does not read is an error, since nobody could be told of it.
func ParsePull(out string) (PullReply, error) {
	var (
		r   PullReply
		raw struct {
			Items   []json.RawMessage `json:"items"`
			Changes []Change          `json:"changes"`
		}
	)

	if strings.TrimSpace(out) == "" {
		return r, nil
	}

	if !utf8.ValidString(out) {
		return r, errors.New("the reply is not UTF-8")
	}

	dec := json.NewDecoder(strings.NewReader(out))
	if err := dec.Decode(&raw); err != nil {
		return r, fmt.Errorf("the reply is not one JSON object: %w", err)
	}

	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return r, errors.New("the reply has something after its JSON object")
	}

	if n := len(raw.Items) + len(raw.Changes); n > pullItemsMax {
		return r, fmt.Errorf("the reply has %d items and changes, at most %d are read", n, pullItemsMax)
	}

	seen := map[string]bool{}

	for i, line := range raw.Items {
		it, err := parseItem(line)
		if err != nil {
			return PullReply{}, fmt.Errorf("items[%d]: %w", i, err)
		}

		if !seen[it.ID] {
			seen[it.ID] = true
			r.Items = append(r.Items, it)
		}
	}

	for i, ch := range raw.Changes {
		if err := checkItemID(ch.ID); err != nil {
			return PullReply{}, fmt.Errorf("changes[%d]: %w", i, err)
		}

		ch.Problem = ch.problem()
		r.Changes = append(r.Changes, ch)
	}

	return r, nil
}

// parseItem reads one item. A field of a wrong type is the item's problem as long as its id reads.
func parseItem(line json.RawMessage) (SourceItem, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(line, &keys); err != nil || keys == nil {
		return SourceItem{}, errors.New("not a JSON object")
	}

	var id string
	if err := json.Unmarshal(keys["id"], &id); err != nil {
		return SourceItem{}, errors.New("no id")
	}

	if err := checkItemID(id); err != nil {
		return SourceItem{}, err
	}

	// Only the keys spelled as they are documented are read: encoding/json would take "Kind" for kind.
	known := map[string]json.RawMessage{}

	var ignored []string

	for k, v := range keys {
		if slices.Contains(itemKeys, k) {
			known[k] = v
		} else {
			ignored = append(ignored, k)
		}
	}

	slices.Sort(ignored)

	exact, err := json.Marshal(known)
	if err != nil {
		return SourceItem{}, err
	}

	var it SourceItem
	if err := json.Unmarshal(exact, &it); err != nil {
		return SourceItem{ID: id, Ignored: ignored, Problem: "a field of a wrong type"}, nil
	}

	it.Ignored = ignored
	it.Problem = it.problem()

	return it, nil
}

// checkItemID checks an id of a source: one word, printable, not too long. It is a key here and goes back as it came.
func checkItemID(id string) error {
	switch {
	case id == "":
		return errors.New("no id")
	case utf8.RuneCountInString(id) > ItemIDMax:
		return fmt.Errorf("the id is over %d characters", ItemIDMax)
	case strings.ContainsFunc(id, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }):
		return errors.New("the id is not one printable word")
	}

	return nil
}

// problem is why the item cannot be taken, empty when it can.
func (it SourceItem) problem() string {
	for _, f := range []struct {
		name, text string
		most       int
	}{
		{"rev", it.Rev, ItemWordMax}, {"kind", it.Kind, ItemWordMax}, {"project", it.Project, ItemWordMax}, {"by", it.By, ItemWordMax},
		{"due", it.Due, ItemWordMax}, {"title", it.Title, TitleMax}, {"text", it.Text, ItemTextMax}, {"url", it.URL, ItemURLMax},
		{"role", it.Role, ItemWordMax}, {"repo", it.Repo, ItemURLMax},
	} {
		if utf8.RuneCountInString(f.text) > f.most {
			return fmt.Sprintf("%s is over %d characters", f.name, f.most)
		}
	}

	switch {
	case strings.TrimSpace(it.Title) == "":
		return "no title"
	case it.URL != "" && !webURL(it.URL):
		return "url is no http(s) link"
	case len(it.Criteria) > ItemCriteriaMax:
		return fmt.Sprintf("over %d criteria", ItemCriteriaMax)
	case it.Worktree && it.Repo == "":
		return "worktree needs a repo"
	case it.Check != "" && !it.Worktree:
		return "check needs a repo and worktree: true, where it runs"
	case it.Budget < 0:
		return "budget is below 0"
	}

	if _, err := task.CleanCriteria(it.Criteria); err != nil {
		return err.Error()
	}

	if it.Class != "" {
		if _, err := task.ParseClass(it.Class); err != nil {
			return err.Error()
		}
	}

	if it.Check != "" {
		if err := (donecheck.Spec{Run: it.Check}).Validate(); err != nil {
			return err.Error()
		}
	}

	total := utf8.RuneCountInString(it.Text)
	for _, c := range it.Criteria {
		total += utf8.RuneCountInString(c)
	}

	if total > ItemTextMax {
		return fmt.Sprintf("text and criteria are over %d characters", ItemTextMax)
	}

	return ""
}

// problem is why the change cannot be taken, empty when it can.
func (c Change) problem() string {
	for _, f := range []struct {
		name, text string
		most       int
	}{
		{"rev", c.Rev, ItemWordMax}, {"message_id", c.MessageID, ItemIDMax}, {"by", c.By, ItemWordMax}, {"title", c.Title, TitleMax},
		{"text", c.Text, ItemTextMax},
	} {
		if utf8.RuneCountInString(f.text) > f.most {
			return fmt.Sprintf("%s is over %d characters", f.name, f.most)
		}
	}

	switch c.Change {
	case ChangeEdited:
		if c.Rev == "" {
			return "edited needs rev"
		}
	case ChangeMessage:
		if c.MessageID == "" || strings.TrimSpace(c.Text) == "" {
			return "message needs message_id and text"
		}
	case ChangeCancelled, ChangeLost:
	default:
		return "change is one of edited, message, cancelled, lost"
	}

	return ""
}

// webURL reports whether a link is an http or https one with a host, and one line.
func webURL(s string) bool {
	u, err := url.Parse(s)

	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// PullID names one asking of a source.
func PullID(now time.Time) string { return Pull + ":" + stamp(now) }

// JSONLine is an event as it goes on a plugin's stdin: one JSON object on one line, newline last.
func JSONLine(ev any) []byte {
	var b bytes.Buffer

	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)

	// An event holds only strings, numbers, booleans and lists and maps of them: it always marshals.
	_ = enc.Encode(ev)

	return b.Bytes()
}

// SampleSource is the line of an event of a source made up for `zmina plugin test`, marked test: a pull that holds nothing and has
// room for all the source may have open, a work or a result of an item no source has. ok is false for another event.
func SampleSource(kind string, src *crew.PluginSource, roles []string, now time.Time) (line []byte, ok bool) {
	const item, id = "zmina-test-0", "T-0"

	switch kind {
	case Pull:
		return JSONLine(PullEvent{V: Version, Event: Pull, Test: true, ID: PullID(now), Roles: roles, Free: src.MaxOpen, Held: []Held{}}), true
	case Work:
		return JSONLine(WorkEvent{V: Version, Event: Work, Test: true, ID: item, Seq: 1, Task: id, State: WorkStarted, Role: "dev",
			At: stamp(now)}), true
	case SourceResult:
		return JSONLine(ResultEvent{V: Version, Event: SourceResult, Test: true, ID: item, Seq: 2, Task: id, Revision: strings.Repeat("0", 64),
			Sections: map[string]string{"summary": "zmina plugin test sent it."}, At: stamp(now)}), true
	}

	return nil, false
}
