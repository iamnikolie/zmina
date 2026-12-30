package running

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/delivery"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// What a source says later of an item the crew has. An edit and a message go into the task's text, where a restart finds them too,
// and the seat is told to read it; a cancelled item and a lost claim drop the task. They are orders as the item is.

// sourceAddsMax is how many messages of one item are written into its task: past it a message is named and left at the source.
const sourceAddsMax = 100

// sourceChange takes one change, and returns the line that says so, empty when there is nothing new.
func (a *area) sourceChange(name string, st *plugin.SourceState, ch plugin.Change, now time.Time, caller string) (string, error) {
	var (
		line  string
		taken error
	)

	// As in sourceTake: what is on the ledger is not taken back with the state.
	err := a.WithState(func(s *shift.Shift) error {
		line, taken = a.sourceApply(s, name, st, ch, now, caller)

		return nil
	})

	return line, errors.Join(taken, err)
}

// sourceApply is sourceChange under the state lock.
func (a *area) sourceApply(s *shift.Shift, name string, st *plugin.SourceState, ch plugin.Change, now time.Time, caller string) (string, error) {
	if !s.State.Stopped.IsZero() || s.Crew.IsRetired() {
		return "", errShiftStopped
	}

	mine, err := sourceLedger(s.Crew, name, st)
	if err != nil {
		return "", err
	}

	if e := st.Items[ch.ID]; e != nil && e.Task == "" && e.Ask != "" && e.Item != nil && ch.Problem == "" {
		return a.sourceChangeAsked(s, name, st, ch, now, caller)
	}

	i := slices.IndexFunc(mine, func(t task.Task) bool { return t.Source.ID == ch.ID && t.State.Active() })
	if i < 0 {
		return "", nil // nothing of it is held: the source sees that in held, and in what it is told
	}

	t, e, id := mine[i], st.Items[ch.ID], shift.QuoteN(ch.ID, 80)

	if ch.Problem != "" {
		key := ch.Change + "|" + ch.Rev + "|" + ch.MessageID + "|" + ch.Problem
		if e.Ignored == key {
			return "", nil
		}

		e.Ignored = key
		sourceLog(s.Crew, caller, "source-refused", t.ID, name+" "+id+" change: "+ch.Problem)

		return id + " change refused: " + ch.Problem, nil
	}

	switch ch.Change {
	case plugin.ChangeCancelled, plugin.ChangeLost:
		return a.sourceDrop(s, name, e, t, ch, caller)
	case plugin.ChangeEdited:
		if ch.Rev == t.Source.Rev {
			return "", nil
		}
	case plugin.ChangeMessage:
		if slices.Contains(t.Source.Messages, ch.MessageID) {
			return "", nil
		}
	}

	src := *t.Source
	src.Messages = slices.Clone(src.Messages)

	text, title := "", ""

	if ch.Change == plugin.ChangeEdited {
		src.Rev = ch.Rev
		title = shift.QuoteN(ch.Title, plugin.TitleMax)
		text = "The task was edited at the source " + name + ". It says now:\n\n" + strings.TrimSpace(cleanText(cmp.Or(strings.TrimSpace(ch.Text), ch.Title)))
	} else {
		text = sourceMessage(name, ch)
		if len(src.Messages) >= sourceAddsMax {
			text = "A further message on the item is not copied here (over " + fmt.Sprint(sourceAddsMax) + "): read it at the source " + name + "."
		}

		src.Messages = append(src.Messages, ch.MessageID)
	}

	if strings.TrimSpace(ch.Title) == "" {
		title = ""
	}

	if t, err = a.Ledger(s).SourceAdd(t.ID, src, title, text); err != nil {
		return "", err
	}

	e.Rev, e.Messages = src.Rev, src.Messages
	detail := name + " " + id + " " + ch.Change
	sourceLog(s.Crew, caller, "source-change", t.ID, detail)

	return t.ID + ": " + detail, nil
}

// sourceDrop drops the task of an item that is called off or claimed by another crew. It is forced: uncommitted changes would
// refuse the close, and the worktree stays as it is until gc, which keeps one with work in it.
func (a *area) sourceDrop(s *shift.Shift, name string, e *plugin.SourceEntry, t task.Task, ch plugin.Change, caller string) (string, error) {
	why := "cancelled at the source " + name
	if ch.Change == plugin.ChangeLost {
		why = "the source " + name + " gave its item to another crew"
	}

	if by := strings.TrimSpace(ch.By); by != "" {
		why += " by " + shift.QuoteN(by, 80)
	}

	if text := strings.TrimSpace(ch.Text); text != "" {
		why += " (" + shift.QuoteN(text, 300) + ")"
	}

	dropped, err := a.Ledger(s).Set(t.ID, ledger.Change{State: task.Dropped, Note: why, By: ledger.SourceBy(name), Force: true})
	if err != nil {
		return "", err
	}

	e.Lost = ch.Change == plugin.ChangeLost

	delivery.AfterDrop(a.Err, s, t, dropped)
	sourceLog(s.Crew, caller, "source-change", t.ID, name+" "+shift.QuoteN(ch.ID, 80)+" "+ch.Change)

	return t.ID + " dropped: " + why, nil
}

// sourceSay tells the seats of the source's tasks of what was added to them. That a task has something unsaid is written with the
// addition and taken away after the line is queued and the state saved, so a crash between them says it twice, never not at all.
func (a *area) sourceSay(c *crew.Crew, name string) {
	tasks, _, err := cli.TaskStore(c).ScanFiles()
	if err != nil {
		return
	}

	for _, t := range tasks {
		if t.Source == nil || t.Source.Plugin != name || !t.Source.Unsaid || !t.State.Active() {
			continue
		}

		err := a.WithState(func(s *shift.Shift) error {
			// A seat that has accepted it reads the text again; any other gets it with the packet, which is made anew when the task changed.
			if d := t.Delivery; d != nil && !d.AcceptedAt.IsZero() {
				return s.QueueFrom(d.Role, "[zmina] "+t.ID+" has more from its source, an edit or a message, at the end of its text: read it with zmina task show "+
					t.ID+" before you go on.", shift.Facts{From: "zmina", Task: t.ID})
			}

			return nil
		})
		if err != nil {
			continue // a full queue, say: the next beat tries again
		}

		_ = a.WithState(func(s *shift.Shift) error { return a.Ledger(s).SourceSaid(t.ID) })
	}
}

// sourceMessage is a message on an item as its task carries it.
func sourceMessage(name string, ch plugin.Change) string {
	from := "A message"
	if by := strings.TrimSpace(ch.By); by != "" {
		from += " from " + shift.QuoteN(by, plugin.ItemWordMax)
	}

	return from + " through the source " + name + ":\n\n" + strings.TrimSpace(cleanText(ch.Text))
}
