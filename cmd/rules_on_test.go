package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/loophost"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mainOf is where local main stands in the crew's repository api.
func mainOf(t *testing.T, file string) string {
	t.Helper()

	env := &loophost.Env{Env: os.Environ()}
	out, err := env.Git(context.Background(), filepath.Join(filepath.Dir(file), "api"), "rev-parse", "main")
	require.NoError(t, err)

	return strings.TrimSpace(out)
}

// On by the owner's hand, a yes of the accept rule closes the ask by the rule, merges into local main as the loop does and adds a
// decided item for his digest; his redo of that item demotes the kind to shadow (rules.json), the next ask is shadow, and his resume
// puts it back on.
func TestRuleAcceptOnTakesItAndARedoDemotes(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "shadow", task.VerdictAccept)

	out, _, err := zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)
	assert.Contains(t, out, "rules: accept on in")
	assert.NotContains(t, out, "reads as")
	assert.Equal(t, crew.RuleOn, rulework.ReadRule(mustCrew(t, file), "accept").Mode)

	before := mainOf(t, file)

	out, _, err = zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)
	assert.Equal(t, "A-1\n", out)
	assert.Equal(t, asks.RuleOn, ruleAskOf(t, file, "A-1").Rule.Mode)

	rulesPassFake(t, file)

	a := ruleAskOf(t, file, "A-1")
	require.True(t, a.Rule.Gathered())
	require.Equal(t, asks.Yes, a.State, "facts: %+v", a.Rule.Facts)
	assert.Equal(t, "rule accept v1", a.ClosedBy)
	assert.False(t, a.RuleHidden())

	after := mainOf(t, file)
	assert.NotEqual(t, before, after, "main moved to the gate's merge")
	assert.Contains(t, loopEvents(t, file), "the crew's done_check green on the merge, rule accept v1")

	tk := afterMergeTask(t, file, "T-1")
	require.NotNil(t, tk.Loop)
	assert.Equal(t, after, tk.Loop.Merge)

	item := ruleAskOf(t, file, "A-2")
	assert.Equal(t, asks.Decided, item.Kind)
	assert.True(t, item.Open(), "it waits in his digest")
	require.NotNil(t, item.Rule)
	assert.Equal(t, asks.RuleOn, item.Rule.Mode)
	assert.Equal(t, "A-1", item.Rule.Of)
	assert.Contains(t, item.Text, "into local main")

	events := loopEvents(t, file)
	assert.Contains(t, events, "rule-taken")
	assert.Contains(t, events, "loop-merged")

	// A second pass takes nothing again.
	rulesPassFake(t, file)
	assert.Equal(t, after, mainOf(t, file))
	assert.Equal(t, 2, askCount(t, file))

	// His redo demotes the kind.
	_, _, err = zm(t, file, "todo", "answer", "A-2", "not without asking me")
	require.NoError(t, err)

	assert.Equal(t, asks.RuleFalseYes, ruleAskOf(t, file, "A-2").Rule.Agreed)
	assert.Contains(t, loopEvents(t, file), "rule-demoted")

	raw, err := os.ReadFile(mustCrew(t, file).Layout().RulesJournal())
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"demoted"`)

	r := rulework.ReadRule(mustCrew(t, file), "accept")
	assert.Equal(t, crew.RuleShadow, r.Mode)
	assert.Contains(t, r.Why, "demoted")
	assert.Contains(t, r.Why, "A-2")

	_, errOut, err := zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)
	assert.Contains(t, errOut, "read as shadow")
	assert.Equal(t, asks.RuleShadow, ruleAskOf(t, file, "A-3").Rule.Mode, "the next ask of the kind is shadow")

	// Resume is the owner's hand alone.
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, file, "rules", "resume", "accept")
	require.ErrorContains(t, err, "the owner's")

	t.Setenv("ZMINA_ROLE", "")

	out, _, err = zm(t, file, "rules", "resume", "accept")
	require.NoError(t, err)
	assert.Contains(t, out, "rules: accept resumed: on")
	assert.Equal(t, crew.RuleOn, rulework.ReadRule(mustCrew(t, file), "accept").Mode)
	assert.Contains(t, loopEvents(t, file), "rule-resumed")
}

// His redo is kept as a demotion before the item closes: a close that fails leaves the kind demoted and the item open to answer
// again, never his answer kept with the kind still on.
func TestRuleRedoDemotesBeforeTheItemCloses(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes through a read-only directory")
	}

	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "shadow", task.VerdictAccept)

	_, _, err := zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)

	rulesPassFake(t, file)
	require.Equal(t, asks.Yes, ruleAskOf(t, file, "A-1").State)
	require.Equal(t, asks.Decided, ruleAskOf(t, file, "A-2").Kind)

	dir := mustCrew(t, file).Layout().Asks()
	require.NoError(t, os.Chmod(dir, 0o500))

	_, _, err = zm(t, file, "todo", "answer", "A-2", "not without asking me")
	require.NoError(t, os.Chmod(dir, 0o700))
	require.Error(t, err, "the item does not close")

	assert.True(t, ruleAskOf(t, file, "A-2").Open())
	assert.Equal(t, crew.RuleShadow, rulework.ReadRule(mustCrew(t, file), "accept").Mode, "the kind is demoted all the same")

	// Answered again, it closes; the demotion is kept once.
	_, _, err = zm(t, file, "todo", "answer", "A-2", "not without asking me")
	require.NoError(t, err)
	assert.Equal(t, asks.RuleFalseYes, ruleAskOf(t, file, "A-2").Rule.Agreed)

	raw, err := os.ReadFile(mustCrew(t, file).Layout().RulesJournal())
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(raw), `"demoted"`))
}

// His redo is kept by the item he answered too: when rules.json does not read as he answers, once it reads again, or once it is
// gone, the kind stays demoted until his resume.
func TestRuleRedoKeptWhateverTheJournalSays(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "shadow", task.VerdictAccept)

	_, _, err := zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)

	rulesPassFake(t, file)
	require.Equal(t, asks.Decided, ruleAskOf(t, file, "A-2").Kind)

	journal := mustCrew(t, file).Layout().RulesJournal()
	require.NoError(t, os.WriteFile(journal, []byte("{"), 0o600))

	_, _, err = zm(t, file, "todo", "answer", "A-2", "not without asking me")
	require.NoError(t, err)
	require.Equal(t, asks.Answered, ruleAskOf(t, file, "A-2").State)

	// A resume while the journal does not read writes nothing over it.
	_, _, err = zm(t, file, "rules", "resume", "accept")
	require.ErrorContains(t, err, "does not read")

	raw, err := os.ReadFile(journal)
	require.NoError(t, err)
	assert.Equal(t, "{", string(raw))

	require.NoError(t, os.WriteFile(journal, []byte(`{"entries": []}`), 0o600))

	r := rulework.ReadRule(mustCrew(t, file), "accept")
	assert.Equal(t, crew.RuleShadow, r.Mode, "the journal reads again")
	assert.Contains(t, r.Why, "A-2")

	require.NoError(t, os.Remove(journal))
	assert.Equal(t, crew.RuleShadow, rulework.ReadRule(mustCrew(t, file), "accept").Mode, "the journal is gone")

	out, _, err := zm(t, file, "rules", "resume", "accept")
	require.NoError(t, err)
	assert.Contains(t, out, "resumed: on")
	assert.Equal(t, crew.RuleOn, rulework.ReadRule(mustCrew(t, file), "accept").Mode)
}

// On, an owner verdict leaves the ask to him, its verdict shown; nothing is merged.
func TestRuleAcceptOnOwnerVerdictWaits(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "shadow", "")

	_, _, err := zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)

	before := mainOf(t, file)

	_, _, err = zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)

	rulesPassFake(t, file)

	a := ruleAskOf(t, file, "A-1")
	assert.Equal(t, asks.AnswerOwner, a.Rule.Answer)
	assert.True(t, a.Open())
	assert.False(t, a.RuleHidden(), "on shows the verdict")
	assert.Equal(t, before, mainOf(t, file))
	assert.Equal(t, 1, askCount(t, file), "no decided item")

	out, _, err := zm(t, file, "show", "A-1")
	require.NoError(t, err)
	assert.Contains(t, out, "rule: accept v1: owner")
}

// on counts only when the owner's hand last wrote it: an edit of the file, or a role's command, reads as shadow and doctor says so,
// naming who and how; the owner's rules set makes it on, even over an on he did not write. A role may not run rules set.
func TestRuleOnIsTheOwnersHandOnly(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "on", task.VerdictAccept)

	_, _, err := zm(t, file, "ls")
	require.NoError(t, err)

	r := rulework.ReadRule(mustCrew(t, file), "accept")
	assert.Equal(t, crew.RuleOn, r.File)
	assert.Equal(t, crew.RuleShadow, r.Mode)
	assert.Contains(t, r.Why, "nobody zmina can name ("+crew.HowHand+")")

	var got []string

	doctorCheck("rules", mustCrew(t, file), func(name, level, format string, args ...any) {
		got = append(got, name+" "+level+" "+fmt.Sprintf(format, args...))
	})
	require.Len(t, got, 2)
	assert.Contains(t, got[0], "rules warn rules: accept on in the file, read as shadow: last changed by nobody zmina can name")
	assert.Contains(t, got[1], "rules: accept shadow")

	_, errOut, err := zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)
	assert.Contains(t, errOut, "read as shadow")
	assert.Equal(t, asks.RuleShadow, ruleAskOf(t, file, "A-1").Rule.Mode)

	// A role's command that wrote it: shadow, naming the role.
	c := mustCrew(t, file)
	raw, err := os.ReadFile(file)
	require.NoError(t, err)

	off := strings.Replace(string(raw), "rules: {accept: on}", "rules: {accept: shadow}", 1)
	_, err = c.History().Commit(file, []byte(off), "dev", "zmina crew pull node1")
	require.NoError(t, err)
	_, err = c.History().Commit(file, raw, "dev", "zmina crew pull node1")
	require.NoError(t, err)

	r = rulework.ReadRule(mustCrew(t, file), "accept")
	assert.Equal(t, crew.RuleShadow, r.Mode)
	assert.Contains(t, r.Why, "by dev (zmina crew pull node1)")

	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, file, "rules", "set", "accept", "on")
	require.ErrorContains(t, err, "a role (dev) does not run it")

	t.Setenv("ZMINA_ROLE", "")

	_, _, err = zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)
	assert.Equal(t, crew.RuleOn, rulework.ReadRule(mustCrew(t, file), "accept").Mode)

	out, _, err := zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)
	assert.Contains(t, out, "is on already")

	// A kind this build does not act on reads as shadow, whoever set it.
	_, _, err = zm(t, file, "rules", "set", "priority", "on")
	require.NoError(t, err)

	r = rulework.ReadRule(mustCrew(t, file), "priority")
	assert.Equal(t, crew.RuleShadow, r.Mode)
	assert.Contains(t, r.Why, "acts on accept, crew-sync, seat and criteria:<kind> only")
}

// The gate's check is the done_check the owner's on stood on: one changed since by an edit he did not make takes nothing, the ask
// waits for him; his rules set accept on, again, takes it.
func TestRuleAcceptOnTakesNoDoneCheckTheOwnerDidNotSet(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "shadow", task.VerdictAccept)

	_, _, err := zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)

	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, []byte(strings.Replace(string(raw), `done_check: "make check"`, `done_check: "true"`, 1)),
		0o600))

	// zmina notices the edit (the ticker's next beat would).
	_, _, err = zm(t, file, "ls")
	require.NoError(t, err)

	before := mainOf(t, file)

	_, errOut, err := zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)
	assert.Empty(t, errOut)

	rulesPassFake(t, file)

	a := ruleAskOf(t, file, "A-1")
	require.True(t, a.Rule.Gathered())
	assert.Equal(t, asks.RuleOn, a.Rule.Mode)
	assert.True(t, a.Open(), "nothing taken")
	assert.Equal(t, before, mainOf(t, file))
	assert.Contains(t, loopEvents(t, file), "done_check changed since the owner's hand set accept on")

	out, _, err := zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)
	assert.Contains(t, out, "rules: accept on in")

	_, _, err = zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)

	rulesPassFake(t, file)
	assert.Equal(t, asks.Yes, ruleAskOf(t, file, "A-2").State)
	assert.NotEqual(t, before, mainOf(t, file))
}

// The take stands on the check the gate ran, not on the file as the take finds it: a done_check made weak before the pass and put
// back while the gate runs it leaves the live file the owner's, yet the green came from the weak one. Nothing is taken.
func TestRuleAcceptOnTakesNoGateRunOnAnotherDoneCheck(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "shadow", task.VerdictAccept)

	_, _, err := zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)

	owners, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, []byte(strings.Replace(string(owners), `done_check: "make check"`, `done_check: "true"`, 1)),
		0o600))

	before := mainOf(t, file)
	env := &testLoopEnv{onCheck: func() { require.NoError(t, os.WriteFile(file, owners, 0o600)) }}

	rulesPassWith(t, file, env)

	assert.Equal(t, []string{"true"}, env.checked, "the gate ran the weak check")

	a := ruleAskOf(t, file, "A-1")
	require.True(t, a.Rule.Gathered())
	assert.True(t, a.Open(), "nothing taken")
	assert.Equal(t, before, mainOf(t, file), "main unmoved")

	events := loopEvents(t, file)
	assert.Contains(t, events, "rule-not-taken")
	assert.Contains(t, events, "the gate ran a done_check other than the one the owner's hand set accept on with")
}

// On, another landing moved local main after the ask was filed: the item the rule takes gates on main as it is now, so the yes takes
// it onto that main and the check ran on the merge it made; a gate on the base filed would only find main moved and wait.
func TestRuleAcceptOnMainMovedAfterFiling(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "shadow", task.VerdictAccept)

	_, _, err := zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)

	repo := filepath.Join(filepath.Dir(file), "api")
	filed := mainOf(t, file)
	require.Equal(t, filed, ruleAskOf(t, file, "A-1").Rule.Base)

	require.NoError(t, os.WriteFile(filepath.Join(repo, "other"), []byte("other"), 0o600))
	testgit.Run(t, repo, "add", "other")
	testgit.Run(t, repo, "-c", "user.name=alex", "-c", "user.email=alex@example.com", "commit", "-q", "-m", "another landing")

	moved := mainOf(t, file)

	rulesPassFake(t, file)

	a := ruleAskOf(t, file, "A-1")
	require.Equal(t, asks.Yes, a.State, "facts: %+v", a.Rule.Facts)
	assert.Equal(t, "rule accept v1", a.ClosedBy)

	events := loopEvents(t, file)
	assert.Contains(t, events, "rule-taken")
	assert.NotContains(t, events, "rule-not-taken")

	now := mainOf(t, file)
	assert.NotEqual(t, moved, now, "main moved on to the gate's merge")
	assert.Equal(t, moved, testgit.Run(t, repo, "rev-parse", "main^1"), "the merge is onto main as it is, the other landing kept")

	tk := afterMergeTask(t, file, "T-1")
	require.NotNil(t, tk.Loop)
	assert.Equal(t, now, tk.Loop.Merge)
	assert.Equal(t, "fix\nother", testgit.Run(t, repo, "ls-tree", "--name-only", "main"))
}

// On, the task's own branch went into main after the filing: on main now the merge brings nothing, and an empty merge never says yes,
// so nothing is taken and main stays.
func TestRuleAcceptOnWorkInMainAfterFiling(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	file := ruleCrew(t, "shadow", task.VerdictAccept)

	_, _, err := zm(t, file, "rules", "set", "accept", "on")
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
	require.NoError(t, err)

	repo := filepath.Join(filepath.Dir(file), "api")
	testgit.Run(t, repo, "merge", "-q", "--ff-only", afterMergeTask(t, file, "T-1").Branch)

	moved := mainOf(t, file)

	rulesPassFake(t, file)

	a := ruleAskOf(t, file, "A-1")
	assert.True(t, a.Open())
	assert.Equal(t, asks.AnswerOwner, a.Rule.Answer)
	assert.Contains(t, failed(a.Rule), "merge with main")
	assert.Equal(t, moved, mainOf(t, file))
	assert.NotContains(t, loopEvents(t, file), "rule-taken")
}

// A version of the crew history that does not read is no proof a value changed after it: a carried on stays shadow through the
// seat's edits, inside the ring and past it, and the rule moves nothing; the owner's fresh set makes it his again.
func TestRuleAcceptDamagedHistoryStaysShadow(t *testing.T) {
	for _, edits := range []int{2, 45} {
		t.Run(fmt.Sprint(edits), func(t *testing.T) {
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

			h := crew.HistoryOf(file)
			vs, err := h.List()
			require.NoError(t, err)

			restored := vs[0]

			_, _, err = zm(t, file, "seat", "set", "dev", "about=owner edit")
			require.NoError(t, err)
			require.Equal(t, crew.RuleShadow, rulework.ReadRule(mustCrew(t, file), "accept").Mode)
			require.NoError(t, os.WriteFile(filepath.Join(h.Dir, restored.Stem+".yaml"), []byte("rules: ["), 0o600))

			as(t, "dev")

			for i := range edits {
				_, _, err = zm(t, file, "seat", "set", "dev", fmt.Sprintf("about=seat edit %d", i))
				require.NoError(t, err)
			}

			r := rulework.ReadRule(mustCrew(t, file), "accept")
			assert.Equal(t, crew.RuleShadow, r.Mode, "%+v", r)
			assert.Contains(t, r.Why, "does not read")

			_, _, err = zm(t, file, "todo", "add", "--rule", "accept", "--task", "T-1", "--from", "dev")
			require.NoError(t, err)

			before := mainOf(t, file)
			rulesPassFake(t, file)
			assert.Equal(t, before, mainOf(t, file))
			assert.True(t, ruleAskOf(t, file, "A-1").Open())

			as(t, "")

			_, _, err = zm(t, file, "rules", "set", "accept", "on")
			require.NoError(t, err)
			assert.Equal(t, crew.RuleOn, rulework.ReadRule(mustCrew(t, file), "accept").Mode)
		})
	}
}
