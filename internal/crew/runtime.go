package crew

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var codexProfileName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// IsCodex reports whether this seat uses the Codex adapter: what only Codex has (codex_home, profile, the shared
// transport, service_tier, its registry and plan).
func (r *Role) IsCodex() bool { return r.Runtime == "codex" }

// IsAntigravity reports whether this seat runs Antigravity (agy acp): what only it has (its ACP flags, its kit config).
func (r *Role) IsAntigravity() bool { return r.Runtime == "antigravity" }

// IsPass reports whether this seat is zmina's own dispatcher pass (runtime: pass): a bridge with no model session behind
// it, where every line that reaches it is one fresh headless run that remembers nothing of the last.
func (r *Role) IsPass() bool { return r.Runtime == "pass" }

// TakesNoTask says why the seat name (a role, a copy of one such as dev#2, or a role's old name) can hold no task, empty
// when it can: a runtime: pass role is one headless run per batch of lines, with no session to accept a task's handoff in,
// so a task given to it would wait unaccepted. The crew file's check refuses a setting that hands it work, and the ledger
// a task made for it or handed to it.
func (c *Crew) TakesNoTask(name string) string {
	base, _, _ := strings.Cut(c.Canonical(strings.TrimSpace(name)), "#")

	if r := c.Roles[base]; r == nil || !r.IsPass() {
		return ""
	}

	return fmt.Sprintf("%s runs runtime: pass and takes no task because it has no session to accept a handoff. Choose another role", base)
}

// IsBridge reports whether this seat runs behind a bridge of zmina's rather than Claude Code in its pane: its own
// registry, a file inbox, its boot in a --boot-file, and none of Claude's hooks, settings, status line or transcript.
// Codex, Antigravity and the dispatcher pass.
func (r *Role) IsBridge() bool { return r.IsCodex() || r.IsAntigravity() || r.IsPass() }

// IsClaude reports whether this seat runs Claude Code itself (runtime claude, or none given): every seat that is not
// a bridge.
func (r *Role) IsClaude() bool { return !r.IsBridge() }

// CheckRuntime rejects settings that would otherwise be silently ignored.
func (r *Role) CheckRuntime() error {
	if !slices.Contains([]string{"", "claude", "codex", "antigravity", "pass"}, r.Runtime) {
		return fmt.Errorf("runtime is claude, codex, antigravity or pass, not %q", r.Runtime)
	}
	switch {
	case r.IsCodex():
		if err := r.checkCodex(); err != nil {
			return err
		}
	case r.IsAntigravity():
		if err := r.checkAntigravity(); err != nil {
			return err
		}
	case r.IsPass():
		if r.CodexTransport+r.CodexHome+r.Profile+r.ServiceTier+r.ReasoningEffort+r.Sandbox+r.ApprovalPolicy+r.Mode != "" {
			return fmt.Errorf("runtime pass takes a model and a budget, no Codex or Antigravity settings")
		}
		if len(r.Args) > 0 {
			return fmt.Errorf("runtime pass takes no args")
		}
		if r.Delivery == DeliveryTmux {
			return fmt.Errorf("runtime pass reads only its inbox: delivery: tmux would lose its lines")
		}
	default:
		if r.CodexTransport+r.Profile+r.CodexHome+r.ReasoningEffort+r.Sandbox+r.ApprovalPolicy+r.ServiceTier != "" {
			return fmt.Errorf("codex_transport, profile, codex_home, reasoning_effort, sandbox, approval_policy and service_tier require runtime: codex")
		}
		if r.Mode != "" {
			return fmt.Errorf("mode requires runtime: antigravity")
		}
		return nil
	}
	if len(r.DropTools)+len(r.KeepTools) > 0 || (r.RemoteControl != nil && *r.RemoteControl) || r.Skills != nil ||
		r.OutputCap != nil {
		return fmt.Errorf("drop_tools, keep_tools, skills, output_cap and remote_control: true are Claude-only settings")
	}
	return nil
}

func (r *Role) checkCodex() error {
	if r.Mode != "" {
		return fmt.Errorf("mode requires runtime: antigravity")
	}
	if !slices.Contains([]string{"", "stdio", "shared"}, r.CodexTransport) {
		return fmt.Errorf("codex_transport is stdio or shared, not %q", r.CodexTransport)
	}
	if r.CodexTransport == "shared" && len(r.Args) > 0 {
		return fmt.Errorf("shared Codex transport does not accept App Server process args; use a profile")
	}
	if r.Profile != "" && !codexProfileName.MatchString(r.Profile) {
		return fmt.Errorf("invalid Codex profile name %q", r.Profile)
	}
	for key, pair := range map[string]struct {
		value   string
		allowed []string
	}{
		"sandbox":         {r.Sandbox, []string{"", "read-only", "workspace-write", "danger-full-access"}},
		"approval_policy": {r.ApprovalPolicy, []string{"", "on-request", "never", "untrusted", "on-failure"}},
		"service_tier":    {r.ServiceTier, []string{"", "default", "priority"}},
	} {
		if !slices.Contains(pair.allowed, pair.value) {
			return fmt.Errorf("invalid %s %q", key, pair.value)
		}
	}
	return nil
}

// checkAntigravity holds an Antigravity seat to what agy acp has: a model, a mode, its one sandbox and two approval
// policies; Codex's own settings are refused (agy names the reasoning level in the model's id).
func (r *Role) checkAntigravity() error {
	if r.CodexTransport+r.CodexHome+r.Profile+r.ServiceTier+r.ReasoningEffort != "" {
		return fmt.Errorf("codex_transport, codex_home, profile, service_tier and reasoning_effort are Codex-only " +
			"settings (an Antigravity model's id names its reasoning level)")
	}
	if !slices.Contains([]string{"", "accept-edits", "auto", "plan"}, r.Mode) {
		return fmt.Errorf("mode is accept-edits, auto or plan, not %q", r.Mode)
	}
	if _, err := AntigravityAccess(r.Sandbox, r.ApprovalPolicy); err != nil {
		return err
	}
	return nil
}

// AntigravityAccess is the agy acp flags a seat's sandbox and approval_policy come to, the one mapping the bridge
// starts agy with. sandbox: workspace-write is --sandbox, danger-full-access or none no flag; read-only is refused,
// agy having no read-only mode. approval_policy: on-request (or none) asks in the bridge and adds nothing, never is
// --dangerously-skip-permissions.
func AntigravityAccess(sandbox, approvalPolicy string) ([]string, error) {
	var flags []string
	switch sandbox {
	case "", "danger-full-access":
	case "workspace-write":
		flags = append(flags, "--sandbox")
	case "read-only":
		return nil, fmt.Errorf("sandbox read-only: agy has no read-only mode; use workspace-write (agy --sandbox) or danger-full-access")
	default:
		return nil, fmt.Errorf("sandbox is workspace-write or danger-full-access for antigravity, not %q", sandbox)
	}
	switch approvalPolicy {
	case "", "on-request":
	case "never":
		flags = append(flags, "--dangerously-skip-permissions")
	default:
		return nil, fmt.Errorf("approval_policy is on-request or never for antigravity, not %q", approvalPolicy)
	}
	return flags, nil
}
