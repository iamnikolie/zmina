package crew

import (
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestRuntimeSettings(t *testing.T) {
	p := write(t, "roles:\n  dispatcher: {}\n  dev:\n    runtime: codex\n    model: test-model\n    profile: reviewer\n    budget: 5\n    reasoning_effort: high\n    sandbox: workspace-write\n    approval_policy: on-request\n    codex_home: ./codex-config\n")
	c, err := Load(p)
	require.NoError(t, err)
	assert.Equal(t, "claude", c.Roles["dispatcher"].Runtime)
	r := c.Roles["dev"]
	assert.Equal(t, "reviewer", r.Profile)
	assert.Equal(t, float64(5), r.Budget)
	assert.True(t, r.IsCodex())
	assert.True(t, strings.HasSuffix(r.CodexHome, "/codex-config"))
	assert.True(t, r.Instance(2).IsCodex())
	e, err := Open(p)
	require.NoError(t, err)
	require.NoError(t, e.Set("dev", map[string]string{"reasoning_effort": "medium", "sandbox": "read-only", "service_tier": "priority"}))
	require.NoError(t, e.Save())
	c, err = Load(p)
	require.NoError(t, err)
	assert.Equal(t, "medium", c.Roles["dev"].ReasoningEffort)
	assert.Equal(t, "priority", c.Roles["dev"].ServiceTier)
	for _, body := range []string{"runtime: invalid", "runtime: codex\n    codex_transport: invalid", "runtime: codex\n    codex_transport: shared\n    args: [--stdio]", "sandbox: read-only", "runtime: codex\n    sandbox: invalid", "runtime: codex\n    remote_control: true", "runtime: codex\n    drop_tools: [Bash]", "service_tier: priority", "runtime: codex\n    service_tier: fast"} {
		_, err := Load(write(t, "roles:\n  dispatcher: {}\n  dev:\n    "+body+"\n"))
		assert.Error(t, err, body)
	}
}

// TestRuntimePredicates pins which runtime is which: Claude Code itself, or a bridge of zmina's (Codex, Antigravity).
func TestRuntimePredicates(t *testing.T) {
	for _, c := range []struct {
		runtime                            string
		claude, bridge, codex, antigravity bool
	}{
		{"", true, false, false, false},
		{"claude", true, false, false, false},
		{"codex", false, true, true, false},
		{"antigravity", false, true, false, true},
	} {
		r := &Role{Runtime: c.runtime}
		assert.Equal(t, c.claude, r.IsClaude(), c.runtime)
		assert.Equal(t, c.bridge, r.IsBridge(), c.runtime)
		assert.Equal(t, c.codex, r.IsCodex(), c.runtime)
		assert.Equal(t, c.antigravity, r.IsAntigravity(), c.runtime)
		assert.NotEqual(t, r.IsClaude(), r.IsBridge(), c.runtime)
	}
}

// TestAntigravitySettings: an Antigravity seat takes a model, a mode, its sandbox and approval policy, resume, a kit
// and args; the binary is agy unless the crew's antigravity: names another.
func TestAntigravitySettings(t *testing.T) {
	p := write(t, "kit_from: ["+t.TempDir()+"]\nroles:\n  dispatcher: {}\n  dev:\n    runtime: antigravity\n    model: test-model-high\n    mode: auto\n"+
		"    sandbox: workspace-write\n    approval_policy: never\n    resume: always\n    kit: {}\n    args: [--add-dir, /tmp/acme]\n")
	c, err := Load(p)
	require.NoError(t, err)
	assert.Equal(t, "agy", c.Antigravity)
	r := c.Roles["dev"]
	assert.True(t, r.IsAntigravity())
	assert.True(t, r.Instance(2).IsAntigravity())
	assert.Equal(t, "auto", r.Mode)

	c, err = Load(write(t, "antigravity: /opt/bin/agy\nroles:\n  dispatcher: {}\n"))
	require.NoError(t, err)
	assert.Equal(t, "/opt/bin/agy", c.Antigravity)

	e, err := Open(p)
	require.NoError(t, err)
	require.NoError(t, e.Set("dev", map[string]string{"mode": "plan", "sandbox": "danger-full-access", "approval_policy": "on-request"}))
	require.NoError(t, e.Save())
	c, err = Load(p)
	require.NoError(t, err)
	assert.Equal(t, "plan", c.Roles["dev"].Mode)

	for _, mode := range []string{"", "accept-edits", "auto", "plan"} {
		_, err := Load(write(t, "roles:\n  dispatcher: {}\n  dev:\n    runtime: antigravity\n    mode: \""+mode+"\"\n"))
		assert.NoError(t, err, mode)
	}
}

// TestAntigravityRefusals: what agy has no use for is an error at load, never a setting silently dropped.
func TestAntigravityRefusals(t *testing.T) {
	for body, want := range map[string]string{
		"mode: yolo":                  "mode is accept-edits, auto or plan",
		"sandbox: read-only":          "agy has no read-only mode",
		"sandbox: \"true\"":           "sandbox is workspace-write or danger-full-access",
		"approval_policy: untrusted":  "approval_policy is on-request or never",
		"approval_policy: on-failure": "approval_policy is on-request or never",
		"codex_transport: stdio":      "Codex-only",
		"codex_home: /tmp/acme":       "Codex-only",
		"profile: reviewer":           "Codex-only",
		"service_tier: priority":      "Codex-only",
		"reasoning_effort: high":      "Codex-only",
		"drop_tools: [Bash]":          "Claude-only",
		"keep_tools: [Bash]":          "Claude-only",
		"skills: {desc_max: 500}":     "Claude-only",
		"output_cap: {bash: 40k}":     "Claude-only",
		"remote_control: true":        "Claude-only",
	} {
		_, err := Load(write(t, "roles:\n  dispatcher: {}\n  dev:\n    runtime: antigravity\n    "+body+"\n"))
		require.Error(t, err, body)
		assert.Contains(t, err.Error(), want, body)
	}
	_, err := Load(write(t, "roles:\n  dispatcher: {}\n  dev:\n    runtime: antigravity\n    remote_control: false\n"))
	assert.NoError(t, err, "remote_control: false asks for nothing")
	for _, body := range []string{"mode: auto", "runtime: codex\n    mode: auto"} {
		_, err := Load(write(t, "roles:\n  dispatcher: {}\n  dev:\n    "+body+"\n"))
		require.Error(t, err, body)
		assert.Contains(t, err.Error(), "mode requires runtime: antigravity", body)
	}
}

// TestAntigravityAccess pins the owner's mapping of sandbox and approval_policy onto agy's flags.
func TestAntigravityAccess(t *testing.T) {
	for _, c := range []struct {
		sandbox, approval string
		flags             []string
	}{
		{"", "", nil},
		{"workspace-write", "", []string{"--sandbox"}},
		{"danger-full-access", "", nil},
		{"", "on-request", nil},
		{"", "never", []string{"--dangerously-skip-permissions"}},
		{"workspace-write", "never", []string{"--sandbox", "--dangerously-skip-permissions"}},
	} {
		flags, err := AntigravityAccess(c.sandbox, c.approval)
		require.NoError(t, err, c)
		assert.Equal(t, c.flags, flags, c)
	}
	for _, c := range [][2]string{{"read-only", ""}, {"invalid", ""}, {"", "untrusted"}, {"", "on-failure"}} {
		_, err := AntigravityAccess(c[0], c[1])
		assert.Error(t, err, c)
	}
}

func TestRuntimePass(t *testing.T) {
	c, err := Load(write(t, "roles:\n  dispatcher:\n    runtime: pass\n    model: sonnet\n    budget: 4\n  dev: {}\n"))
	require.NoError(t, err)
	assert.True(t, c.Roles["dispatcher"].IsPass())
	assert.True(t, c.Roles["dispatcher"].IsBridge())
	assert.False(t, c.Roles["dispatcher"].IsClaude())

	_, err = Load(write(t, "roles:\n  dispatcher: {}\n  dev:\n    runtime: pass\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the dispatcher's only")

	for _, body := range []string{"profile: x", "mode: auto", "drop_tools: [Agent]", "remote_control: true", "args: [--x]", "delivery: tmux"} {
		_, err := Load(write(t, "roles:\n  dispatcher:\n    runtime: pass\n    "+body+"\n"))
		require.Error(t, err, body)
	}
}

// A runtime: pass role takes no task, so no setting of the crew file may hand it work: the later sweep's role, a route's seat,
// an order's task. Each is refused with the reason; the same file naming a seat that takes tasks loads.
func TestPassRoleIsNoSettingsTaskTaker(t *testing.T) {
	const roles = "namespace: /ns\nroles:\n  dispatcher:\n    runtime: pass\n  dev:\n  alex:\n"

	for _, tc := range []struct{ block, bad, good string }{
		{"later sweep", "later_sweep: {role: dispatcher}\n", "later_sweep: {role: dev}\n"},
		{"a pool seat", "routes:\n  - pool: {seats: [dev, dispatcher]}\n", "routes:\n  - pool: {seats: [dev]}\n"},
		{"a project's seat", "routes:\n  - project: {app: dispatcher}\n", "routes:\n  - project: {app: alex}\n"},
		{"a kind's seat", "routes:\n  - kind: {design: dispatcher}\n", "routes:\n  - kind: {design: alex}\n"},
		{"the first reviewer", "routes:\n  - review: {first: dispatcher}\n", "routes:\n  - review: {first: alex}\n"},
		{"a reviewer again", "routes:\n  - review: {first: alex, again: [dispatcher]}\n", "routes:\n  - review: {first: alex, again: [dev]}\n"},
		{"an order's task", "dispatch: {orders: [{id: a, when: {from: zmina}, do: {task: dispatcher, title: x}}]}\n",
			"dispatch: {orders: [{id: a, when: {from: zmina}, do: {task: dev, title: x}}]}\n"},
	} {
		_, err := Load(write(t, tc.bad+roles))
		require.Error(t, err, tc.block)
		assert.Contains(t, err.Error(), "dispatcher runs runtime: pass", tc.block)
		assert.Contains(t, err.Error(), "takes no task", tc.block)

		_, err = Load(write(t, tc.good+roles))
		require.NoError(t, err, tc.block)
	}

	c, err := Load(write(t, roles))
	require.NoError(t, err)
	assert.NotEmpty(t, c.TakesNoTask("dispatcher"))
	assert.NotEmpty(t, c.TakesNoTask("dispatcher#2"), "a copy is of its role")
	assert.Empty(t, c.TakesNoTask("dev"))
	assert.Empty(t, c.TakesNoTask("nobody"), "no role: nothing to say here")
}

func TestPassScheduleAndAliases(t *testing.T) {
	const roles = "roles:\n  dispatcher:\n    runtime: pass\n    was: [old]\n  dev:\n"
	const run = "    schedule: '0 9 * * *'\n    prompt: Send the report\n"

	_, err := Load(write(t, "roles:\n  dispatcher:\n    runtime: pass\n"+run))
	require.ErrorContains(t, err, "schedule: dispatcher runs runtime: pass")

	c, err := Load(write(t, roles+run))
	require.NoError(t, err)
	for _, name := range []string{"old", "old#2", "dispatcher", "dispatcher#2"} {
		assert.Contains(t, c.TakesNoTask(name), "dispatcher runs runtime: pass", name)
	}
	assert.Empty(t, c.TakesNoTask("dev#2"))
}

func TestRouteOrderDoesNotNameADispatcherRole(t *testing.T) {
	_, err := Load(write(t, `dispatcher: route
roles:
  route: {runtime: pass}
  dev:
routes:
  - pool: {seats: [dev]}
dispatch:
  orders:
    - id: plan
      when: {from: zmina}
      do: {task: route, title: Prepare a plan}
`))
	require.NoError(t, err, "task: route always asks the routes to pick")
}
