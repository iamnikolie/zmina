package crew

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBypassOrder(t *testing.T) {
	plain, bypasses, dontAsk := &Role{}, &Role{Args: []string{"--permission-mode", "bypassPermissions"}}, &Role{Args: []string{"--permission-mode=dontAsk"}}
	codexNever, codexAsks := &Role{Runtime: "codex", ApprovalPolicy: "never"}, &Role{Runtime: "codex", ApprovalPolicy: "on-request", Sandbox: "read-only"}
	profile, plan := &Role{Runtime: "codex", Profile: "tight"}, &Role{Runtime: "antigravity", Mode: "plan"}

	for name, tc := range map[string]struct {
		r             *Role
		machine, crew string
		want          string
	}{
		"nothing set":                              {plain, "", "", BypassOwn},
		"the crew's on":                            {plain, "", "on", BypassOn},
		"the crew's off":                           {plain, "", "off", BypassOff},
		"the machine's on over the crew's off":     {plain, "on", "off", BypassOn},
		"the machine's off over the crew's on":     {plain, "off", "on", BypassOff},
		"the machine's off over args":              {bypasses, "off", "on", BypassOff},
		"args over the crew's off":                 {bypasses, "", "off", BypassOwn},
		"dontAsk is untouched by on":               {dontAsk, "on", "on", BypassOwn},
		"dontAsk is untouched by off":              {dontAsk, "off", "", BypassOwn},
		"codex never, off":                         {codexNever, "off", "", BypassOff},
		"codex that asks is untouched by off":      {codexAsks, "off", "", BypassOwn},
		"a codex profile is a mode of its own":     {profile, "on", "on", BypassOwn},
		"what a profile holds is not known to ask": {profile, "off", "", BypassOff},
		"agy plan is untouched by on":              {plan, "on", "on", BypassOwn},
		"a pass role has none":                     {&Role{Runtime: "pass"}, "off", "on", BypassOwn},
	} {
		got, why := (&Crew{BypassKey: tc.crew}).BypassOf(tc.r, BypassChoice{Choice: tc.machine})
		assert.Equal(t, tc.want, got, name)
		assert.NotEmpty(t, why, name)
	}
}

func TestWithBypass(t *testing.T) {
	r := &Role{Args: []string{"--dangerously-skip-permissions", "--verbose", "--permission-mode", "bypassPermissions", "--allow-dangerously-skip-permissions", "--permission-mode=bypassPermissions", "--x"}}
	assert.Equal(t, []string{"--verbose", "--x", "--permission-mode", "default"}, r.WithBypass(BypassOff).Args)
	assert.Len(t, r.Args, 7, "the role itself is not changed")
	assert.Same(t, r, r.WithBypass(BypassOwn))

	on := (&Role{Args: []string{"--x"}}).WithBypass(BypassOn)
	assert.Equal(t, []string{"--x", "--permission-mode", "bypassPermissions"}, on.Args)
	assert.True(t, on.Bypasses())
	assert.Same(t, on, on.WithBypass(BypassOff), "laid over once")

	keys := func(r *Role) []string { return []string{r.ApprovalPolicy, r.Sandbox} }
	assert.Equal(t, []string{"never", "danger-full-access"}, keys((&Role{Runtime: "codex"}).WithBypass(BypassOn)))
	assert.Equal(t, []string{"on-request", "workspace-write"}, keys((&Role{Runtime: "codex", ApprovalPolicy: "never", Sandbox: "danger-full-access"}).WithBypass(BypassOff)))
	assert.Equal(t, []string{"untrusted", "workspace-write"}, keys((&Role{Runtime: "codex", ApprovalPolicy: "untrusted"}).WithBypass(BypassOff)))
	assert.Equal(t, []string{"on-request", "read-only"}, keys((&Role{Runtime: "codex", ApprovalPolicy: "never", Sandbox: "read-only"}).WithBypass(BypassOff)))
	assert.Equal(t, []string{"never", ""}, keys((&Role{Runtime: "antigravity"}).WithBypass(BypassOn)))
	assert.Equal(t, []string{"on-request", "workspace-write"}, keys((&Role{Runtime: "antigravity", ApprovalPolicy: "never"}).WithBypass(BypassOff)))
}

func TestBypassChoiceFile(t *testing.T) {
	l := Layout{Dir: t.TempDir()}

	ch, err := l.ReadBypass()
	require.NoError(t, err)
	assert.Zero(t, ch)

	want := BypassChoice{Choice: BypassOn, By: "hand", At: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)}
	require.NoError(t, l.WriteBypass(want))
	ch, err = l.ReadBypass()
	require.NoError(t, err)
	assert.Equal(t, want, ch)

	for _, bad := range []string{"{", `{"choice":"maybe"}`} {
		require.NoError(t, os.WriteFile(l.Bypass(), []byte(bad), 0o600))
		ch, err = l.ReadBypass()
		require.Error(t, err)
		assert.Equal(t, BypassOff, ch.Choice, "a file that broke never turns it on")
	}
}

// A node's key is over the crew's, for the roles that run there and nowhere else; any other word is refused.
func TestBypassKeyPerNode(t *testing.T) {
	file := "home: alpha\nbypass: on\nnodes: {alpha: {}, beta: {bypass: off}}\nroles:\n  dispatcher: {}\n  dev: {place: beta}\n"
	assert.Equal(t, BypassOn, loadFor(t, file, "alpha").BypassKey)
	assert.Equal(t, BypassOff, loadFor(t, file, "beta").BypassKey)
	require.ErrorContains(t, (&Crew{BypassKey: "yes"}).checkBypass(), "neither on nor off")
}
