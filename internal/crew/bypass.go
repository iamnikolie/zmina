package crew

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// Whether the roles run without permission prompts: one word for the whole crew (bypass: in the crew file, or under a node), and
// one the owner sets on this machine (zmina bypass on|off), which the crew file cannot carry to another.

// How a role starts (Crew.BypassOf).
const (
	// BypassOn: zmina starts it without permission prompts.
	BypassOn = "on"
	// BypassOff: zmina starts it with them, whatever its own args or keys ask for.
	BypassOff = "off"
	// BypassOwn: as the crew file writes the role, zmina adding nothing.
	BypassOwn = "own"
)

// BypassChoice is the owner's word on this machine (Layout.Bypass). Choice is on or off, or "" once it was cleared: At is kept then
// too, for the roles started before it to be started again.
type BypassChoice struct {
	Choice string    `json:"choice,omitempty"`
	By     string    `json:"by,omitempty"`
	At     time.Time `json:"at"`
}

// Bypass is the owner's choice for this machine (bypass.json): written by zmina bypass under the state lock.
func (l Layout) Bypass() string { return filepath.Join(l.Dir, "bypass.json") }

// ReadBypass is this machine's choice, the zero one when none was made. A file that does not read is off, with the error: a
// crew that was switched off never comes back on because a file broke.
func (l Layout) ReadBypass() (BypassChoice, error) {
	raw, err := os.ReadFile(l.Bypass())
	if errors.Is(err, os.ErrNotExist) {
		return BypassChoice{}, nil
	}

	var ch BypassChoice
	if err == nil {
		err = json.Unmarshal(raw, &ch)
	}

	if err == nil && !slices.Contains([]string{"", BypassOn, BypassOff}, ch.Choice) {
		err = fmt.Errorf("choice %q is neither on nor off", ch.Choice)
	}

	if err != nil {
		return BypassChoice{Choice: BypassOff}, fmt.Errorf("%s: %w (taken as off)", l.Bypass(), err)
	}

	return ch, nil
}

// WriteBypass keeps the choice, whole or not at all.
func (l Layout) WriteBypass(ch BypassChoice) error {
	raw, err := json.Marshal(ch)
	if err != nil {
		return err
	}

	return fsx.WriteFile(l.Bypass(), append(raw, '\n'), 0o600)
}

func (c *Crew) checkBypass() error {
	if c.BypassKey = strings.TrimSpace(c.BypassKey); !slices.Contains([]string{"", BypassOn, BypassOff}, c.BypassKey) {
		return fmt.Errorf("bypass: %q is neither on nor off", c.BypassKey)
	}

	return nil
}

// BypassOf is how a role starts under this machine's choice, and why. Off on this machine wins over everything; then the role's own
// mode, when it names one; then on on this machine; then the crew file (a node's key is over the crew's by the time it is loaded).
func (c *Crew) BypassOf(r *Role, ch BypassChoice) (mode, why string) {
	names, prompts := r.namesMode()

	switch {
	case r.IsPass():
		return BypassOwn, "runs no session of its own"
	case ch.Choice == BypassOff && prompts:
		return BypassOwn, "its own mode is not bypass"
	case ch.Choice == BypassOff:
		return BypassOff, "off on this machine"
	case names:
		return BypassOwn, "its own mode in the crew file"
	case ch.Choice == BypassOn:
		return BypassOn, "on on this machine"
	case c.BypassKey != "":
		return c.BypassKey, "bypass: " + c.BypassKey + " in the crew file"
	}

	return BypassOwn, "nothing set"
}

// namesMode reports whether the crew file gives the role a mode of its own, and whether that one asks before what it guards. A Codex
// profile counts as one: it may name a sandbox and a policy, which on must not loosen.
func (r *Role) namesMode() (names, prompts bool) {
	if r.IsBridge() {
		asks := slices.Contains([]string{"on-request", "untrusted"}, r.ApprovalPolicy)
		boxed := slices.Contains([]string{"read-only", "workspace-write"}, r.Sandbox)

		return r.Sandbox+r.ApprovalPolicy+r.Profile+r.Mode != "", asks && boxed
	}

	mode := ""

	for i, a := range r.Args {
		switch {
		case dangerousFlag(a):
			return true, false
		case a == permissionMode && i+1 < len(r.Args):
			mode = r.Args[i+1]
		case strings.HasPrefix(a, permissionMode+"="):
			mode = strings.TrimPrefix(a, permissionMode+"=")
		}
	}

	return mode != "", mode != "" && mode != bypassMode
}

const (
	permissionMode = "--permission-mode"
	bypassMode     = "bypassPermissions"
)

// dangerousFlag reports a flag of claude that turns its permission prompts off, or lets the session do so.
func dangerousFlag(a string) bool {
	name, _, _ := strings.Cut(a, "=")

	return name == "--dangerously-skip-permissions" || name == "--allow-dangerously-skip-permissions"
}

// WithBypass is the role as it starts in a mode of BypassOf: a copy with the mode laid over its args and keys, the role itself for
// own. Off never loosens what the role has: a read-only sandbox and an untrusted policy stay.
func (r *Role) WithBypass(mode string) *Role {
	if mode == BypassOwn || r.bypass != "" {
		return r
	}

	cp := *r
	cp.bypass = mode
	cp.Args = slices.Clone(r.Args)

	switch {
	case mode == BypassOn && r.IsCodex():
		cp.ApprovalPolicy, cp.Sandbox = "never", "danger-full-access"
	case mode == BypassOn && r.IsBridge():
		cp.ApprovalPolicy = "never"
	case mode == BypassOn:
		cp.Args = append(cp.Args, permissionMode, bypassMode)
	case r.IsBridge():
		if cp.ApprovalPolicy != "untrusted" {
			cp.ApprovalPolicy = "on-request"
		}

		if cp.Sandbox != "read-only" {
			cp.Sandbox = "workspace-write"
		}
	default:
		// Named, not only left out: the namespace's settings may start a session in a mode that decides for itself (auto).
		cp.Args = append(withoutBypass(cp.Args), permissionMode, "default")
	}

	return &cp
}

// Bypass is the mode WithBypass laid over the role, "" for the role as it is written.
func (r *Role) Bypass() string { return r.bypass }

// withoutBypass is claude's args without what turns the permission prompts off.
func withoutBypass(args []string) []string {
	var out []string

	for i := 0; i < len(args); i++ {
		switch {
		case dangerousFlag(args[i]), args[i] == permissionMode+"="+bypassMode:
		case args[i] == permissionMode && i+1 < len(args) && args[i+1] == bypassMode:
			i++
		default:
			out = append(out, args[i])
		}
	}

	return out
}

// Trusts reports whether this machine's crew bypasses permissions as a whole, so that work from a source starts at once: the machine's
// choice, else the crew file's key. With nothing set anywhere it does not: such work waits for the owner's yes.
func (c *Crew) Trusts(ch BypassChoice) bool {
	if ch.Choice != "" {
		return ch.Choice == BypassOn
	}

	return c.BypassKey == BypassOn
}
