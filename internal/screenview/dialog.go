// Package screenview reads role screens using per-crew rules and records the choices made in dialogs.
package screenview

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/shift"
)

// SpendMarks spends every plugin's one-shot marks of the wait a press has just gone into.
func SpendMarks(s *shift.Shift, role string, d *shift.Dialog, since time.Time) {
	now := s.Now()

	for _, pl := range s.Crew.Plugins {
		armed := plugin.Armed{Path: s.Crew.Layout().PluginArmed(pl.Name), Lock: s.Crew.Layout().PluginArmedLock(pl.Name)}
		_ = armed.Spend(plugin.DialogID(role, d.ID), since, now)
	}
}

// NoteChosen keeps what was chosen of a dialog under its own id (role:fingerprint) and, for a plugin's press, under the id that plugin
// was told as well (role:fingerprint:nonce): another plugin told of the same question looks up its own id and then the dialog's,
// and says it was chosen, and by whom. It is for the plugins' run to say how a dialog that left the screen ended; a choice
// made in a terminal says the owner is at the machine too.
func NoteChosen(s *shift.Shift, role, id, by string, n int, label string) {
	NoteDecision(s, id, by, n, shift.QuoteN(label, plugin.OptionMax))
}

// NoteDecision is NoteChosen for any decision of a dialog: n is the choice made, 0 for words (the owner's answer to the question a
// role's turn ended on), and text what was chosen or said, already cleaned and cut.
func NoteDecision(s *shift.Shift, id, by string, n int, text string) {
	if len(s.Crew.Plugins) == 0 {
		return
	}

	now := s.Now()
	_ = plugin.UpdateOwner(s.Crew.Layout().PluginOwner(), now, func(o *plugin.Owner) {
		if o.Chosen == nil {
			o.Chosen = map[string]plugin.Chosen{}
		}

		c := plugin.Chosen{By: by, N: n, Text: text, At: now}
		o.Chosen[id] = c
		o.Chosen[DialogOfEvent(id)] = c

		if by == "owner" {
			o.Active = now
		}
	})
}

// DialogOfEvent is the dialog's own id (role:fingerprint) of the id an event carries (role:fingerprint:nonce); the one given when
// it has no nonce.
func DialogOfEvent(id string) string {
	parts := strings.SplitN(id, ":", 3)
	if len(parts) < 3 {
		return id
	}

	return parts[0] + ":" + parts[1]
}

// ChooseDialog answers the question on a role's screen with one of its numbered choices, "<n>:<dialog id>": the id is
// the fingerprint of the whole question the owner read, so a question that changed — even one with the same choices —
// is never answered blind. Only while the session itself says it waits on a dialog. It moves the dialog's cursor there
// and takes it, as the owner would with the arrows and Enter.
func ChooseDialog(s *shift.Shift, role, pick string) error {
	ns, id, ok := strings.Cut(pick, ":")
	n, err := strconv.Atoi(ns)
	if !ok || err != nil || n < 1 || n > 9 {
		return errors.New("choose:<n>:<label>")
	}
	d, since, err := PressChoice(s, role, n, id, true, nil)
	if err != nil {
		return err
	}
	// A press has gone into this wait: no card of it presses again while the question is still on the screen.
	SpendMarks(s, role, d, since)
	label := ""
	for _, o := range d.Options {
		if o.N == n {
			label = o.Label
		}
	}
	// The cockpit's button is the owner's own choice: a plugin that was told of this question hears it was chosen, and by him.
	NoteChosen(s, role, plugin.DialogID(role, d.ID), "owner", n, label)
	return nil
}
