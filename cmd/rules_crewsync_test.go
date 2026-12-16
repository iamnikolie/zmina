package cmd

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ruling"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
)

// devOnBeta is how the push world's file places dev.
const devOnBeta = "  dev:\n    place: beta\n"

// newSyncWorld is the action world with crew-sync in shadow in this node's file and in beta's: local edits this node's file, there
// makes beta's from it. By default beta holds the file without dev, so the push gives beta a role and takes nothing.
func newSyncWorld(t *testing.T, local, there func(string) string) *pushWorld {
	t.Helper()

	w := newActionWorld(t)

	body := string(must(os.ReadFile(w.file))) + "rules:\n  crew-sync: shadow\n"
	if there == nil {
		there = func(s string) string { return strings.Replace(s, devOnBeta, "", 1) }
	}

	w.setBeta(there(body))

	if local != nil {
		body = local(body)
	}

	require.NoError(t, os.WriteFile(w.file, []byte(body), 0o600))

	return w
}

// syncAsk is a role's typed crew push ask.
func (w *pushWorld) syncAsk() string {
	w.t.Helper()
	w.t.Setenv("ZMINA_ROLE", "dev")
	w.t.Setenv("ZMINA_PLUGIN", "")

	out, errOut, err := w.zmAct("todo", "add", "--rule", "crew-sync", "--action", "crew-push", "beta")
	require.NoError(w.t, err, errOut)

	return strings.TrimSpace(out)
}

// syncPass is the ticker's rules pass on this node, over the world's pipes.
func (w *pushWorld) syncPass() {
	w.t.Helper()

	var out bytes.Buffer

	a := &app{App: &cli.App{Out: &out, Err: &out, CrewFile: w.file, PushTransport: w}}
	_, err := ruling.Pass(context.Background(), a.wired())
	require.NoError(w.t, err, out.String())
}

func factOf(t *testing.T, r *asks.Rule, name string) asks.Fact {
	t.Helper()

	for _, f := range r.Facts {
		if f.Name == name {
			return f
		}
	}

	t.Fatalf("no fact %s in %+v", name, r.Facts)

	return asks.Fact{}
}

// The rule reads the ask's two files and the node's sum itself, keeps its verdict hidden until the owner's yes through a plugin, and
// is compared with it; nothing is pushed by the rule.
func TestRuleCrewSyncYesInShadowComparedWithTheOwnersYes(t *testing.T) {
	w := newSyncWorld(t, nil, nil)
	before := w.betaSum()

	id := w.syncAsk()
	a := w.askOf(id)
	require.NotNil(t, a.Rule)
	assert.Equal(t, rule.KindCrewSync, a.Rule.Kind)
	assert.Equal(t, asks.RuleShadow, a.Rule.Mode)
	assert.False(t, a.Rule.Gathered())

	w.syncPass()

	a = w.askOf(id)
	require.True(t, a.Rule.Gathered())
	assert.Equal(t, asks.AnswerYes, a.Rule.Answer, "%+v", a.Rule.Facts)
	assert.Equal(t, "the one asked", factOf(t, a.Rule, "file there").Got)
	assert.Equal(t, before, w.betaSum(), "the rule pushed nothing")
	assert.True(t, a.Open())
	assert.Empty(t, rulework.RuleWords(a), "hidden while the ask is open")

	_, errOut, err := w.yes("telegram", a.Action.Sum, id)
	require.NoError(t, err, errOut)

	a = w.askOf(id)
	assert.Equal(t, asks.RuleAgree, a.Rule.Agreed)
	assert.Equal(t, "crew-sync v1: yes · agree", rulework.RuleWords(a))

	evs, err := cli.EventLog(mustCrew(t, w.file)).Read(events.Filter{})
	require.NoError(t, err)

	var shadow []string

	for _, e := range evs {
		if e.Event == "rule-shadow" {
			shadow = append(shadow, e.Detail)
		}
	}

	require.Len(t, shadow, 1)
	assert.Contains(t, shadow[0], "rule crew-sync v1 said yes, plugin telegram answered yes: agree")
}

// Done when 4: a push that drops a role the node runs, moves one off it, or changes a sandbox gives owner, naming that fact.
func TestRuleCrewSyncOwnerOnADroppedMovedOrSandboxedRole(t *testing.T) {
	qa := func(sandbox string) string {
		return devOnBeta + "  qa:\n    runtime: codex\n    sandbox: " + sandbox + "\n    place: beta\n"
	}

	for _, tc := range []struct {
		name         string
		local, there func(string) string
		fact, got    string
	}{
		{"dropped", nil, func(s string) string { return strings.Replace(s, devOnBeta, devOnBeta+"  qa:\n    place: beta\n", 1) },
			"roles kept", "dropped: qa"},
		{"moved", func(s string) string { return strings.Replace(s, devOnBeta, "  dev:\n    place: alpha\n", 1) },
			func(s string) string { return s }, "roles placed", "moved: dev to alpha, dispatcher to alpha"},
		{"sandbox", func(s string) string { return strings.Replace(s, devOnBeta, qa("danger-full-access"), 1) },
			func(s string) string { return strings.Replace(s, devOnBeta, qa("read-only"), 1) }, "other keys",
			"changed: roles.qa.sandbox"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newSyncWorld(t, tc.local, tc.there)

			id := w.syncAsk()
			w.syncPass()

			r := w.askOf(id).Rule
			require.True(t, r.Gathered())
			assert.Equal(t, asks.AnswerOwner, r.Answer)

			f := factOf(t, r, tc.fact)
			assert.False(t, f.Held)
			assert.Equal(t, tc.got, f.Got)
		})
	}
}

// With crew-sync off the ask is an ordinary crew push; crew-sync is asked only with --action, and --action takes no other kind.
func TestRuleCrewSyncOffAndRefusals(t *testing.T) {
	w := newActionWorld(t)
	t.Setenv("ZMINA_ROLE", "dev")

	out, errOut, err := w.zmAct("todo", "add", "--rule", "crew-sync", "--action", "crew-push", "beta")
	require.NoError(t, err, errOut)
	assert.Contains(t, errOut, "rules: crew-sync is off")
	assert.Nil(t, w.askOf(strings.TrimSpace(out)).Rule)

	for _, args := range [][]string{
		{"todo", "add", "--rule", "crew-sync", "push it"},
		{"todo", "decided", "--rule", "crew-sync", "--reason", "fine", "pushed it"},
		{"todo", "add", "--rule", "seat", "--action", "crew-push", "beta"},
	} {
		_, _, err := w.zmAct(args...)
		assert.Error(t, err, "%v", args)
	}
}

// Every key a push may not change unless it is on the short harmless list: a model, a tier, a budget, the check the node runs, a
// role's lead or old names, when the owner is reached and when his question lapses. A role's about and copies are harmless, and the
// rule still says yes.
func TestRuleCrewSyncOwnerOnAnyKeyButTheHarmlessOnes(t *testing.T) {
	qa := devOnBeta + "  qa:\n    runtime: codex\n    place: beta\n"
	both := func(s string) string { return strings.Replace(s, devOnBeta, qa, 1) }
	more := func(add string) func(string) string {
		return func(s string) string { return strings.Replace(s, devOnBeta, qa+add, 1) }
	}

	for _, tc := range []struct {
		name  string
		local func(string) string
		got   string
	}{
		{"model", more("    model: gpt-5\n"), "changed: roles.qa.model set"},
		{"service tier", more("    service_tier: priority\n"), "changed: roles.qa.service_tier set"},
		{"budget", more("    budget: 50\n"), "changed: roles.qa.budget set"},
		{"done check", func(s string) string { return both(s) + "done_check: {run: \"true\"}\n" }, "changed: done_check set"},
		{"lead", more("    lead: dev\n"), "changed: roles.qa.lead set"},
		{"old names", more("    was: [tester]\n"), "changed: roles.qa.was set"},
		{"ask shelf", func(s string) string { return both(s) + "ask_shelf: 1h\n" }, "changed: ask_shelf set"},
		{"quiet hours", func(s string) string { return both(s) + "quiet_hours: 00:00-23:59\n" }, "changed: quiet_hours set"},
		{"notify on", func(s string) string { return both(s) + "notify_on: [version]\n" }, "changed: notify_on set"},
		{"notify again", func(s string) string { return both(s) + "notify_again: 1h\n" }, "changed: notify_again set"},
		{"timezone", func(s string) string { return both(s) + "timezone: UTC\n" }, "changed: timezone set"},
		{"day start", func(s string) string { return both(s) + "day_start: \"10:00\"\n" }, "changed: day_start set"},
		{"harmless", more("    about: tests\n    instances: 2\n"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newSyncWorld(t, tc.local, both)

			id := w.syncAsk()
			w.syncPass()

			r := w.askOf(id).Rule
			require.True(t, r.Gathered())

			f := factOf(t, r, "other keys")
			if tc.got == "" {
				assert.Equal(t, asks.AnswerYes, r.Answer, "%+v", r.Facts)
				assert.True(t, f.Held)

				return
			}

			assert.Equal(t, asks.AnswerOwner, r.Answer)
			assert.False(t, f.Held)
			assert.Equal(t, tc.got, f.Got)
		})
	}
}
