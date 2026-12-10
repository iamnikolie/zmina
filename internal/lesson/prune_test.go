package lesson

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pruneFixture is repoFixture with four lessons merged on origin, one commit each, and a fifth whose line was edited
// away since; plus a script the stale rule's evidence points at.
func pruneFixture(t *testing.T) (origin, checkout string) {
	t.Helper()

	origin, checkout = repoFixture(t)
	testgit.Run(t, checkout, "reset", "-q", "--hard", "origin/main")

	lesson := func(id, file, add, why string) {
		full := filepath.Join(checkout, file)
		raw, err := os.ReadFile(full)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(full, append(raw, []byte(add+"\n")...), 0o644))
		testgit.Run(t, checkout, "commit", "-q", "-am", "A rule\n\nWhy: "+why+"\nFrom: dev\nLesson: "+id)
	}

	lesson("LS-1", "CLAUDE.md", "- Run tools/old.sh before a release.", "the release broke")
	lesson("LS-2", "CLAUDE.md", "- Keep replies short.", "the owner reads on a phone")
	lesson("LS-3", "agents/dev/AGENT.md", "- Name the worktree in a result.", "the owner looked twice")
	lesson("LS-4", "agents/dev/AGENT.md", "- Push straight to main.", "faster")
	lesson("LS-5", "CLAUDE.md", "- A rule edited away.", "once")

	raw, err := os.ReadFile(filepath.Join(checkout, "CLAUDE.md"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "CLAUDE.md"),
		[]byte(strings.Replace(string(raw), "- A rule edited away.\n", "", 1)), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(checkout, "tools"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "tools", "README.md"), []byte("old.sh is gone; make release does it.\n"), 0o644))
	testgit.Run(t, checkout, "add", ".")
	testgit.Run(t, checkout, "commit", "-q", "-m", "tidy by hand")
	testgit.Run(t, checkout, "push", "-q", "origin", "main")

	return origin, checkout
}

func pruneSeat(t *testing.T, plan PrunePlan, checks []Check, prompts *[]string) Seat {
	t.Helper()

	return func(_ context.Context, _, prompt, schema string, budget float64) ([]byte, error) {
		*prompts = append(*prompts, prompt)

		var structured any = plan
		if schema == PruneCheckSchema {
			structured = map[string]any{"checks": checks}
		}

		raw, err := json.Marshal(structured)
		require.NoError(t, err)

		return json.Marshal(map[string]any{"subtype": "success", "total_cost_usd": budget / 4,
			"structured_output": json.RawMessage(raw)})
	}
}

func pruneConfig(t *testing.T, checkout string) Config {
	t.Helper()

	return Config{Repo: checkout, Branch: "main", Agents: filepath.Join(checkout, "agents"), Roles: []string{"dev"},
		Work: filepath.Join(t.TempDir(), "work"), Budget: 8, Now: time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)}
}

func TestLessonRulesAreTheLinesTheFilesStillHave(t *testing.T) {
	_, checkout := pruneFixture(t)

	rules, err := LessonRules(checkout, "origin/main", allowlist(pruneConfig(t, checkout)))
	require.NoError(t, err)

	var ids []string
	for _, r := range rules {
		ids = append(ids, r.ID+" "+r.File+" "+r.Text)
	}

	assert.ElementsMatch(t, []string{
		"LS-1 CLAUDE.md - Run tools/old.sh before a release.",
		"LS-2 CLAUDE.md - Keep replies short.",
		"LS-3 agents/dev/AGENT.md - Name the worktree in a result.",
		"LS-4 agents/dev/AGENT.md - Push straight to main.",
	}, ids, "LS-5's line is gone: it is no rule any more")
	assert.Equal(t, "the release broke", rules[len(rules)-1].Why)

	picked := pick(rules, PruneOptions{Max: 2, Reviewed: map[string]time.Time{"LS-1": time.Now()}})
	assert.Equal(t, []string{"LS-2", "LS-3"}, []string{picked[0].ID, picked[1].ID}, "never read first, then the oldest")
}

func TestPruneCommitsCheckedRemovalsOneARule(t *testing.T) {
	origin, checkout := pruneFixture(t)

	plan := PrunePlan{Rules: []RuleVerdict{
		{ID: "LS-1", Verdict: PruneStale, EvidencePath: "tools/README.md", Evidence: "old.sh is gone",
			Edits: []Edit{{File: "CLAUDE.md", Old: "- Run tools/old.sh before a release.\n", New: ""}}, Reason: "the script is gone"},
		{ID: "ls-2", Verdict: PruneMerge, With: "- Reply short.", Evidence: "CLAUDE.md says it",
			Edits: []Edit{{File: "CLAUDE.md", Old: "- Keep replies short.\n", New: ""}}, Reason: "said already"},
		{ID: "LS-3", Verdict: PruneKeep, Reason: "holds"},
		{ID: "LS-4", Verdict: PruneContradicts, With: "- Use the worktree of the task.", Evidence: "newer",
			Edits: []Edit{{File: "agents/dev/AGENT.md", Old: "- Push straight to main.\n", New: ""}}, Reason: "against"},
		{ID: "LS-9", Verdict: PruneStale, Evidence: "not given", Reason: "a rule it was not given"},
	}}
	checks := []Check{{ID: "LS-1", OK: true, Reason: "fine"}, {ID: "LS-2", OK: true, Reason: "fine"},
		{ID: "LS-4", OK: false, Problem: "not-contradictory", Reason: "they speak of different things"}}

	var prompts []string

	res, err := PruneRules(context.Background(), pruneConfig(t, checkout), PruneOptions{Max: 60}, pruneSeat(t, plan, checks, &prompts))
	require.NoError(t, err)
	require.Len(t, prompts, 2, "the seat, then the checker")
	assert.Contains(t, prompts[0], `"id": "LS-1"`)
	assert.NotContains(t, prompts[0], "H-<n>", "hand-written rules only when asked for")

	assert.Equal(t, "lessons/prune-2026-11-30", res.Branch)
	assert.Equal(t, 4, res.Rules)
	assert.ElementsMatch(t, []string{"LS-1", "LS-2", "LS-3", "LS-4"}, res.Reviewed)
	assert.Equal(t, []string{"LS-3"}, res.Kept)
	require.Len(t, res.Pruned, 2)
	assert.Equal(t, "LS-1", res.Pruned[0].ID)
	assert.Equal(t, "old.sh is gone (tools/README.md)", res.Pruned[0].Evidence)
	require.Len(t, res.Held, 1)
	assert.Contains(t, res.Held[0], "LS-4 (contradicts")
	assert.Contains(t, res.Held[0], "held back, the checker: not-contradictory")

	require.Len(t, res.Sizes, 1)
	assert.Equal(t, "CLAUDE.md", res.Sizes[0].File)
	assert.Equal(t, int64(len("- Run tools/old.sh before a release.\n- Keep replies short.\n")), res.Saved())

	msg := testgit.Run(t, checkout, "show", "-s", "--format=%B", res.Pruned[0].Commit)
	assert.Contains(t, msg, "Prune LS-1 (stale)")
	assert.Contains(t, msg, "Evidence: old.sh is gone (tools/README.md)")
	assert.Contains(t, msg, "\nPrune: LS-1")
	assert.Contains(t, testgit.Run(t, checkout, "show", "-s", "--format=%B", res.Pruned[1].Commit), "With: - Reply short.")

	assert.Equal(t, "# Rules\n\n- Reply short.", testgit.Run(t, checkout, "show", res.Branch+":CLAUDE.md"))
	assert.Equal(t, testgit.Run(t, checkout, "rev-parse", "origin/main"), testgit.Run(t, checkout, "rev-parse", "main"), "the checkout is untouched")

	require.NoError(t, PushPrune(pruneConfig(t, checkout), &res, "Prune", "two rules"))
	assert.True(t, res.Pushed)
	assert.Equal(t, res.Tip, testgit.Run(t, origin, "rev-parse", res.Branch))

	// Merged by squash on the forge: the lines it took out are gone from main, and the pass knows it.
	other := filepath.Join(t.TempDir(), "other")
	testgit.Run(t, filepath.Dir(other), "clone", "-q", origin, other)
	testgit.Run(t, other, "merge", "-q", "--squash", "origin/"+res.Branch)
	testgit.Run(t, other, "commit", "-q", "-m", "Pruned rules")
	testgit.Run(t, other, "push", "-q", "origin", "main")

	done, merged, err := FinishedPrune(checkout, "origin", res.Branch, "main", res.Base, res.Tip, []string{"LS-1", "LS-2"})
	require.NoError(t, err)
	assert.True(t, done)
	assert.True(t, merged)
}

// A rule zmina landed is on probation: the pass does not read it, and no verdict on another rule takes its lines.
func TestPruneLeavesRulesOnProbation(t *testing.T) {
	_, checkout := pruneFixture(t)

	rule := "- Run tools/old.sh before a release."
	hand := HandID("CLAUDE.md", rule)

	plan := PrunePlan{Rules: []RuleVerdict{
		{ID: "LS-1", Verdict: PruneStale, EvidencePath: "tools/README.md", Evidence: "old.sh is gone",
			Edits: []Edit{{File: "CLAUDE.md", Old: rule + "\n", New: ""}}, Reason: "the script is gone"},
		{ID: "H-1", File: "CLAUDE.md", Rule: rule, Verdict: PruneStale, EvidencePath: "tools/README.md",
			Evidence: "old.sh is gone", Edits: []Edit{{File: "CLAUDE.md", Old: rule + "\n", New: ""}}, Reason: "gone"},
		// Part of the line only: the rule changes all the same.
		{ID: "H-2", File: "CLAUDE.md", Rule: "Run tools/old.sh before a release.", Verdict: PruneStale,
			EvidencePath: "tools/README.md", Evidence: "old.sh is gone",
			Edits: []Edit{{File: "CLAUDE.md", Old: "tools/old.sh ", New: ""}}, Reason: "gone"},
		{ID: "LS-2", Verdict: PruneMerge, With: "- Reply short.", Evidence: "CLAUDE.md says it",
			Edits: []Edit{{File: "CLAUDE.md", Old: "- Keep replies short.\n", New: ""}}, Reason: "said already"},
	}}
	part := HandID("CLAUDE.md", "Run tools/old.sh before a release.")
	checks := []Check{{ID: "LS-1", OK: true}, {ID: hand, OK: true}, {ID: part, OK: true}, {ID: "LS-2", OK: true}}

	cfg := pruneConfig(t, checkout)
	cfg.Probation = []Lesson{{ID: "LS-1", State: Merged, Commit: "abc", Landed: cfg.Now.Add(-time.Hour)}}

	var prompts []string

	res, err := PruneRules(context.Background(), cfg, PruneOptions{Max: 60, Hand: true}, pruneSeat(t, plan, checks, &prompts))
	require.NoError(t, err)
	assert.NotContains(t, prompts[0], `"id": "LS-1"`, "a rule on probation is not given to the seat")
	assert.Equal(t, 4, res.Rules)
	assert.Equal(t, 3, res.Read)
	assert.Equal(t, 1, res.Trial)
	assert.NotContains(t, res.Reviewed, "LS-1")

	require.Len(t, res.Pruned, 1)
	assert.Equal(t, "LS-2", res.Pruned[0].ID)
	require.Len(t, res.Held, 2, "the hand-written verdicts on LS-1's line, whole or in part")
	assert.Contains(t, res.Held[0], "not applied, it changes LS-1, on probation")
	assert.Contains(t, res.Held[1], "not applied, it changes LS-1, on probation")
	assert.Contains(t, testgit.Run(t, checkout, "show", res.Branch+":CLAUDE.md"), rule)
}

func TestPruneNeverRunsTheSeatWithNothingToRead(t *testing.T) {
	_, checkout := repoFixture(t)

	var prompts []string

	res, err := PruneRules(context.Background(), pruneConfig(t, checkout), PruneOptions{}, pruneSeat(t, PrunePlan{}, nil, &prompts))
	require.NoError(t, err)
	assert.Empty(t, prompts, "no lesson rule and no hand-written ones asked for")
	assert.Empty(t, res.Pruned)
}

func TestPruneHandWrittenRules(t *testing.T) {
	_, checkout := pruneFixture(t)

	plan := PrunePlan{Rules: []RuleVerdict{
		{ID: "H-1", Verdict: PruneMerge, File: "agents/dev/AGENT.md", Rule: "- Run make test before a commit.",
			With: "- Reply short.", Evidence: "x", Edits: []Edit{{File: "agents/dev/AGENT.md", Old: "- Run make test before a commit.\n"}},
			Reason: "a test merge"},
	}}
	checks := []Check{{ID: HandID("agents/dev/AGENT.md", "- Run make test before a commit."), OK: true, Reason: "fine"}}

	var prompts []string

	res, err := PruneRules(context.Background(), pruneConfig(t, checkout), PruneOptions{Hand: true, Max: 1},
		pruneSeat(t, plan, checks, &prompts))
	require.NoError(t, err)
	assert.Contains(t, prompts[0], "H-<n>")
	require.Len(t, res.Pruned, 1, res.Held)
	assert.Equal(t, HandID("agents/dev/AGENT.md", "- Run make test before a commit."), res.Pruned[0].ID)
	assert.Contains(t, res.Reviewed, res.Pruned[0].ID)
}

func TestApplyPruneChecks(t *testing.T) {
	_, checkout := pruneFixture(t)
	cfg := pruneConfig(t, checkout)
	patterns := allowlist(cfg)

	wt := filepath.Join(t.TempDir(), "wt")
	testgit.Run(t, checkout, "worktree", "add", "-q", "-b", "lessons/prune-test", wt, "origin/main")

	rule := Rule{ID: "LS-2", File: "CLAUDE.md", Text: "- Keep replies short.", Commit: "x"}
	gone := Edit{File: "CLAUDE.md", Old: "- Keep replies short.\n"}

	for name, c := range map[string]struct {
		v   RuleVerdict
		why string
	}{
		"keep removes nothing":  {RuleVerdict{Verdict: PruneKeep}, "not a verdict that removes"},
		"no evidence":           {RuleVerdict{Verdict: PruneMerge, With: "- Reply short.", Edits: []Edit{gone}}, "no evidence"},
		"stale without a path":  {RuleVerdict{Verdict: PruneStale, Evidence: "x", EvidencePath: "../etc/passwd", Edits: []Edit{gone}}, "not a path in the repository"},
		"stale, path not there": {RuleVerdict{Verdict: PruneStale, Evidence: "x", EvidencePath: "nowhere.md", Edits: []Edit{gone}}, "not a path in the repository"},
		"merge with no such rule": {RuleVerdict{Verdict: PruneMerge, Evidence: "x", With: "- Something nobody wrote.", Edits: []Edit{gone}},
			"is not in the instruction files"},
		"a file it may not change": {RuleVerdict{Verdict: PruneMerge, Evidence: "x", With: "- Reply short.",
			Edits: []Edit{{File: "Makefile", Old: "all:"}}}, "not an instruction file"},
		"grows the file": {RuleVerdict{Verdict: PruneMerge, Evidence: "x", With: "- Reply short.",
			Edits: []Edit{{File: "CLAUDE.md", Old: "- Keep replies short.", New: "- Keep replies short, very short, always."}}}, "do not make the files shorter"},
		"leaves the rule": {RuleVerdict{Verdict: PruneMerge, Evidence: "x", With: "- Reply short.",
			Edits: []Edit{{File: "CLAUDE.md", Old: "- Reply short.\n"}}}, "do not take the rule out"},
		"takes out the other rule too": {RuleVerdict{Verdict: PruneMerge, Evidence: "x", With: "Keep replies",
			Edits: []Edit{gone}}, "take out the rule it names too"},
		"three edits": {RuleVerdict{Verdict: PruneMerge, Evidence: "x", With: "- Reply short.", Edits: []Edit{gone, gone, gone}}, "makes 3 edits"},
		"a secret in the new text": {RuleVerdict{Verdict: PruneMerge, Evidence: "x", With: "- Reply short.",
			Edits: []Edit{gone, {File: "CLAUDE.md", Old: "- Reply short.", New: "- glpat-abcdefghijklmnopqrst"}}}, "carries"},
	} {
		sha, _, why := applyPrune(wt, c.v, rule, patterns, nil)
		assert.Empty(t, sha, name)
		assert.Contains(t, why, c.why, name)
	}

	assert.Equal(t, testgit.Run(t, checkout, "rev-parse", "origin/main"), testgit.Run(t, wt, "rev-parse", "HEAD"), "nothing committed")
	assert.Empty(t, testgit.Run(t, wt, "status", "--porcelain"), "nothing left changed")
}

func TestPushPruneRefusesAnythingButThePassesCommits(t *testing.T) {
	_, checkout := pruneFixture(t)

	res := PruneResult{Branch: "lessons/2026-11-30", Pruned: []Pruned{{ID: "LS-1"}}}
	require.ErrorContains(t, PushPrune(pruneConfig(t, checkout), &res, "t", "d"), "not a prune branch")

	testgit.Run(t, checkout, "branch", "lessons/prune-x", "main")
	res = PruneResult{Branch: "lessons/prune-x", Base: testgit.Run(t, checkout, "rev-parse", "main~1"),
		Pruned: []Pruned{{ID: "LS-1", Commit: testgit.Run(t, checkout, "rev-parse", "main"), Files: []string{"CLAUDE.md"}}}}
	require.ErrorContains(t, PushPrune(pruneConfig(t, checkout), &res, "t", "d"), "not exactly the rules")
}

// A merge may widen the rule that stays with the point the one going has: the widened rule is the one that has to be
// there. Taking out both is still refused.
func TestApplyPruneMergeMayWidenTheRuleThatStays(t *testing.T) {
	_, checkout := pruneFixture(t)
	cfg := pruneConfig(t, checkout)
	patterns := allowlist(cfg)

	wt := filepath.Join(t.TempDir(), "wt")
	testgit.Run(t, checkout, "worktree", "add", "-q", "-b", "lessons/prune-test", wt, "origin/main")

	rule := Rule{ID: "LS-3", File: "agents/dev/AGENT.md", Text: "- Name the worktree in a result.", Commit: "x"}
	gone := Edit{File: "agents/dev/AGENT.md", Old: "- Name the worktree in a result.\n"}
	with := "- Use the worktree of the task."

	both := RuleVerdict{Verdict: PruneMerge, Evidence: "x", With: with,
		Edits: []Edit{gone, {File: "agents/dev/AGENT.md", Old: with + "\n"}}}
	sha, _, why := applyPrune(wt, both, rule, patterns, nil)
	assert.Empty(t, sha)
	assert.Contains(t, why, "take out the rule it names too")

	emptied := RuleVerdict{Verdict: PruneMerge, Evidence: "x", With: with,
		Edits: []Edit{{File: "agents/dev/AGENT.md", Old: with + "\n- Name the worktree in a result.\n"}}}
	sha, _, why = applyPrune(wt, emptied, rule, patterns, nil)
	assert.Empty(t, sha)
	assert.Contains(t, why, "take out the rule it names too", "one edit taking out both")

	widened := RuleVerdict{Verdict: PruneMerge, Evidence: "the other says it", With: with,
		Edits: []Edit{gone, {File: "agents/dev/AGENT.md", Old: with, New: "- Use and name the task's worktree in results."}}}
	sha, files, why := applyPrune(wt, widened, rule, patterns, nil)
	require.Empty(t, why)
	require.NotEmpty(t, sha)
	assert.Equal(t, []string{"agents/dev/AGENT.md"}, files)

	text := testgit.Run(t, wt, "show", "HEAD:agents/dev/AGENT.md")
	assert.NotContains(t, text, "- Name the worktree in a result.")
	assert.NotContains(t, text, with)
	assert.Contains(t, text, "- Use and name the task's worktree in results.")
	assert.Empty(t, testgit.Run(t, wt, "status", "--porcelain"))
}

// raceGit puts a git on PATH that, at the pass's first command creating its branch (worktree add -b, or git branch),
// has another crew cut a branch of that name at tip first, once.
func raceGit(t *testing.T, tip string) {
	t.Helper()

	real, err := exec.LookPath("git")
	require.NoError(t, err)

	bin := t.TempDir()
	script := `#!/bin/sh
name=""
if [ "$3" = worktree ] && [ "$4" = add ] && [ "$6" = -b ]; then name=$7; fi
if [ "$3" = branch ] && [ $# -eq 5 ]; then name=$4; fi
if [ -n "$name" ] && [ ! -e "$RACE_DONE" ]; then
  : > "$RACE_DONE"
  "$RACE_GIT" -C "$2" branch "$name" "$RACE_TIP" || exit 91
fi
exec "$RACE_GIT" "$@"
`
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755))
	t.Setenv("RACE_GIT", real)
	t.Setenv("RACE_TIP", tip)
	t.Setenv("RACE_DONE", filepath.Join(bin, "done"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// Another crew cuts the same date-named branch after the name check and before the pass cuts it: the pass fails, and
// that branch, with its unpushed commit, is left where it was.
func TestPruneNeverTakesABranchCutMeanwhileForItsOwn(t *testing.T) {
	_, checkout := pruneFixture(t)
	cfg := pruneConfig(t, checkout)
	branch := PruneBranchPrefix + cfg.Now.Format("2006-01-02")

	tree := testgit.Run(t, checkout, "rev-parse", "HEAD^{tree}")
	theirs := testgit.Run(t, checkout, "commit-tree", tree, "-p", "HEAD", "-m", "Other crew unpushed work")
	raceGit(t, theirs)

	calls := 0
	seat := func(context.Context, string, string, string, float64) ([]byte, error) { calls++; return nil, nil }

	res, err := PruneRules(context.Background(), cfg, PruneOptions{}, seat)
	require.ErrorContains(t, err, "already exists")
	assert.False(t, res.Made)
	assert.Zero(t, calls)
	require.NoError(t, DropPruneBranch(checkout, res))
	assert.Equal(t, theirs, testgit.Run(t, checkout, "rev-parse", "--verify", "-q", "refs/heads/"+branch),
		"another crew's branch and its unpushed tip stay")
}

// A pass's branch goes only when the pass cut it and only from where the pass left it.
func TestDropPruneBranch(t *testing.T) {
	_, checkout := pruneFixture(t)
	base := testgit.Run(t, checkout, "rev-parse", "origin/main")
	tree := testgit.Run(t, checkout, "rev-parse", "HEAD^{tree}")
	moved := testgit.Run(t, checkout, "commit-tree", tree, "-p", base, "-m", "work on it since")

	testgit.Run(t, checkout, "branch", "lessons/prune-a", base)
	testgit.Run(t, checkout, "branch", "lessons/prune-b", moved)
	testgit.Run(t, checkout, "branch", "lessons/prune-c", base)

	require.NoError(t, DropPruneBranch(checkout, PruneResult{Branch: "lessons/prune-a", Base: base}), "not cut by the pass")
	require.Error(t, DropPruneBranch(checkout, PruneResult{Branch: "lessons/prune-b", Base: base, Made: true}), "moved")
	require.NoError(t, DropPruneBranch(checkout, PruneResult{Branch: "lessons/prune-c", Base: base, Made: true}))

	assert.Equal(t, base, testgit.Run(t, checkout, "rev-parse", "--verify", "-q", "refs/heads/lessons/prune-a"))
	assert.Equal(t, moved, testgit.Run(t, checkout, "rev-parse", "--verify", "-q", "refs/heads/lessons/prune-b"))
	_, err := Git(checkout, "rev-parse", "--verify", "-q", "refs/heads/lessons/prune-c")
	assert.Error(t, err, "the pass's own branch, where it left it, goes")
}

// Another creator moves the pass's branch name to an unpushed commit of its own right before the worktree is added:
// whatever the pass then does, that commit keeps a branch.
func TestPruneKeepsForeignWorkMovedOntoItsBranchName(t *testing.T) {
	_, repo := pruneFixture(t)
	cfg := pruneConfig(t, repo)
	branch := PruneBranchPrefix + cfg.Now.Format("2006-01-02")
	base := testgit.Run(t, repo, "rev-parse", "origin/main")

	require.NoError(t, os.WriteFile(filepath.Join(repo, "foreign.txt"), []byte("Unpushed work from another creator\n"), 0o644))
	testgit.Run(t, repo, "add", "foreign.txt")
	testgit.Run(t, repo, "commit", "-q", "-m", "Foreign unpushed work")
	foreign := testgit.Run(t, repo, "rev-parse", "HEAD")
	testgit.Run(t, repo, "reset", "-q", "--hard", base)

	real, err := exec.LookPath("git")
	require.NoError(t, err)

	bin := t.TempDir()
	script := `#!/bin/sh
if [ "$3" = worktree ] && [ "$4" = add ]; then
  "$MOVE_GIT" -C "$2" update-ref "refs/heads/$7" "$MOVE_TIP" || exit 92
fi
exec "$MOVE_GIT" "$@"
`
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755))
	t.Setenv("MOVE_GIT", real)
	t.Setenv("MOVE_TIP", foreign)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	plan := PrunePlan{Rules: []RuleVerdict{{ID: "LS-1", Verdict: PruneStale, EvidencePath: "tools/README.md",
		Evidence: "old.sh is gone", Reason: "gone", Edits: []Edit{{File: "CLAUDE.md", Old: "- Run tools/old.sh before a release.\n"}}}}}

	var prompts []string

	res, err := PruneRules(context.Background(), cfg, PruneOptions{}, pruneSeat(t, plan, []Check{{ID: "LS-1", OK: true}}, &prompts))
	if err == nil && len(res.Pruned) > 0 {
		require.ErrorContains(t, PushPrune(cfg, &res, "Prune", "draft"), "not exactly the rules")
	}

	_ = DropPruneBranch(repo, res)

	assert.NotEmpty(t, testgit.Run(t, repo, "for-each-ref", "--format=%(objectname)", "--contains", foreign, "refs/heads/"),
		"the other creator's unpushed commit keeps a branch")
	assert.Equal(t, foreign, testgit.Run(t, repo, "rev-parse", "--verify", "-q", "refs/heads/"+branch))
}

// A branch the pass cut whose history holds a commit it did not make is kept, though it sits where the pass left it.
func TestDropPruneBranchKeepsHistoryItDidNotMake(t *testing.T) {
	_, repo := pruneFixture(t)
	base := testgit.Run(t, repo, "rev-parse", "origin/main")
	tree := testgit.Run(t, repo, "rev-parse", base+"^{tree}")
	foreign := testgit.Run(t, repo, "commit-tree", tree, "-p", base, "-m", "foreign work")
	own := testgit.Run(t, repo, "commit-tree", tree, "-p", foreign, "-m", "Prune LS-1")
	clean := testgit.Run(t, repo, "commit-tree", tree, "-p", base, "-m", "Prune LS-1")

	testgit.Run(t, repo, "branch", "lessons/prune-mixed", own)
	testgit.Run(t, repo, "branch", "lessons/prune-clean", clean)

	err := DropPruneBranch(repo, PruneResult{Branch: "lessons/prune-mixed", Base: base, Tip: own, Made: true,
		Pruned: []Pruned{{ID: "LS-1", Commit: own}}})
	require.ErrorContains(t, err, "not only this pass's commits")
	assert.Equal(t, own, testgit.Run(t, repo, "rev-parse", "--verify", "-q", "refs/heads/lessons/prune-mixed"))

	require.NoError(t, DropPruneBranch(repo, PruneResult{Branch: "lessons/prune-clean", Base: base, Tip: clean, Made: true,
		Pruned: []Pruned{{ID: "LS-1", Commit: clean}}}))
	_, err = Git(repo, "rev-parse", "--verify", "-q", "refs/heads/lessons/prune-clean")
	assert.Error(t, err, "a branch of only its own commits goes")
}
