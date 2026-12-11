package move

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/transcript"
	"github.com/iamnikolie/zmina/internal/txt"
)

// A hop is a roaming role (roam: true) going from the node that holds it to another node of its place, with its tasks and its
// conversation. It is a move without the placement edit: the place does not change, only the holder. Its journal is a move's
// (moves/<role>.json, Hop set), so every refusal an open move makes holds while it is open; the node the role leaves drives it
// itself, at the role's next idle moment, from a request kept at moves/<role>.hop.json.

// Hop is what a journal of a hop keeps beside a move's.
type Hop struct {
	// Session is the role's conversation when it was put down ("" when it had none: the target starts it fresh), Dir the directory it
	// ran in (where Claude keeps that conversation), Transfer the id it travels under (one for every try of the same hop).
	Session  string `json:"session,omitempty"`
	Dir      string `json:"dir,omitempty"`
	Transfer string `json:"transfer,omitempty"`
	// Epoch is the epoch of this node's holder record when the hop began: the target takes the role only from a holder at least as late.
	Epoch int64 `json:"epoch"`
	// Placed is that the target placed the conversation. TakeSent is that a take was sent: its answer may have been lost, so from here
	// the hop is called off only once the target says no take of it ran or runs (cancel).
	Placed   bool `json:"placed,omitempty"`
	TakeSent bool `json:"take_sent,omitempty"`
	// Waits is since when the hop waits for its target to call in: a node with no address (a laptop that reaches this node by ssh on
	// its own sync rounds) is reached only then (mesh/callback.go). Zero for a target this node reaches by itself; set when the hop
	// first finds it cannot, and again at each call-in, so it is the time since the target was last heard.
	Waits time.Time `json:"waits,omitzero"`
}

// Waiting says what an open hop waits for, "" when it does not wait for its target to call in. Once the take was sent, it waits for the
// target's word on it, with no time limit.
func (j Journal) Waiting(now time.Time) string {
	switch {
	case j.Hop == nil || j.Hop.Waits.IsZero():
		return ""
	case j.Hop.TakeSent:
		return fmt.Sprintf("waits for %s to call in and say whether it took the role (last heard %s ago; no time limit)", j.To,
			txt.Age(now.Sub(j.Hop.Waits)))
	}

	return fmt.Sprintf("waits for %s to call in (for %s)", j.To, txt.Age(now.Sub(j.Hop.Waits)))
}

// BundleHop is what a bundle of a hop carries beside a move's: the conversation the target resumes the role on (placed by the
// transcript before the take), the transfer it came in, and the source's holder epoch.
type BundleHop struct {
	Session  string `json:"session,omitempty"`
	Transfer string `json:"transfer,omitempty"`
	Epoch    int64  `json:"epoch"`
}

func (h BundleHop) validate() error {
	switch {
	case (h.Session == "") != (h.Transfer == ""):
		return errors.New("bundle hop: a conversation comes with its transfer, and none without one")
	case h.Session != "" && !transcript.PlainSession(h.Session):
		return fmt.Errorf("bundle hop conversation %q", h.Session)
	case h.Transfer != "" && !transcript.PlainTransfer(h.Transfer):
		return fmt.Errorf("bundle hop transfer %q", h.Transfer)
	case h.Epoch < 0:
		return fmt.Errorf("bundle hop epoch %d", h.Epoch)
	}

	return nil
}

// HopAsk is a hop asked for and not begun yet: the role, or the owner's hand, asked that the role go to To; the ticker of the node
// that holds the role begins it at the role's next idle moment. ID is the hop's id from the ask on (a move id, mv-...).
type HopAsk struct {
	ID   string    `json:"id"`
	Role string    `json:"role"`
	To   string    `json:"to"`
	By   string    `json:"by,omitempty"`
	At   time.Time `json:"at"`
}

// OpenHopAsk reads the role's hop request, false when there is none. One that does not read is an error.
func OpenHopAsk(l crew.Layout, role string) (HopAsk, bool, error) {
	var h HopAsk

	raw, err := os.ReadFile(l.HopAsk(role))
	if errors.Is(err, os.ErrNotExist) {
		return h, false, nil
	}

	if err != nil {
		return h, false, err
	}

	if err := json.Unmarshal(raw, &h); err != nil {
		return h, false, fmt.Errorf("the hop request of %s does not read: %w", role, err)
	}

	if !ValidID(h.ID) || h.Role != role || !ValidNode(h.To) {
		return h, false, fmt.Errorf("the hop request of %s names no hop (id %q, to %q)", role, h.ID, h.To)
	}

	return h, true, nil
}

// SaveHopAsk keeps the hop request. The caller holds the state lock and looked for an open one under it.
func SaveHopAsk(l crew.Layout, h HopAsk) error {
	if err := fsx.MkdirAll(l.Moves(), 0o700); err != nil {
		return err
	}

	raw, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return err
	}

	return fsx.WriteFile(l.HopAsk(h.Role), append(raw, '\n'), 0o600)
}

// CloseHopAsk takes the request away: the hop is over, or was never begun.
func CloseHopAsk(l crew.Layout, role string) error {
	if err := os.Remove(l.HopAsk(role)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	return nil
}

// IsHop reports whether the journal is a hop's.
func (j Journal) IsHop() bool { return j.Hop != nil }
