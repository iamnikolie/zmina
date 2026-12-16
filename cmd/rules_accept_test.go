package cmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/verdict"
	"github.com/iamnikolie/zmina/internal/cli/ruling"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/loophost"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ruleCrew is a crew with rules: {accept: <mode>}, auto_review and a done_check (make check, run by the tests' fake), and T-1 for dev done in api with a commit and its check passed at
// its head; review is T-2's verdict on that head by designer ("" for no review).
func ruleCrew(t *testing.T, mode, review string) string {
	t.Helper()

	file, _ := afterMergeCrew(t)

	raw, err := os.ReadFile(file)
	require.NoError(t, err)

	extra := "auto_review: on\ndone_check: \"make check\"\n"
	if mode != "" {
		extra += "rules: {accept: " + mode + "}\n"
	}

	require.NoError(t, os.WriteFile(file, append(raw, []byte(extra)...), 0o600))

	tk := afterMergeTask(t, file, "T-1")
	env := &loophost.Env{Env: os.Environ()}
	head, err := env.Git(context.Background(), tk.Worktree, "rev-parse", "HEAD")
	require.NoError(t, err)

	head = strings.TrimSpace(head)
	store := cli.TaskStore(mustCrew(t, file))

	tk.State = task.Done
	tk.Closed = &task.Closure{By: "dev", At: time.Now().Add(-time.Minute), State: task.Done,
		Check: &donecheck.Result{Run: "make test", Commit: head, Exit: 0}}
	require.NoError(t, store.Put(tk))

	if review != "" {
		_, err = store.Add(task.Task{ID: "T-2", Role: "designer", Asked: "review T-1", State: task.Done,
			Closed: &task.Closure{By: "designer", At: time.Now(), State: task.Done},
			Review: &task.Review{Of: "T-1", Round: 1, Verdict: review, Head: head}}, time.Now())
		require.NoError(t, err)
	}

	return file
}

// rulesPassFake runs a pass of the rules with real git in the test's repository and a done_check and make verify that pass.
func rulesPassFake(t *testing.T, file string) {
	t.Helper()

	rulesPassWith(t, file, &testLoopEnv{})
}

// rulesPassWith runs a pass of the rules with env's fake checks over real git; env records what ran.
func rulesPassWith(t *testing.T, file string, env *testLoopEnv) {
	t.Helper()

	var out bytes.Buffer

	a := &app{App: &cli.App{Out: &out, Err: &out, CrewFile: file, RuleEnvFor: func(c *crew.Crew) loop.Env {
		env.Env = &loophost.Env{C: c, Env: os.Environ(), Tmp: t.TempDir()}

		return env
	}}}

	_, err := ruling.Pass(context.Background(), a.wired())
	require.NoError(t, err, out.String())
}

func ruleAskOf(t *testing.T, file, id string) asks.Ask {
	t.Helper()

	a, err := cli.AskStore(mustCrew(t, file)).Get(id)
	require.NoError(t, err)

	return a
}

func askCount(t *testing.T, file string) int {
	t.Helper()

	items, _, err := cli.AskStore(mustCrew(t, file)).Scan()
	require.NoError(t, err)

	return len(items)
}

// The owner decides a typed ask today: the facts are gathered by the pass, the verdict is kept from every view until he answers,
// then compared with his answer; an agreement puts no look to him.
func TestRuleAcceptShadowOwnerAnswers(t *testing.T) {
	file := ruleCrew(t, "shadow", task.VerdictAccept)

	out, _, err := zm(t, file, "todo", "add", "--rule", "accept", "--task", "t-1", "--from", "dev")
	require.NoError(t, err)
	assert.Equal(t, "A-1\n", out)

	a := ruleAskOf(t, file, "A-1")
	require.NotNil(t, a.Rule)
	assert.Equal(t, asks.RuleShadow, a.Rule.Mode)
	assert.False(t, a.Rule.Gathered())
	assert.Equal(t, asks.Decision, a.Kind)
	assert.Contains(t, a.Text, "Accept T-1")

	rulesPassFake(t, file)

	a = ruleAskOf(t, file, "A-1")
	require.True(t, a.Rule.Gathered())

	var failed []string

	for _, f := range a.Rule.Facts {
		if !f.Held {
			failed = append(failed, f.Name+": want "+f.Want+", got "+f.Got)
		}
	}

	require.Equal(t, asks.AnswerYes, a.Rule.Answer, "failed: %v", failed)
	assert.True(t, a.RuleHidden())

	// Hidden: no owner view says what the rule said.
	for _, args := range [][]string{{"todo", "ls", "--json"}, {"todo", "ls"}, {"show", "A-1"}, {"log"}} {
		out, _, err := zm(t, file, args...)
		require.NoError(t, err)
		assert.NotContains(t, out, "accept v1: yes", "%v", args)
		assert.NotContains(t, out, "review rounds", "%v", args)
	}

	card := itemCardOf(t, file, "A-1")
	assert.Empty(t, card.Ask.Rule, "the page shows no verdict while it waits")

	_, _, err = zm(t, file, "todo", "yes", "A-1")
	require.NoError(t, err)

	a = ruleAskOf(t, file, "A-1")
	assert.Equal(t, asks.RuleAgree, a.Rule.Agreed)
	assert.Contains(t, loopEvents(t, file), "rule-shadow")
	assert.Equal(t, 1, askCount(t, file), "an agreement puts no look to the owner")

	out, _, err = zm(t, file, "show", "A-1")
	require.NoError(t, err)
	assert.Contains(t, out, "rule: accept v1: yes · agree")
}

// A role decides it today (a decided item): with no review the rule says owner, the two disagree, and exactly one look goes to
// the owner, the verdict hidden; his answer to it is the item's baseline.
func TestRuleAcceptShadowDecidedDisagrees(t *testing.T) {
	file := ruleCrew(t, "shadow", "")

	out, _, err := zm(t, file, "todo", "decided", "--rule", "accept", "--task", "T-1", "--reason", "it was reviewed", "--from", "dev")
	require.NoError(t, err)
	assert.Equal(t, "A-1\n", out)

	rulesPassFake(t, file)
	rulesPassFake(t, file)

	item := ruleAskOf(t, file, "A-1")
	require.True(t, item.Rule.Gathered())
	assert.Equal(t, asks.AnswerOwner, item.Rule.Answer)
	assert.Equal(t, asks.RuleMissed, item.Rule.Agreed)
	require.Equal(t, "A-2", item.Rule.Look)
	assert.Equal(t, 2, askCount(t, file), "exactly one look")

	look := ruleAskOf(t, file, "A-2")
	assert.Equal(t, asks.Look, look.Class)
	assert.True(t, look.RuleHidden())
	assert.Equal(t, "A-1", look.Rule.Of)
	assert.NotContains(t, look.Text, "rule said")

	out, _, err = zm(t, file, "todo", "ls", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"A-2"`)
	assert.Contains(t, out, `"A-1"`, "a take the rule disagreed with is on the owner's list again")
	assert.NotContains(t, out, "review rounds")

	_, _, err = zm(t, file, "todo", "answer", "A-2", "not before a review")
	require.NoError(t, err)

	assert.Equal(t, asks.RuleAgree, ruleAskOf(t, file, "A-2").Rule.Agreed)
	assert.Equal(t, asks.RuleAgree, ruleAskOf(t, file, "A-1").Rule.Agreed, "the owner's answer is the item's baseline")
}

// The author's own typed decided item of accept is the merge decided, not an open decision of the task: with every fact green the
// rule says yes and the two agree, no look.
func TestRuleAcceptShadowDecidedAgrees(t *testing.T) {
	file := ruleCrew(t, "shadow", task.VerdictAccept)

	_, _, err := zm(t, file, "todo", "decided", "--rule", "accept", "--task", "T-1", "--reason", "it was reviewed", "--from", "dev")
	require.NoError(t, err)

	out, _, err := zm(t, file, "todo", "ls", "--json")
	require.NoError(t, err)
	assert.NotContains(t, out, `"A-1"`, "off the owner's list while the rule has not judged it")

	rulesPassFake(t, file)

	item := ruleAskOf(t, file, "A-1")
	require.True(t, item.Rule.Gathered())
	assert.Equal(t, asks.AnswerYes, item.Rule.Answer, "facts: %+v", item.Rule.Facts)
	assert.Equal(t, asks.RuleAgree, item.Rule.Agreed)
	assert.Equal(t, 1, askCount(t, file), "no look")

	out, _, err = zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.NotContains(t, out, "A-1", "an agreement stays off his list")

	out, _, err = zm(t, file, "todo", "ls", "--all")
	require.NoError(t, err)
	assert.Contains(t, out, "A-1", "--all shows it")

	// His redo of a hidden take still counts: his answer replaces the role's, compared with the rule.
	_, _, err = zm(t, file, "todo", "answer", "A-1", "not before the release")
	require.NoError(t, err)
	assert.Equal(t, asks.RuleFalseYes, ruleAskOf(t, file, "A-1").Rule.Agreed)
}

// shadowHidden keeps off the owner's list only a role's typed accept take that the rule agreed with or has not judged yet, for a
// day at most, while the crew file sets accept; every other item shows as before.
func TestShadowHidden(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")
	off := mustCrew(t, file)

	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, append(raw, []byte("rules: {accept: shadow}\n")...), 0o600))

	shadow := mustCrew(t, file)
	now := time.Now()
	take := func(r *asks.Rule, age time.Duration) asks.Ask {
		return asks.Ask{ID: "A-1", Kind: asks.Decided, State: asks.Open, Role: "dev", Task: "T-1", Created: now.Add(-age), Rule: r}
	}
	accept := func(agreed, answer, of string) *asks.Rule {
		return &asks.Rule{Kind: rule.KindAccept, Mode: asks.RuleShadow, Agreed: agreed, Answer: answer, Of: of}
	}

	assert.True(t, rulework.ShadowHidden(shadow, take(accept("", "", ""), time.Hour), now), "no verdict yet")
	assert.True(t, rulework.ShadowHidden(shadow, take(accept(asks.RuleAgree, asks.AnswerYes, ""), 3*24*time.Hour), now), "agreed")
	assert.False(t, rulework.ShadowHidden(shadow, take(accept("", "", ""), rulework.VerdictWait+time.Minute), now), "no verdict in a day: shown")
	assert.False(t, rulework.ShadowHidden(shadow, take(accept(asks.RuleMissed, asks.AnswerOwner, ""), time.Hour), now), "disagreed")
	assert.False(t, rulework.ShadowHidden(off, take(accept("", "", ""), time.Hour), now), "the kind set off: shown")
	assert.False(t, rulework.ShadowHidden(shadow, take(accept(asks.RuleAgree, asks.AnswerYes, "A-0"), time.Hour), now), "a rule's own take")
	assert.False(t, rulework.ShadowHidden(shadow, take(&asks.Rule{Kind: rule.KindSeat, Mode: asks.RuleShadow}, time.Hour), now), "seat")
	assert.False(t, rulework.ShadowHidden(shadow, take(nil, time.Hour), now), "an untyped decided item")

	closed := take(accept(asks.RuleAgree, asks.AnswerYes, ""), time.Hour)
	closed.State = asks.Answered
	assert.False(t, rulework.ShadowHidden(shadow, closed, now))

	ask := take(accept("", "", ""), time.Hour)
	ask.Kind = asks.Decision
	assert.False(t, rulework.ShadowHidden(shadow, ask, now), "an ask is never hidden")
}

// A batch item (a branch into main) stays on the owner's list whatever the verdict, while a task's take the rule agreed with is
// still kept off it.
func TestShadowHiddenBatchShown(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, append(raw, []byte("rules: {accept: shadow}\n")...), 0o600))

	c := mustCrew(t, file)
	now := time.Now()
	take := func(task, branch, agreed, answer string) asks.Ask {
		return asks.Ask{ID: "A-1", Kind: asks.Decided, State: asks.Open, Role: "dev", Task: task, Created: now.Add(-time.Hour),
			Rule: &asks.Rule{Kind: rule.KindAccept, Mode: asks.RuleShadow, Agreed: agreed, Answer: answer, Branch: branch}}
	}

	assert.True(t, rulework.ShadowHidden(c, take("T-1", "", asks.RuleAgree, asks.AnswerYes), now), "a task's agreed take: hidden")

	for _, v := range [][2]string{{"", ""}, {asks.RuleAgree, asks.AnswerYes}, {asks.RuleAgree, asks.AnswerOwner},
		{asks.RuleMissed, asks.AnswerOwner}, {asks.RuleFalseYes, asks.AnswerYes}} {
		assert.False(t, rulework.ShadowHidden(c, take("", "next", v[0], v[1]), now), "a batch item is never hidden: %v", v)
	}
}

// With the kind off a typed ask is an ordinary one and no rule runs; an unknown kind, or one this build does not gather, is
// refused, and so is one with no task.
func TestRuleAcceptOffAndRefusals(t *testing.T) {
	file := ruleCrew(t, "", task.VerdictAccept)

	_, errOut, err := zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)
	assert.Contains(t, errOut, "rules: accept is off")
	assert.Nil(t, ruleAskOf(t, file, "A-1").Rule)

	for _, args := range [][]string{
		{"todo", "add", "--rule", "merge", "--task", "T-1"},
		{"todo", "add", "--rule", "crew-sync", "--task", "T-1"},
		{"todo", "add", "--rule", "seat", "--task", "T-1"},
		{"todo", "add", "--rule", "accept"},
		{"todo", "add", "--rule", "accept", "--task", "T-9"},
		{"todo", "add", "--rule", "accept", "--task", "T-1", "--action", "crew-push", "node1"},
	} {
		_, _, err := zm(t, file, args...)
		assert.Error(t, err, "%v", args)
	}

	_, _, err = zm(t, file, "todo", "add")
	assert.Error(t, err, "words are still needed without --rule")
}

// itemCardOf is the page's card of id.
func itemCardOf(t *testing.T, file, id string) board.ItemCard {
	t.Helper()

	var card board.ItemCard

	a := &app{App: &cli.App{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}, CrewFile: file}}
	require.NoError(t, a.ReadState(func(s *shift.Shift) error {
		card = board.ReadItemIndex(s).Card(id)

		return nil
	}))

	return card
}

// The gate's done_check reads a repository's own objects, as the rule's git does: GIT_NO_REPLACE_OBJECTS=1 is in its environment,
// whatever the machine's says.
func TestRuleGateDoneCheckReadsNoReplaceObjects(t *testing.T) {
	t.Setenv("GIT_NO_REPLACE_OBJECTS", "0")

	file := ruleCrew(t, "shadow", "")

	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, []byte(strings.Replace(string(raw), `done_check: "make check"`,
		`done_check: 'test "$GIT_NO_REPLACE_OBJECTS" = 1'`, 1)), 0o600))

	c := mustCrew(t, file)
	check := rulework.AcceptCheck(c, verdict.RuleEnv(&cli.App{}, c))
	require.NotNil(t, check.Run)

	out, err := check.Run(context.Background(), t.TempDir())
	require.NoError(t, err, out)
}

// A restore that carries accept back on, and a seat's edits past the history's ring after it, never make accept the owner's: it
// stays shadow, and the rules pass leaves main and the ask as they are until he sets it on himself.
func TestRuleAcceptCarriedStaysShadowPastTheRing(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")
	as(t, "")

	file := ruleCrew(t, "shadow", task.VerdictAccept)
	for _, args := range [][]string{
		{"rules", "set", "seat", "on"},
		{"rules", "set", "accept", "on"},
		{"rules", "set", "crew-sync", "on"},
		{"rules", "set", "accept", "off"},
		{"crew", "history", "--restore", "1"},
	} {
		_, _, err := zm(t, file, args...)
		require.NoError(t, err, "%v", args)
	}

	require.Equal(t, crew.RuleShadow, rulework.ReadRule(mustCrew(t, file), "accept").Mode)

	as(t, "dev")

	for i := range crew.HistoryKeep + 10 {
		_, _, err := zm(t, file, "seat", "set", "dev", fmt.Sprintf("about=edit %d", i))
		require.NoError(t, err)
	}

	r := rulework.ReadRule(mustCrew(t, file), "accept")
	assert.Equal(t, crew.RuleShadow, r.Mode, "seat edits must not turn a carried accept on: %+v", r)

	_, _, err := zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)

	before := mainOf(t, file)
	rulesPassFake(t, file)
	assert.Equal(t, before, mainOf(t, file), "main must not move without a set on after the restore")
	assert.True(t, ruleAskOf(t, file, "A-1").Open(), "the rule must leave the ask open")
}
