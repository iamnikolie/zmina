package running

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/shift"
)

// The owner's yes to an item. While the crew does not bypass permissions (crew.Crew.Trusts) an item is no task yet: it is kept in the
// source's file as it came, with a question to the owner that shows all of it, and is filed as it was shown.

// sourceYes is the recommendation of the question, sourceNo the other answer.
const (
	sourceYes = "Take it"
	sourceNo  = "Refuse it"
)

// sourceReceipt binds a question to the very item it shows: a yes to one text is none to another.
func sourceReceipt(name string, it plugin.SourceItem) string {
	raw, _ := json.Marshal(it) // strings, numbers and lists of them

	return fmt.Sprintf("%s:%x", ledger.SourceBy(name), sha256.Sum256(raw))
}

// sourceTrusts reports whether an item starts at once here, or waits for the owner.
func sourceTrusts(s *shift.Shift) bool {
	ch, _ := s.Crew.Layout().ReadBypass() // one that does not read is off

	return s.Crew.Trusts(ch)
}

// sourceAskOwner puts an item to the owner. The question of a run that died before it kept its id is found by its receipt.
func (a *area) sourceAskOwner(s *shift.Shift, name string, st *plugin.SourceState, it plugin.SourceItem, now time.Time) (string, error) {
	store, key := cli.AskStore(s.Crew), sourceReceipt(name, it)

	var (
		q    asks.Ask
		err  error
		have = store.Pending()
	)

	if i := slices.IndexFunc(have, func(q asks.Ask) bool { return q.Open() && q.Receipt == key }); i >= 0 {
		q = have[i]
	} else if q, err = store.Add(asks.Ask{Kind: asks.Decision, Class: asks.Decide, Role: "zmina", By: ledger.SourceBy(name), Receipt: key,
		Project: it.Project, Title: "Take this work from " + name + "? " + shift.QuoteN(it.Title, plugin.TitleMax), Text: sourceAskText(name, it),
		Rec: sourceYes, Reason: "the source gave it to this crew", Options: []string{sourceYes, sourceNo}}, now); err != nil {
		return "", err
	}

	st.Asked(it, q.ID, now)

	return q.ID, nil
}

// sourceAskText is the item as the owner is asked about it: what would run for it first, its words whole.
func sourceAskText(name string, it plugin.SourceItem) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s brought %s. It becomes a task only if you take it.\n", name, shift.QuoteN(it.ID, 80))

	row := func(label, text string) {
		if strings.TrimSpace(text) != "" {
			fmt.Fprintf(&b, "%s: %s\n", label, shift.QuoteN(text, plugin.ItemURLMax))
		}
	}

	row("Check, run on this machine", it.Check)
	row("Role", it.Role)
	row("Repo", it.Repo)
	row("Ordered by", it.By)
	row("Link", it.URL)

	if it.Budget > 0 {
		row("Budget", fmt.Sprintf("$%g", it.Budget))
	}

	for _, c := range it.Criteria {
		row("Criterion", c)
	}

	b.WriteString("\n" + sourceText(it))

	return b.String()
}

// sourceAnswers takes the owner's answers to the items that wait for one, and, once the crew bypasses permissions, the items themselves.
func (a *area) sourceAnswers(name string, st *plugin.SourceState, now time.Time, caller string, say func(string, ...any)) (changed bool) {
	for _, id := range st.WithAsk() {
		var (
			line  string
			taken error
		)

		err := a.WithState(func(s *shift.Shift) error {
			line, taken = a.sourceAnswer(s, name, st, id, now, caller)

			return nil
		})
		if errors.Is(taken, errShiftStopped) {
			return changed
		}

		changed = true

		if err := errors.Join(taken, err); err != nil {
			line = fmt.Sprintf("%s not filed, tried again: %v", shift.QuoteN(id, 80), err)
		}

		if line != "" {
			say("%s", line)
		}
	}

	return changed
}

// sourceAnswer is sourceAnswers for one item, under the state lock.
func (a *area) sourceAnswer(s *shift.Shift, name string, st *plugin.SourceState, id string, now time.Time, caller string) (string, error) {
	if !s.State.Stopped.IsZero() || s.Crew.IsRetired() {
		return "", errShiftStopped
	}

	e, store := st.Items[id], cli.AskStore(s.Crew)

	// The task of a run that died before it kept it.
	if _, err := sourceLedger(s.Crew, name, st); err != nil {
		return "", err
	}

	q, err := store.Get(e.Ask)
	known := err == nil && e.Item != nil && q.Receipt == sourceReceipt(name, *e.Item)

	switch {
	case e.Task != "":
		return "", a.sourceWithdraw(s, e, "it is filed as "+e.Task, now)
	case e.Item == nil:
		e.Ask = ""

		return "", nil
	case sourceTrusts(s):
		line, err := a.sourceFile(s, name, st, *e.Item, now, caller)
		if err != nil {
			return "", err
		}

		return line, a.sourceWithdraw(s, e, "bypass is on: it was taken without a yes", now)
	case known && q.Open():
		return "", nil
	case known && ownersAnswer(q) && tookItem(q):
		return a.sourceStart(s, name, st, *e.Item, now, caller)
	case known && ownersAnswer(q):
		return a.sourceRefuse(s, name, st, *e.Item, plugin.RefusedOwner, now, caller), nil
	}

	// Gone, about another text, or answered by a role: the yes is the owner's alone.
	_, err = a.sourceAskOwner(s, name, st, *e.Item, now)

	return "", err
}

// ownersAnswer reports whether the owner himself closed the question, here or through a plugin: a role that records what he said does not
// start a stranger's command.
func ownersAnswer(q asks.Ask) bool {
	return q.ClosedBy == "owner" || strings.HasPrefix(q.ClosedBy, "plugin ") && !strings.Contains(q.ClosedBy, ", entered by ")
}

func tookItem(q asks.Ask) bool {
	return asks.Took(q.State) || q.State == asks.Answered && strings.EqualFold(strings.TrimSpace(q.Answer), sourceYes)
}

// sourceWithdraw takes an item's question off the owner's list.
func (a *area) sourceWithdraw(s *shift.Shift, e *plugin.SourceEntry, why string, now time.Time) error {
	if e.Ask == "" {
		return nil
	}

	store := cli.AskStore(s.Crew)
	if q, err := store.Get(e.Ask); err == nil && q.Open() {
		if _, err := store.Close(e.Ask, asks.Ignored, why, now); err != nil {
			return err
		}
	}

	e.Ask = ""

	return nil
}

// sourceChangeAsked takes a change of an item that waits for the owner: what he is asked about is always the item as it is now.
func (a *area) sourceChangeAsked(s *shift.Shift, name string, st *plugin.SourceState, ch plugin.Change, now time.Time, caller string) (string, error) {
	e, id := st.Items[ch.ID], shift.QuoteN(ch.ID, 80)
	it := *e.Item

	switch ch.Change {
	case plugin.ChangeCancelled, plugin.ChangeLost:
		if err := a.sourceWithdraw(s, e, "the source took it back", now); err != nil {
			return "", err
		}

		st.Refuse(ch.ID, it.Rev, plugin.RefusedCancelled, now)
		e.Lost = ch.Change == plugin.ChangeLost
	case plugin.ChangeEdited:
		if ch.Rev == it.Rev {
			return "", nil
		}

		it.Rev, it.Text = ch.Rev, ch.Text
		if strings.TrimSpace(ch.Title) != "" {
			it.Title = ch.Title
		}
	case plugin.ChangeMessage:
		if slices.Contains(e.Messages, ch.MessageID) {
			return "", nil
		}

		it.Text = strings.TrimSpace(it.Text + "\n\n" + sourceMessage(name, ch))
	}

	if ch.Change == plugin.ChangeEdited || ch.Change == plugin.ChangeMessage {
		if err := a.sourceWithdraw(s, e, "the item changed at the source: asked again", now); err != nil {
			return "", err
		}

		if _, err := a.sourceAskOwner(s, name, st, it, now); err != nil {
			return "", err
		}

		if ch.Change == plugin.ChangeMessage {
			e.Messages = append(e.Messages, ch.MessageID)
		}
	}

	sourceLog(s.Crew, caller, "source-change", "", name+" "+id+" "+ch.Change)

	return id + ": " + ch.Change, nil
}
