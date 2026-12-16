package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// PrintUnacked prints the lines delivered and not acked, one row each: id, role, since when, the text in one clipped line
// (full: whole, as it was given).
func (a *App) PrintUnacked(list []shift.Ack, indent string, full bool) {
	for _, p := range list {
		when := "queued"
		if !p.First.IsZero() {
			when = "since " + p.First.Local().Format("Mon 15:04")
			if p.Renotes > 0 {
				when += fmt.Sprintf(", %d %s scheduled", p.Renotes, txt.Plural(p.Renotes, "repeat", "repeats"))
			}
			if p.Capped() {
				when += " (repeat limit reached)"
			}
		}

		text := p.Text
		if !full {
			text = txt.Clip(OneLine(text), 120)
		}

		fmt.Fprintf(a.Out, "%s%s  %s  %s  %s\n", indent, p.ID, p.Role, when, text)
	}
}

// HookInput is the part of the JSON Claude Code gives a hook on stdin that zmina reads.
type HookInput struct {
	Source    string `json:"source"`
	SessionID string `json:"session_id"`
	// LastMessage is a Stop hook's last reply of the turn, a string (anything else is no reply: see LastReply).
	LastMessage json.RawMessage `json:"last_assistant_message"`
}

// LastReply is the turn's last reply of a Stop hook's input; empty when it has none or it is not a string.
func (h HookInput) LastReply() string {
	var s string
	if json.Unmarshal(h.LastMessage, &s) != nil {
		return ""
	}

	return s
}

// ReadHook reads a hook's input: empty when run by hand (a terminal on stdin) or when it is not JSON. The whole
// object is read, however long: a Stop hook's carries the turn's last reply (last_assistant_message).
func ReadHook(in io.Reader) HookInput {
	if !Piped(in) {
		return HookInput{}
	}

	var hook HookInput

	_ = json.NewDecoder(in).Decode(&hook)

	return hook
}

// HookInputMax is how much of a hook's input these hooks read: the question of an AskUserQuestion is a few kilobytes,
// and a longer input (a Write's whole file in a PermissionRequest) is not one.
const HookInputMax = 1 << 20

// ReadHookInput reads a hook's whole input, up to hookInputMax, and drains what is left so Claude Code never writes
// into a closed pipe. Nothing when run by hand (a terminal on stdin).
func ReadHookInput(in io.Reader) []byte {
	if !Piped(in) {
		return nil
	}

	raw, _ := io.ReadAll(io.LimitReader(in, HookInputMax))
	_, _ = io.Copy(io.Discard, in)

	return raw
}

// OwnHook reports whether a hook that names a role runs for it: Claude Code runs a role's hooks in the role's own environment
// (ZMINA_ROLE), so a hook whose --role is another's, or whose environment is another role's, is a command typed by hand or by
// another role and records, and removes, nothing for the role it names. No ZMINA_ROLE is a hand.
func OwnHook(role string) bool {
	env := os.Getenv("ZMINA_ROLE")

	return env == "" || env == role
}

// WhenHelp is what every --until and <when> takes.
const WhenHelp = "morning (the next working day's start), today, tomorrow, a weekday (thu), a date (2026-11-08), " +
	"any of them followed by 09:00, 09:00 alone, or +90m / +3h / +2d; on the crew's timezone, a day at its day_start"
