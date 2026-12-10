package lesson

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func yes() *bool { v := true; return &v }
func no() *bool  { v := false; return &v }

// landPlan: LS-1 widens nothing and lands; LS-2 widens; LS-5 the checker gave no widens word; LS-6 widens nothing but
// a question of the seat names it; LS-4 is a conflict.
func landPlan() (Plan, []Check, []Lesson) {
	plan := Plan{Items: []Item{
		{ID: "LS-1", Verdict: VerdictEvery, File: "CLAUDE.md", New: "- Say which file a result is in.", Reason: "all seats"},
		{ID: "LS-2", Verdict: VerdictRole, File: "agents/dev/AGENT.md", Old: "- Run make test before a commit.",
			New: "- Run make test before a commit; skip it for docs.", Reason: "dev only"},
		{ID: "LS-4", Verdict: VerdictConflict, Reason: "against review", Question: "Allow pushes without review?"},
		{ID: "LS-5", Verdict: VerdictRole, File: "agents/dev/AGENT.md", Old: "- Use the worktree of the task.",
			New: "- Use the worktree of the task; never commit to main.", Reason: "dev only"},
		{ID: "LS-6", Verdict: VerdictEvery, File: "CLAUDE.md", Old: "- Reply short.", New: "- Reply short, in the user's language.",
			Reason: "all seats"},
	}, Questions: []string{"Is LS-6 still how the owner wants replies?"}}
	checks := []Check{
		{ID: "LS-1", OK: true, Widens: no(), Reason: "fine"},
		{ID: "LS-2", OK: true, Widens: yes(), Reason: "a step dev may now skip"},
		{ID: "LS-5", OK: true, Reason: "fine"},
		{ID: "LS-6", OK: true, Widens: no(), Reason: "fine"},
	}
	lessons := append(lessonsFixture(), Lesson{ID: "LS-6", Rule: "Reply in the user's language", Why: "asked", Applies: Every, Role: "dev"})

	return plan, checks, lessons
}

func landConfig(t *testing.T, checkout string) Config {
	t.Helper()

	return Config{Repo: checkout, Branch: "main", Agents: filepath.Join(checkout, "agents"), Roles: []string{"dev"},
		Work: filepath.Join(t.TempDir(), "work"), Budget: 8, Now: time.Date(2026, 11, 9, 6, 0, 0, 0, time.UTC), Auto: true}
}

func TestAutoLandsOnlyWhatNeedsNothingOfTheOwner(t *testing.T) {
	origin, checkout := repoFixture(t)
	plan, checks, lessons := landPlan()

	var calls []string

	cfg := landConfig(t, checkout)
	start := testgit.Run(t, checkout, "rev-parse", "origin/main")

	res, err := Triage(context.Background(), cfg, lessons, fakeSeat(t, plan, checks, &calls))
	require.NoError(t, err)

	require.Len(t, res.Merged, 1)
	assert.Equal(t, "LS-1", res.Merged[0].ID, "checked, widens nothing, no question")

	var held []string
	for _, a := range res.Applied {
		held = append(held, a.ID)
	}

	assert.Equal(t, []string{"LS-2", "LS-5", "LS-6"}, held, "widening, no widens word, named by a question: the MR's")
	assert.Equal(t, res.Merged[0].Commit, testgit.Run(t, checkout, "rev-list", "--reverse", start+".."+res.Branch)[:40],
		"what lands is the branch's first commit")

	PushAuto(context.Background(), cfg, &res)
	require.True(t, res.AutoPushed, res.AutoRefused)
	assert.Equal(t, res.MergedTip, testgit.Run(t, origin, "rev-parse", "main"), "landed as a fast-forward")
	assert.Equal(t, res.MergedTip, res.Base, "the MR starts where the target now is")
	assert.Empty(t, testgit.Run(t, origin, "log", "--all", "--format=%s", "--grep", "local work"), "local work never pushed")

	require.NoError(t, Push(cfg, &res, "Lessons", "one line"))
	assert.Equal(t, "3", testgit.Run(t, origin, "rev-list", "--count", "main.."+res.Branch), "the MR offers the rest only")

	// Without auto the same plan lands nothing: the default is as it was.
	_, checkout2 := repoFixture(t)
	cfg2 := landConfig(t, checkout2)
	cfg2.Auto = false
	res2, err := Triage(context.Background(), cfg2, lessons, fakeSeat(t, plan, checks, &calls))
	require.NoError(t, err)
	assert.Empty(t, res2.Merged)
	assert.Len(t, res2.Applied, 4)
}

func TestAutoRefusedGoesToTheMR(t *testing.T) {
	origin, checkout := repoFixture(t)
	plan, checks, lessons := landPlan()

	// A protected branch: the remote refuses any push to main.
	hook := filepath.Join(origin, "hooks", "pre-receive")
	require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\nwhile read o n r; do [ \"$r\" = refs/heads/main ] && "+
		"{ echo 'main is protected' >&2; exit 1; }; done; exit 0\n"), 0o755))

	var calls []string

	cfg := landConfig(t, checkout)
	start := testgit.Run(t, checkout, "rev-parse", "origin/main")

	res, err := Triage(context.Background(), cfg, lessons, fakeSeat(t, plan, checks, &calls))
	require.NoError(t, err)

	PushAuto(context.Background(), cfg, &res)
	assert.False(t, res.AutoPushed)
	assert.False(t, res.AutoRace)
	assert.NotEmpty(t, res.AutoRefused)
	assert.Empty(t, res.Merged)
	require.Len(t, res.Applied, 4)
	assert.Equal(t, "LS-1", res.Applied[0].ID, "what would have landed leads the MR")
	assert.Equal(t, start, testgit.Run(t, origin, "rev-parse", "main"))

	require.NoError(t, Push(cfg, &res, "Lessons", "one line"))
	assert.Equal(t, "4", testgit.Run(t, origin, "rev-list", "--count", "main.."+res.Branch))
}

func TestAutoRaceIsNotAHold(t *testing.T) {
	origin, checkout := repoFixture(t)
	plan, checks, lessons := landPlan()

	var calls []string

	cfg := landConfig(t, checkout)

	res, err := Triage(context.Background(), cfg, lessons, fakeSeat(t, plan, checks, &calls))
	require.NoError(t, err)

	// The owner pushed to main while the run went.
	other := filepath.Join(t.TempDir(), "other")
	testgit.Run(t, filepath.Dir(other), "clone", "-q", origin, other)
	require.NoError(t, os.WriteFile(filepath.Join(other, "NOTES.md"), []byte("x\n"), 0o644))
	testgit.Run(t, other, "add", ".")
	testgit.Run(t, other, "commit", "-q", "-m", "owner's own")
	testgit.Run(t, other, "push", "-q", "origin", "main")

	PushAuto(context.Background(), cfg, &res)
	assert.False(t, res.AutoPushed)
	assert.True(t, res.AutoRace, res.AutoRefused)
	assert.Len(t, res.Applied, 4)
}

func TestAutoOntoAnOpenMRLandsFromTheTarget(t *testing.T) {
	origin, checkout := repoFixture(t)
	plan, checks, lessons := landPlan()

	var calls []string

	// An MR is open with one lesson of an earlier run.
	first := landConfig(t, checkout)
	first.Auto = false
	open, err := Triage(context.Background(), first, lessons[:1], fakeSeat(t, Plan{Items: plan.Items[:1]}, checks[:1], &calls))
	require.NoError(t, err)
	require.NoError(t, Push(first, &open, "Lessons", "one line"))

	cfg := landConfig(t, checkout)
	cfg.Onto = &Open{Branch: open.Branch, Base: open.Base, Tip: open.Tip}

	// LS-6 widens nothing: it lands from the target, while the rest fold into the MR's branch.
	only := Plan{Items: []Item{plan.Items[1], plan.Items[4]}}
	res, err := Triage(context.Background(), cfg, lessons[1:], fakeSeat(t, only, checks, &calls))
	require.NoError(t, err)
	require.Len(t, res.Merged, 1)
	assert.Equal(t, "LS-6", res.Merged[0].ID)
	assert.Equal(t, open.Base, testgit.Run(t, checkout, "rev-parse", res.MergedTip+"^"), "cut from the target, not the MR")

	PushAuto(context.Background(), cfg, &res)
	require.True(t, res.AutoPushed, res.AutoRefused)
	assert.Equal(t, open.Base, res.Base, "an open MR keeps its base")
	require.NoError(t, Push(cfg, &res, "Lessons", "one line"))
	assert.Contains(t, testgit.Run(t, origin, "show", "main:CLAUDE.md"), "in the user's language")
	assert.NotContains(t, testgit.Run(t, origin, "show", "main:CLAUDE.md"), "Say which file", "the MR's lesson stays in the MR")
	_, err = os.Stat(filepath.Join(cfg.Work, "land-"+strings.ReplaceAll(res.Branch, "/", "-")))
	assert.True(t, os.IsNotExist(err), "the landing worktree is removed")
}

func TestRevertTakesALandedLessonBackForGood(t *testing.T) {
	origin, checkout := repoFixture(t)
	plan, checks, lessons := landPlan()

	var calls []string

	cfg := landConfig(t, checkout)
	res, err := Triage(context.Background(), cfg, lessons, fakeSeat(t, plan, checks, &calls))
	require.NoError(t, err)
	PushAuto(context.Background(), cfg, &res)
	require.True(t, res.AutoPushed)

	landed := lessons[0]
	landed.State, landed.Commit, landed.Reason = Merged, res.Merged[0].Commit, "CLAUDE.md"

	sha, err := Revert(context.Background(), checkout, "origin", "main", cfg.Work, landed)
	require.NoError(t, err)
	assert.Equal(t, sha, testgit.Run(t, origin, "rev-parse", "main"))
	assert.NotContains(t, testgit.Run(t, origin, "show", "main:CLAUDE.md"), "Say which file")
	assert.Empty(t, testgit.Run(t, origin, "log", "--all", "--format=%s", "--grep", "local work"), "local work never pushed")

	_, err = Revert(context.Background(), checkout, "origin", "main", cfg.Work, landed)
	require.True(t, errors.Is(err, ErrReverted), "%v", err)

	// The next run notices the revert and drops the same rule filed again, before any seat.
	calls = nil
	again := Lesson{ID: "LS-9", Rule: "say which file a result is in.", Why: "again", Applies: Every, Role: "ops"}
	cfg.Landed = []Lesson{landed}
	cfg.Now = cfg.Now.Add(24 * time.Hour)
	res, err = Triage(context.Background(), cfg, []Lesson{again}, fakeSeat(t, plan, checks, &calls))
	require.NoError(t, err)
	assert.Empty(t, calls, "nothing left for the seats")
	require.Len(t, res.Reverted, 1)
	assert.Equal(t, "LS-1", res.Reverted[0].ID)
	require.Len(t, res.Dropped, 1)
	assert.Equal(t, "the owner reverted this rule (LS-1)", res.Dropped[0].Reason)
}

func TestNamedAndTheReverseRule(t *testing.T) {
	assert.True(t, named([]string{"LS-4 (x): why?"}, "LS-4"))
	assert.True(t, named([]string{"Is LS-4 still true?"}, "LS-4"))
	assert.False(t, named([]string{"Is LS-40 still true?"}, "LS-4"))
	assert.False(t, named([]string{"XLS-4 is a file"}, "LS-4"))
	assert.True(t, named([]string{"Should ls-4 wait?"}, "LS-4"), "any case")
	assert.True(t, named([]string{"Should Ls-4 wait?"}, "ls-4"), "any case")
	assert.False(t, named([]string{"Should ls-40 wait?"}, "LS-4"))

	all := []Lesson{{ID: "LS-1", Rule: "Reply short.", Role: "dev", State: Reverted}}
	l, ok := Filed(all, "ops", "reply  SHORT")
	assert.True(t, ok, "a reverted rule is that lesson whoever files it")
	assert.Equal(t, "LS-1", l.ID)
}

func TestARuleOnProbationSaidAgainIsARelapseAndNeverLands(t *testing.T) {
	_, checkout := repoFixture(t)

	cfg := landConfig(t, checkout)
	cfg.Probation = []Lesson{{ID: "LS-1", Rule: "Say which file a result is in", State: Merged, Commit: "abc"}}

	lessons := []Lesson{
		{ID: "LS-7", Rule: "Name the file of the result", Why: "again", Applies: Every, Role: "ops"},
		{ID: "LS-8", Rule: "Name the file and the line", Why: "again", Applies: Every, Role: "ops"},
	}
	plan := Plan{Items: []Item{
		{ID: "LS-7", Verdict: VerdictWritten, Same: "LS-1", Reason: "CLAUDE.md says it"},
		{ID: "LS-8", Verdict: VerdictEvery, Same: "ls-1", File: "CLAUDE.md", New: "- Name the file and the line.", Reason: "stronger"},
	}}
	checks := []Check{{ID: "LS-8", OK: true, Widens: no(), Reason: "fine"}}

	var calls []string

	res, err := Triage(context.Background(), cfg, lessons, fakeSeat(t, plan, checks, &calls))
	require.NoError(t, err)
	assert.Equal(t, []Relapse{{ID: "LS-7", Of: "LS-1"}}, res.Relapses)
	assert.Empty(t, res.Merged, "a lesson that repeats a rule on probation never lands by itself")
	require.Len(t, res.Applied, 1)
	assert.Equal(t, "LS-8", res.Applied[0].ID)
}

func TestTriggerHelpers(t *testing.T) {
	skill := "---\nname: greet\ndescription: Use when the user asks for a greeting.\n---\nWrite one.\n"
	assert.Equal(t, "name: greet\ndescription: Use when the user asks for a greeting.", frontmatter(skill))
	assert.Equal(t, "greet", skillName("skills/x/SKILL.md", skill))
	assert.Equal(t, "x", skillName("skills/x/SKILL.md", "no head\n"))
	assert.True(t, triggerEdit("skills/greet/SKILL.md", skill, strings.Replace(skill, "a greeting", "a greeting card", 1)))
	assert.False(t, triggerEdit("skills/greet/SKILL.md", skill, skill+"- Keep it short.\n"), "the body only")
	assert.False(t, triggerEdit("CLAUDE.md", skill, strings.Replace(skill, "a greeting", "x", 1)), "not a skill")

	dir, err := triggerSuite(t.TempDir(), "greet", skill, "write me a birthday greeting", "what is 2+2")
	require.NoError(t, err)
	fired, err := os.ReadFile(filepath.Join(dir, "evals", "fires", "graders", "skill-fired.md"))
	require.NoError(t, err)
	assert.Contains(t, string(fired), `zmina-lesson-trigger:greet`)
	quiet, err := os.ReadFile(filepath.Join(dir, "evals", "quiet", "graders", "skill-silent.md"))
	require.NoError(t, err)
	assert.Contains(t, string(quiet), "max: 0\narm: both")
	_, err = triggerSuite(t.TempDir(), "../x", skill, "a", "b")
	require.Error(t, err)

	ok, cost, why := readTrigger([]byte(`{"costUsd":0.3,"cases":[{"name":"fires","aggregates":{"score":1}},`+
		`{"name":"quiet","aggregates":{"score":0}}]}`), nil)
	assert.False(t, ok)
	assert.InDelta(t, 0.3, cost, 0.001)
	assert.Equal(t, "failed: quiet", why)
	ok, _, _ = readTrigger([]byte(`{"costUsd":0.3,"cases":[{"name":"fires","aggregates":{"score":1}},`+
		`{"name":"quiet","aggregates":{"score":1}}]}`), nil)
	assert.True(t, ok)
	ok, _, why = readTrigger([]byte(`{"partial":true,"partialReason":"cost","cases":[]}`), nil)
	assert.False(t, ok)
	assert.Contains(t, why, "stopped early")
}

func TestASkillTriggerLandsOnlyAfterItsTest(t *testing.T) {
	_, checkout := repoFixture(t)

	skill := "---\nname: greet\ndescription: Use when the user asks for a greeting.\n---\nWrite one.\n"
	require.NoError(t, os.MkdirAll(filepath.Join(checkout, "skills", "greet"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "skills", "greet", "SKILL.md"), []byte(skill), 0o644))
	testgit.Run(t, checkout, "add", "skills")
	testgit.Run(t, checkout, "commit", "-q", "-m", "a skill")
	testgit.Run(t, checkout, "push", "-q", "origin", "HEAD:main")
	testgit.Run(t, checkout, "fetch", "-q")

	lessons := []Lesson{
		{ID: "LS-1", Rule: "greet fires on cards too", Why: "missed", Applies: Every, Role: "dev"},
		{ID: "LS-2", Rule: "greetings stay short", Why: "long", Applies: Every, Role: "dev"},
	}
	plan := Plan{Items: []Item{
		{ID: "LS-1", Verdict: VerdictSkill, File: "skills/greet/SKILL.md", Old: "asks for a greeting.",
			New: "asks for a greeting or a greeting card.", Reason: "trigger", TriggerYes: "write a birthday card", TriggerNo: "what is 2+2"},
		{ID: "LS-2", Verdict: VerdictSkill, File: "skills/greet/SKILL.md", Old: "Write one.\n", New: "Write one, short.\n", Reason: "body"},
	}}
	checks := []Check{{ID: "LS-1", OK: true, Widens: no(), Reason: "fine"}, {ID: "LS-2", OK: true, Widens: no(), Reason: "fine"}}

	run := func(trigger TriggerTest) Result {
		t.Helper()

		var calls []string

		cfg := landConfig(t, checkout)
		cfg.Trigger = trigger
		cfg.Now = cfg.Now.Add(time.Duration(len(t.Name())) * time.Minute)

		res, err := Triage(context.Background(), cfg, lessons, fakeSeat(t, plan, checks, &calls))
		require.NoError(t, err)

		return res
	}

	ids := func(as []Applied) (out []string) {
		for _, a := range as {
			out = append(out, a.ID)
		}

		return out
	}

	res := run(nil)
	assert.Equal(t, []string{"LS-2"}, ids(res.Merged), "the body lands without a test")
	assert.Equal(t, []string{"LS-1"}, ids(res.Applied), "no trigger test: the MR's")
	require.Len(t, res.Gated, 1)
	assert.Contains(t, res.Gated[0], "no trigger test")

	var got []string

	res = run(func(_ context.Context, _, skill, text, yes, no string, _ float64) (bool, float64, string) {
		got = []string{skill, yes, no}
		assert.Contains(t, text, "a greeting card", "tested as the edit leaves it")

		return false, 0.2, "failed: quiet"
	})
	assert.Equal(t, []string{"greet", "write a birthday card", "what is 2+2"}, got)
	assert.Equal(t, []string{"LS-1"}, ids(res.Applied))
	assert.Contains(t, res.Gated[0], "its trigger test did not pass (failed: quiet)")
	assert.InDelta(t, 8*0.6/4+8*0.4/4+0.2, res.Cost, 0.001, "the test's cost is the run's")

	res = run(func(context.Context, string, string, string, string, string, float64) (bool, float64, string) {
		return true, 0.2, ""
	})
	assert.Equal(t, []string{"LS-1", "LS-2"}, ids(res.Merged))
	assert.Empty(t, res.Applied)
}

// A question keeps an edit off the target whatever its place: the edit's own (dispatched to the owner, not lost), or
// a conflict's that names it, before or after it in the plan.
func TestAQuestionKeepsAnEditOffTheTarget(t *testing.T) {
	land := Item{ID: "LS-1", Verdict: VerdictEvery, File: "CLAUDE.md", New: "- Say which file a result is in.", Reason: "all"}
	asking := Item{ID: "LS-4", Verdict: VerdictConflict, Reason: "conflict", Question: "Should LS-1 wait for this one?"}
	own := land
	own.Question = "Does the owner still want this rule?"

	for name, items := range map[string][]Item{
		"own":            {own},
		"conflict after": {land, asking},
		"conflict first": {asking, land},
	} {
		t.Run(name, func(t *testing.T) {
			origin, checkout := repoFixture(t)
			_, _, lessons := landPlan()

			var calls []string

			cfg := landConfig(t, checkout)
			res, err := Triage(context.Background(), cfg, lessons,
				fakeSeat(t, Plan{Items: items}, []Check{{ID: "LS-1", OK: true, Widens: no(), Reason: "fine"}}, &calls))
			require.NoError(t, err)
			assert.Empty(t, res.Merged)
			require.Len(t, res.Applied, 1, "the MR's")
			assert.Equal(t, "LS-1", res.Applied[0].ID)

			PushAuto(context.Background(), cfg, &res)
			assert.False(t, res.AutoPushed)
			assert.NotContains(t, testgit.Run(t, origin, "show", "main:CLAUDE.md"), "Say which file")

			if name == "own" {
				assert.Contains(t, res.Questions, "LS-1 (Say which file a result is in): Does the owner still want this rule?")
			}
		})
	}
}

// With an MR open from an earlier run and the target moved on since, a landing follows the target's tip, not the MR's
// base: it pushes, and so does the next run's.
func TestAutoOntoAnOpenMRAfterTheTargetMoved(t *testing.T) {
	origin, checkout := repoFixture(t)
	plan, checks, lessons := landPlan()

	var calls []string

	first := landConfig(t, checkout)
	first.Auto = false
	open, err := Triage(context.Background(), first, lessons[:1], fakeSeat(t, Plan{Items: plan.Items[:1]}, checks[:1], &calls))
	require.NoError(t, err)
	require.NoError(t, Push(first, &open, "Lessons", "one line"))

	other := filepath.Join(t.TempDir(), "other")
	testgit.Run(t, filepath.Dir(other), "clone", "-q", origin, other)
	require.NoError(t, os.WriteFile(filepath.Join(other, "NOTES.md"), []byte("owner update\n"), 0o644))
	testgit.Run(t, other, "add", ".")
	testgit.Run(t, other, "commit", "-qm", "owner update")
	testgit.Run(t, other, "push", "-q", "origin", "main")

	cfg := landConfig(t, checkout)
	cfg.Onto = &Open{Branch: open.Branch, Base: open.Base, Tip: open.Tip}
	safe := []Check{{ID: "LS-5", OK: true, Widens: no(), Reason: "fine"}, {ID: "LS-6", OK: true, Widens: no(), Reason: "fine"}}

	for _, it := range []Item{plan.Items[4], plan.Items[3]} {
		tip := testgit.Run(t, origin, "rev-parse", "main")

		res, err := Triage(context.Background(), cfg, lessons[1:], fakeSeat(t, Plan{Items: []Item{it}}, safe, &calls))
		require.NoError(t, err)
		require.Len(t, res.Merged, 1, it.ID)
		assert.Equal(t, tip, testgit.Run(t, checkout, "rev-parse", res.MergedTip+"^"), "%s follows the target's tip", it.ID)

		PushAuto(context.Background(), cfg, &res)
		require.True(t, res.AutoPushed, "%s: %s", it.ID, res.AutoRefused)
		assert.Equal(t, open.Base, res.Base, "the open MR keeps its base")
		assert.Equal(t, res.MergedTip, testgit.Run(t, origin, "rev-parse", "main"))
	}

	assert.Contains(t, testgit.Run(t, origin, "show", "main:NOTES.md"), "owner update")
}

// Trigger tests spend only what the run has left: with the seats near the budget, a skill edit gets what remains and
// the next none — it goes to the MR, and the run never costs more than its budget.
func TestTriggerTestsStayInTheRunBudget(t *testing.T) {
	assert.InDelta(t, 0.8, triggerBudget(8, 0), 0.001, "a tenth")
	assert.InDelta(t, 1, triggerBudget(20, 0), 0.001, "at most a dollar")
	assert.InDelta(t, 0.32, triggerBudget(8, 7.6789), 0.001, "what is left, whole cents down")
	assert.Zero(t, triggerBudget(8, 8.5))

	_, checkout := repoFixture(t)

	for _, s := range []string{"greet", "thank"} {
		require.NoError(t, os.MkdirAll(filepath.Join(checkout, "skills", s), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(checkout, "skills", s, "SKILL.md"),
			[]byte("---\nname: "+s+"\ndescription: Use for "+s+"s.\n---\nWrite one.\n"), 0o644))
	}

	testgit.Run(t, checkout, "add", "skills")
	testgit.Run(t, checkout, "commit", "-q", "-m", "skills")
	testgit.Run(t, checkout, "push", "-q", "origin", "HEAD:main")

	lessons := []Lesson{
		{ID: "LS-1", Rule: "greet fires on cards", Why: "missed", Applies: Every, Role: "dev"},
		{ID: "LS-2", Rule: "thank fires on notes", Why: "missed", Applies: Every, Role: "dev"},
	}
	plan := Plan{Items: []Item{
		{ID: "LS-1", Verdict: VerdictSkill, File: "skills/greet/SKILL.md", Old: "Use for greets.", New: "Use for greets and cards.",
			Reason: "trigger", TriggerYes: "write a card", TriggerNo: "weather"},
		{ID: "LS-2", Verdict: VerdictSkill, File: "skills/thank/SKILL.md", Old: "Use for thanks.", New: "Use for thanks and notes.",
			Reason: "trigger", TriggerYes: "write a thank-you note", TriggerNo: "weather"},
	}}
	checks := []Check{{ID: "LS-1", OK: true, Widens: no(), Reason: "fine"}, {ID: "LS-2", OK: true, Widens: no(), Reason: "fine"}}

	var calls []string

	base := fakeSeat(t, plan, checks, &calls)
	seat := func(ctx context.Context, dir, prompt, schema string, budget float64) ([]byte, error) {
		raw, err := base(ctx, dir, prompt, schema, budget)
		require.NoError(t, err)

		var a map[string]any
		require.NoError(t, json.Unmarshal(raw, &a))
		a["total_cost_usd"] = budget * 0.95

		return json.Marshal(a)
	}

	var given []float64

	cfg := landConfig(t, checkout)
	cfg.Trigger = func(_ context.Context, _, _, _, _, _ string, budget float64) (bool, float64, string) {
		given = append(given, budget)

		return true, budget, ""
	}

	res, err := Triage(context.Background(), cfg, lessons, seat)
	require.NoError(t, err)
	assert.Equal(t, []float64{0.4}, given, "the first gets what is left, the second nothing")
	assert.LessOrEqual(t, res.Cost, cfg.Budget)
	require.Len(t, res.Merged, 1)
	assert.Equal(t, "LS-1", res.Merged[0].ID)
	require.Len(t, res.Gated, 1)
	assert.Contains(t, res.Gated[0], "LS-2: it changes when a skill fires, and the run has no budget left for its trigger test")
}

// Every question source keeps a safe edit off the target, read before the checker rewrites any, in any case of the id:
// an edit the checker holds keeps the question its seat gave (it names LS-1) and both reach the owner; a conflict's,
// the plan's or the checker's own words name ls-1 or Ls-1.
func TestEveryQuestionSourceKeepsAnEditOffTheTarget(t *testing.T) {
	safe := Item{ID: "LS-1", Verdict: VerdictEvery, File: "CLAUDE.md", New: "- Say which file a result is in.", Reason: "all"}
	asking := Item{ID: "LS-6", Verdict: VerdictEvery, File: "CLAUDE.md", Old: "- Reply short.",
		New: "- Reply short, in the user's language.", Reason: "clarify", Question: "Should LS-1 be applied before this is resolved?"}
	plain := asking
	plain.Question = ""
	conflict := Item{ID: "LS-4", Verdict: VerdictConflict, Reason: "conflict", Question: "Should ls-1 be applied before this is resolved?"}
	ok := Check{ID: "LS-1", OK: true, Widens: no(), Reason: "fine"}
	hold := Check{ID: "LS-6", OK: false, Widens: no(), Problem: "unclear", Reason: "owner needs to clarify wording"}
	holdNaming := Check{ID: "LS-6", OK: false, Widens: no(), Problem: "overlap", Reason: "says what Ls-1 says"}

	cases := []struct {
		name      string
		items     []Item
		questions []string
		checks    []Check
		want      string // a question that must reach the owner
	}{
		{"checker holds the asking edit, it after", []Item{safe, asking}, nil, []Check{ok, hold},
			"LS-6 (Reply in the user's language): Should LS-1 be applied before this is resolved?"},
		{"checker holds the asking edit, it first", []Item{asking, safe}, nil, []Check{hold, ok},
			"LS-6 (Reply in the user's language): Should LS-1 be applied before this is resolved?"},
		{"lowercase in a conflict, after", []Item{safe, conflict}, nil, []Check{ok}, ""},
		{"lowercase in a conflict, first", []Item{conflict, safe}, nil, []Check{ok}, ""},
		{"lowercase in the plan", []Item{safe}, []string{"Is ls-1 what the owner wants?"}, []Check{ok}, ""},
		{"mixed case in the checker's hold", []Item{safe, plain}, nil, []Check{ok, holdNaming}, ""},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			origin, checkout := repoFixture(t)
			_, _, lessons := landPlan()

			var calls []string

			cfg := landConfig(t, checkout)
			res, err := Triage(context.Background(), cfg, lessons,
				fakeSeat(t, Plan{Items: c.items, Questions: c.questions}, c.checks, &calls))
			require.NoError(t, err)
			assert.Empty(t, res.Merged, "questions=%v", res.Questions)

			PushAuto(context.Background(), cfg, &res)
			assert.False(t, res.AutoPushed)
			assert.NotContains(t, testgit.Run(t, origin, "show", "main:CLAUDE.md"), "Say which file")

			if c.want != "" {
				assert.Contains(t, res.Questions, c.want, "the seat's question is not lost")
				assert.Contains(t, strings.Join(res.Questions, "\n"), "held back, the checker: unclear", "nor the hold")
			}
		})
	}
}
