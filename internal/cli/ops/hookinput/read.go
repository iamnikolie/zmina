// Package hookinput reads runtime events from stdin and checks the caller's role.
package hookinput

import (
	"encoding/json"
	"io"
	"os"

	"github.com/iamnikolie/zmina/internal/cli"
)

// Input is the part of the JSON Claude Code gives a hook on stdin that zmina reads.
type Input struct {
	Source    string `json:"source"`
	SessionID string `json:"session_id"`
	// LastMessage is a Stop hook's last reply of the turn, a string (anything else is no reply: see lastReply).
	LastMessage json.RawMessage `json:"last_assistant_message"`
}

// Decode reads a hook's input: empty when run by hand (a terminal on stdin) or when it is not JSON. The whole
// object is read, however long: a Stop hook's carries the turn's last reply (last_assistant_message).
func Decode(in io.Reader) Input {
	if !cli.Piped(in) {
		return Input{}
	}

	var hook Input

	_ = json.NewDecoder(in).Decode(&hook)

	return hook
}

// MaxBytes is how much of a hook's input these hooks read: the question of an AskUserQuestion is a few kilobytes,
// and a longer input (a Write's whole file in a PermissionRequest) is not one.
const MaxBytes = 1 << 20

// ReadBounded reads a hook's whole input, up to MaxBytes, and drains what is left so Claude Code never writes
// into a closed pipe. Nothing when run by hand (a terminal on stdin).
func ReadBounded(in io.Reader) []byte {
	if !cli.Piped(in) {
		return nil
	}

	raw, _ := io.ReadAll(io.LimitReader(in, MaxBytes))
	_, _ = io.Copy(io.Discard, in)

	return raw
}

// OwnsRole reports whether a hook that names a role runs for it: Claude Code runs a role's hooks in the role's own environment
// (ZMINA_ROLE), so a hook whose --role is another's, or whose environment is another role's, is a command typed by hand or by
// another role and records, and removes, nothing for the role it names. No ZMINA_ROLE is a hand.
func OwnsRole(role string) bool {
	env := os.Getenv("ZMINA_ROLE")

	return env == "" || env == role
}
