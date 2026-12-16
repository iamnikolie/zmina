package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ruling"
	"github.com/iamnikolie/zmina/internal/cli/tasking"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
)

// batchFixture is a crew with rules: {accept: shadow}, auto_review and a done_check (the tests' fake runs it), a repository api
// with main and an integration branch next checked out in a worktree of its own.
type batchFixture struct {
	t    *testing.T
	file string
	repo string
	next string
	n    int
}

func newBatchFixture(t *testing.T) *batchFixture {
	t.Helper()

	file := testCrew(t, "  dev:\n  designer:\n")

	raw, err := os.ReadFile(file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(file, append(raw, []byte("auto_review: on\ndone_check: \"make check\"\nrules: {accept: shadow}\n")...),
		0o600))

	f := &batchFixture{t: t, file: file, repo: filepath.Join(filepath.Dir(file), "api"), next: filepath.Join(t.TempDir(), "next")}

	require.NoError(t, os.MkdirAll(f.repo, 0o700))
	f.git(f.repo, "init", "-q", "-b", "main")
	f.git(f.repo, "commit", "-q", "--allow-empty", "-m", "a")
	f.git(f.repo, "worktree", "add", "-q", "-b", "next", f.next)

	return f
}

func (f *batchFixture) git(dir string, args ...string) string {
	f.t.Helper()

	return testgit.Run(f.t, dir, args...)
}

// commit puts a file on next and returns next's head.
func (f *batchFixture) commit(path string) string {
	f.t.Helper()

	f.n++
	full := filepath.Join(f.next, path)
	require.NoError(f.t, os.MkdirAll(filepath.Dir(full), 0o700))
	require.NoError(f.t, os.WriteFile(full, []byte(path), 0o600))
	f.git(f.next, "add", ".")
	f.git(f.next, "commit", "-q", "-m", "change "+path)

	return f.git(f.next, "rev-parse", "HEAD")
}

// land is a task of role, done, whose work (a commit of path) landed into next on its head before.
func (f *batchFixture) land(id, role, path string) {
	f.t.Helper()

	prev := f.git(f.next, "rev-parse", "HEAD")
	head := f.commit(path)
	_, err := cli.TaskStore(mustCrew(f.t, f.file)).Add(task.Task{ID: id, Role: role, Asked: "slice " + id, Repo: "api", State: task.Done,
		Closed: &task.Closure{By: role, At: time.Now(), State: task.Done},
		Landed: &task.Landed{Into: "next", Commit: head, Prev: prev}}, time.Now())
	require.NoError(f.t, err)
}

// review is a review of next at its head now, closed by reviewer with verdict.
func (f *batchFixture) review(id, reviewer, verdict string) {
	f.t.Helper()

	head := f.git(f.next, "rev-parse", "HEAD")
	_, err := cli.TaskStore(mustCrew(f.t, f.file)).Add(task.Task{ID: id, Role: reviewer, Asked: "review next", Repo: "api",
		State: task.Done, Closed: &task.Closure{By: reviewer, At: time.Now(), State: task.Done},
		Review: &task.Review{Branch: "next", Head: head, Round: 1, Verdict: verdict}}, time.Now())
	require.NoError(f.t, err)
}

// decided files the lander's typed item about next and returns its id.
func (f *batchFixture) decided() string {
	f.t.Helper()

	out, _, err := zm(f.t, f.file, "todo", "decided", "--rule", "accept", "--branch", "next", "--repo", f.repo, "--title",
		"next into local main", "--reason", "its review passed", "--from", "dev")
	require.NoError(f.t, err)

	return strings.TrimSpace(out)
}

// failed is the names of the facts that did not hold.
func failed(r *asks.Rule) []string {
	var names []string

	for _, x := range r.Facts {
		if !x.Held {
			names = append(names, x.Name)
		}
	}

	return names
}

// Three landed tasks (one by a copy of its role), a review of next at its head by another seat and a green gate: the rule says yes,
// and the item, filed by zmina with next's head and main as they were, agrees with it and still stays on the owner's list.
func TestRuleAcceptBatchYes(t *testing.T) {
	f := newBatchFixture(t)
	f.land("T-1", "dev", "a.go")
	f.land("T-2", "dev#2", "b.go")
	f.land("T-3", "dev", "c.go")
	f.review("T-4", "designer", task.VerdictAccept)

	id := f.decided()
	item := ruleAskOf(t, f.file, id)
	require.NotNil(t, item.Rule)
	assert.Equal(t, "next", item.Rule.Branch)
	assert.Equal(t, f.git(f.repo, "rev-parse", "next"), item.Rule.Head)
	assert.Equal(t, f.git(f.repo, "rev-parse", "main"), item.Rule.Base)
	assert.Empty(t, item.Task)
	assert.Equal(t, "Took next into local main", item.Text)

	rulesPassFake(t, f.file)

	item = ruleAskOf(t, f.file, id)
	require.True(t, item.Rule.Gathered())
	assert.Equal(t, asks.AnswerYes, item.Rule.Answer, "failed: %v", failed(item.Rule))
	assert.Equal(t, asks.RuleAgree, item.Rule.Agreed)
	assert.Equal(t, 1, askCount(t, f.file), "an agreement puts no look to the owner")

	out, _, err := zm(t, f.file, "todo", "ls", "--json")
	require.NoError(t, err)
	assert.Contains(t, out, `"`+id+`"`, "a batch item shows on the owner's list whatever the verdict")
}

// With accept on by the owner's hand and every fact of the batch held, the rule never takes a batch: filed as a decided item it is
// compared in shadow, and one a file holds as on (an older build, a hand edit) reads as on, says yes and is not taken (a batch goes
// into local main by its lander's merge). The item stays open, main and next do not move, no rule-taken and no loop-merged event.
func TestRuleAcceptBatchOnNeverTaken(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")

	f := newBatchFixture(t)
	f.land("T-1", "dev", "a.go")
	f.land("T-2", "dev#2", "b.go")
	f.review("T-3", "designer", task.VerdictAccept)

	_, _, err := zm(t, f.file, "rules", "set", "accept", "on")
	require.NoError(t, err)

	c := mustCrew(t, f.file)
	require.Equal(t, crew.RuleOn, rulework.ReadRule(c, rule.KindAccept).Mode)

	mainWas, nextWas := f.git(f.repo, "rev-parse", "main"), f.git(f.repo, "rev-parse", "next")

	_, errOut, err := zm(t, f.file, "todo", "decided", "--rule", "accept", "--branch", "next", "--repo", f.repo, "--title",
		"next into local main", "--reason", "its review passed", "--from", "dev")
	require.NoError(t, err)
	assert.Contains(t, errOut, "a decided item is compared with the rule in shadow")

	item := ruleAskOf(t, f.file, "A-1")
	require.NotNil(t, item.Rule)
	require.NotNil(t, item.Rule.Snapshot)
	assert.Equal(t, asks.RuleShadow, item.Rule.Mode)

	item.Rule.Mode = asks.RuleOn
	require.NoError(t, cli.AskStore(c).Put(item))

	rulesPassFake(t, f.file)

	item = ruleAskOf(t, f.file, "A-1")
	require.True(t, item.Rule.Gathered())
	assert.Equal(t, asks.AnswerYes, item.Rule.Answer, "failed: %v", failed(item.Rule))
	assert.Empty(t, failed(item.Rule), "every fact holds")
	assert.Equal(t, asks.RuleOn, item.Rule.Mode, "read as on: nothing demotes it")
	assert.True(t, item.Open(), "nothing closes it")
	assert.Empty(t, item.ClosedBy)
	assert.Equal(t, mainWas, f.git(f.repo, "rev-parse", "main"), "main does not move")
	assert.Equal(t, nextWas, f.git(f.repo, "rev-parse", "next"), "next does not move")
	assert.Equal(t, 1, askCount(t, f.file))

	events := loopEvents(t, f.file)
	assert.NotContains(t, events, "rule-taken")
	assert.NotContains(t, events, "loop-merged")
	assert.Contains(t, events, "a batch goes into local main by its lander's merge, never by the rule")

	items, _, err := cli.AskStore(c).Scan()
	require.NoError(t, err)

	r := rulework.RuleReport(items, rule.KindAccept, crew.RuleOn, time.Time{}, time.Now(), time.Time{})
	require.NotNil(t, r.Batch)
	assert.Zero(t, r.Batch.Asks, "the report counts shadow verdicts: an item read as on is none, as in the task form")
}

// One fact fails at a time: a commit no landing reaches, a reviewer who built a slice, a member touching the rules' code.
func TestRuleAcceptBatchOneFactFails(t *testing.T) {
	cases := []struct {
		name  string
		build func(f *batchFixture)
		fact  string
	}{
		{"stray commit", func(f *batchFixture) {
			f.land("T-1", "dev", "a.go")
			f.commit("stray.go")
			f.review("T-4", "designer", task.VerdictAccept)
		}, "covered"},
		{"reviewer built a slice", func(f *batchFixture) {
			f.land("T-1", "dev", "a.go")
			f.land("T-2", "designer", "b.go")
			f.review("T-4", "designer", task.VerdictAccept)
		}, "reviewer"},
		// Two seats review the same head: the reject filed first stands, whatever the accept filed after it says.
		{"reject at head, later accept of the same head", func(f *batchFixture) {
			f.land("T-1", "dev", "a.go")
			f.review("T-4", "designer", task.VerdictReject)
			f.review("T-5", "designer#2", task.VerdictAccept)
		}, "review"},
		{"rules touched", func(f *batchFixture) {
			f.land("T-1", "dev", "a.go")
			f.land("T-2", "dev", "internal/rule/x.go")
			f.review("T-4", "designer", task.VerdictAccept)
		}, rule.FactRules},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newBatchFixture(t)
			tc.build(f)

			id := f.decided()
			rulesPassFake(t, f.file)

			item := ruleAskOf(t, f.file, id)
			require.True(t, item.Rule.Gathered())
			assert.Equal(t, asks.AnswerOwner, item.Rule.Answer)
			assert.Equal(t, []string{tc.fact}, failed(item.Rule))

			// The lander took it, the rule did not agree: one look, about the batch, its verdict hidden.
			assert.Equal(t, asks.RuleMissed, item.Rule.Agreed)
			require.NotEmpty(t, item.Rule.Look)

			look := ruleAskOf(t, f.file, item.Rule.Look)
			assert.True(t, look.RuleHidden())
			assert.Contains(t, look.Title, "next (")
			assert.NotContains(t, look.Text, tc.fact)
		})
	}
}

// A task or ask file that does not load fails the batch closed: the gather derives no member, author or review from part of the
// ledger, and the rule says owner naming the file. A member's record lost would otherwise drop its seat from the author side and
// let that seat's review of the branch pass (a later member's landing still reaches its commit).
func TestRuleAcceptBatchUnreadableLedger(t *testing.T) {
	cases := []struct {
		name   string
		damage func(f *batchFixture)
		got    string
	}{
		{"member", func(f *batchFixture) {
			require.NoError(t, os.WriteFile(filepath.Join(cli.TaskStore(mustCrew(t, f.file)).Dir, "T-2.json"), []byte("{"), 0o600))
		}, "not read: task T-2.json"},
		{"ask", func(f *batchFixture) {
			dir := cli.AskStore(mustCrew(t, f.file)).Dir
			require.NoError(t, os.WriteFile(filepath.Join(dir, "A-90.json"), []byte("{"), 0o600))
		}, "not read: ask A-90"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newBatchFixture(t)
			f.land("T-1", "dev", "a.go")
			f.land("T-2", "designer", "b.go")
			f.land("T-3", "dev", "c.go")
			f.review("T-4", "designer", task.VerdictAccept)

			id := f.decided()
			tc.damage(f)

			env := &testLoopEnv{}
			rulesPassWith(t, f.file, env)

			item := ruleAskOf(t, f.file, id)
			require.True(t, item.Rule.Gathered())
			assert.Equal(t, asks.AnswerOwner, item.Rule.Answer)
			assert.Contains(t, failed(item.Rule), "members", "no member derived from part of the ledger")
			assert.Empty(t, env.checked, "no gate run on part of the ledger")

			i := slices.IndexFunc(item.Rule.Facts, func(x asks.Fact) bool { return x.Name == "ledger" })
			require.GreaterOrEqual(t, i, 0)
			assert.False(t, item.Rule.Facts[i].Held)
			assert.Equal(t, tc.got, item.Rule.Facts[i].Got)
		})
	}
}

// A landing that moved next and failed to record, with another task landed on top of it: the gather holds the batch at owner
// naming the unrecorded landing (its author is on no member), and no land of that task records or writes over it once next went
// on, whether from its own HEAD, from a new commit on top of next, or with another writer moving next before the move: the land
// is refused, the task file stays as it was, and the batch filed before stays with the owner.
func TestRuleAcceptBatchHoldsAnUnrecordedLanding(t *testing.T) {
	for _, how := range []string{"own head", "on top", "branch advanced"} {
		t.Run(how, func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Skip("root writes into a directory without write permission")
			}

			f := newBatchFixture(t)
			f.git(f.next, "checkout", "-q", "--detach")
			first := f.commit("first.go")
			store := cli.TaskStore(mustCrew(t, f.file))

			for _, tk := range []task.Task{{ID: "T-1", Role: "designer"}, {ID: "T-2", Role: "dev"}} {
				tk.Repo, tk.Asked, tk.State = f.repo, "slice "+tk.ID, task.Done
				tk.Closed = &task.Closure{By: tk.Role, State: task.Done, At: time.Now()}
				_, err := store.Add(tk, time.Now())
				require.NoError(t, err)
			}

			t.Chdir(f.next)
			t.Cleanup(func() { tasking.LandMoved = func() {}; _ = os.Chmod(store.Dir, 0o700) })

			tasking.LandMoved = func() { require.NoError(t, os.Chmod(store.Dir, 0o500)) }
			checkedAtHead(t, f.file, "T-1")
			_, _, err := zm(t, f.file, "task", "land", "T-1", "--into", "next")
			require.ErrorContains(t, err, "landing is not recorded")

			tasking.LandMoved = func() {}
			require.NoError(t, os.Chmod(store.Dir, 0o700))
			f.commit("second.go")
			checkedAtHead(t, f.file, "T-2")
			_, _, err = zm(t, f.file, "task", "land", "T-2", "--into", "next")
			require.NoError(t, err)

			f.review("T-3", "designer", task.VerdictAccept)
			id := f.decided()
			head := ruleAskOf(t, f.file, id).Rule.Head
			before, err := os.ReadFile(filepath.Join(store.Dir, "T-1.json"))
			require.NoError(t, err)

			switch how {
			case "own head":
				f.git(f.next, "checkout", "-q", "--detach", first)
			case "on top":
				f.commit("replacement.go")
			case "branch advanced":
				old := f.git(f.repo, "rev-parse", "next")
				racer := f.git(f.repo, "commit-tree", old+"^{tree}", "-p", old, "-m", "another writer")
				f.commit("retry.go")
				gitBeforeUpdateRef(t, `"$REAL_GIT" -C "`+f.repo+`" update-ref refs/heads/next `+racer+" "+old)
			}

			_, _, err = zm(t, f.file, "task", "land", "T-1", "--into", "next")
			require.ErrorContains(t, err, "stays with the owner")

			after, err := os.ReadFile(filepath.Join(store.Dir, "T-1.json"))
			require.NoError(t, err)
			assert.Equal(t, string(before), string(after), "the task file is not written")

			rulesPassFake(t, f.file)

			r := ruleAskOf(t, f.file, id).Rule
			assert.Equal(t, head, r.Head)
			assert.Equal(t, asks.AnswerOwner, r.Answer)
			i := slices.IndexFunc(r.Facts, func(x asks.Fact) bool { return x.Name == "landings" })
			require.GreaterOrEqual(t, i, 0)
			assert.Equal(t, "not recorded: T-1 "+first[:12], r.Facts[i].Got)
		})
	}
}

// An unrecorded landing whose commit in the task file is damaged (a short id, a full id the repository does not hold, none) is
// not proved outside base..head: the gather holds the batch at owner naming the task, and the task file is not written. One whose
// commit is read and lies outside the range (here main's head) holds the landings fact; the commit that landing really put on
// the branch is still no member's landing, and T-2 was made on it: covered alone says owner.
func TestRuleAcceptBatchHoldsAnUnreadLandingCommit(t *testing.T) {
	for _, damage := range []string{"short", "missing", "empty", "outside"} {
		t.Run(damage, func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Skip("root writes into a directory without write permission")
			}

			f := newBatchFixture(t)
			f.git(f.next, "checkout", "-q", "--detach")
			first := f.commit("first.go")
			store := cli.TaskStore(mustCrew(t, f.file))

			for _, tk := range []task.Task{{ID: "T-1", Role: "designer"}, {ID: "T-2", Role: "dev"}} {
				tk.Repo, tk.Asked, tk.State = f.repo, "slice "+tk.ID, task.Done
				tk.Closed = &task.Closure{By: tk.Role, State: task.Done, At: time.Now()}
				_, err := store.Add(tk, time.Now())
				require.NoError(t, err)
			}

			t.Chdir(f.next)
			t.Cleanup(func() { tasking.LandMoved = func() {}; _ = os.Chmod(store.Dir, 0o700) })

			tasking.LandMoved = func() { require.NoError(t, os.Chmod(store.Dir, 0o500)) }
			checkedAtHead(t, f.file, "T-1")
			_, _, err := zm(t, f.file, "task", "land", "T-1", "--into", "next")
			require.ErrorContains(t, err, "landing is not recorded")

			tasking.LandMoved = func() {}
			require.NoError(t, os.Chmod(store.Dir, 0o700))
			f.commit("second.go")
			checkedAtHead(t, f.file, "T-2")
			_, _, err = zm(t, f.file, "task", "land", "T-2", "--into", "next")
			require.NoError(t, err)

			tk, err := store.Get("T-1")
			require.NoError(t, err)
			require.NotNil(t, tk.Landing)

			commit := map[string]string{"short": first[:12], "missing": strings.Repeat("a", len(first)), "empty": "",
				"outside": f.git(f.repo, "rev-parse", "main")}[damage]
			tk.Landing.Commit = commit
			require.NoError(t, store.Put(tk))

			f.review("T-3", "designer", task.VerdictAccept)
			id := f.decided()
			before, err := os.ReadFile(filepath.Join(store.Dir, "T-1.json"))
			require.NoError(t, err)

			rulesPassFake(t, f.file)

			after, err := os.ReadFile(filepath.Join(store.Dir, "T-1.json"))
			require.NoError(t, err)
			assert.Equal(t, string(before), string(after), "the task file is not written")

			r := ruleAskOf(t, f.file, id).Rule
			i := slices.IndexFunc(r.Facts, func(x asks.Fact) bool { return x.Name == "landings" })
			require.GreaterOrEqual(t, i, 0)

			if damage == "outside" {
				assert.Equal(t, asks.AnswerOwner, r.Answer)
				assert.Equal(t, []string{"covered"}, failed(r))
				assert.True(t, r.Facts[i].Held)

				return
			}

			assert.Equal(t, asks.AnswerOwner, r.Answer)
			assert.False(t, r.Facts[i].Held)
			assert.Equal(t, "not recorded: T-1 commit "+map[string]string{"short": first[:12], "missing": strings.Repeat("a", 12),
				"empty": "none"}[damage]+" not read", r.Facts[i].Got)
		})
	}
}

// The item keeps the base it was filed on: gathered after main moved to next's head, it still sees base..head and its diff, and
// says yes. Filed when main already holds the head, the merge brings nothing and the rule never says yes on an empty diff.
func TestRuleAcceptBatchStoredBase(t *testing.T) {
	f := newBatchFixture(t)
	f.land("T-1", "dev", "internal/rule/x.go")
	f.review("T-4", "designer", task.VerdictAccept)

	id := f.decided()
	f.git(f.repo, "merge", "-q", "--ff-only", "next")

	rulesPassFake(t, f.file)

	item := ruleAskOf(t, f.file, id)
	assert.Equal(t, []string{rule.FactRules}, failed(item.Rule), "the diff of base..head is still seen after the merge")

	late := f.decided()
	rulesPassFake(t, f.file)

	item = ruleAskOf(t, f.file, late)
	assert.Equal(t, asks.AnswerOwner, item.Rule.Answer)
	assert.Contains(t, failed(item.Rule), "members", "main at the head: base..head is empty")
}

// The task form keeps main as it was filed too: a pass after the task's branch went into main still sees its change.
func TestRuleAcceptTaskStoredBase(t *testing.T) {
	file := ruleCrew(t, "shadow", task.VerdictAccept)
	tk := afterMergeTask(t, file, "T-1")

	_, _, err := zm(t, file, "todo", "decided", "--rule", "accept", "--task", "T-1", "--reason", "it was reviewed", "--from", "dev")
	require.NoError(t, err)

	repo := filepath.Join(filepath.Dir(file), "api")
	base := testgit.Run(t, repo, "rev-parse", "main")
	assert.Equal(t, base, ruleAskOf(t, file, "A-1").Rule.Base)

	testgit.Run(t, repo, "merge", "-q", "--ff-only", tk.Branch)

	rulesPassFake(t, file)

	item := ruleAskOf(t, file, "A-1")
	assert.Equal(t, asks.AnswerYes, item.Rule.Answer, "failed: %v", failed(item.Rule))

	// Filed after the merge: the gate's merge brings nothing, and nothing empty says yes.
	_, _, err = zm(t, file, "todo", "decided", "--rule", "accept", "--task", "T-1", "--reason", "it was reviewed", "--from", "dev")
	require.NoError(t, err)

	rulesPassFake(t, file)

	item = ruleAskOf(t, file, "A-2")
	assert.Equal(t, asks.AnswerOwner, item.Rule.Answer)
	assert.Contains(t, failed(item.Rule), "merge with main")

	for _, x := range item.Rule.Facts {
		if x.Name == "merge with main" {
			assert.Contains(t, x.Got, "nothing to merge")
		}
	}
}

// The batch form's flags: --branch only with --rule accept, never with --task, and only a plain branch name.
func TestRuleAcceptBatchFlags(t *testing.T) {
	f := newBatchFixture(t)

	for _, args := range [][]string{
		{"--branch", "next"},
		{"--rule", "seat", "--branch", "next"},
		{"--rule", "accept", "--branch", "next", "--task", "T-1"},
		{"--rule", "accept", "--repo", f.repo, "--task", "T-1"},
		{"--rule", "accept", "--branch", "nope", "--repo", f.repo},
		{"--rule", "accept", "--branch", "next~1", "--repo", f.repo},
	} {
		_, _, err := zm(t, f.file, append([]string{"todo", "decided", "--reason", "r", "--from", "dev"}, args...)...)
		require.Error(t, err, "%v", args)
	}

	assert.Equal(t, 0, askCount(t, f.file))
}

// rules wait blocks until the pass ran on the item and never says its verdict; with no pass in its time it ends with its own code.
func TestRulesWait(t *testing.T) {
	old := ruling.WaitEvery
	ruling.WaitEvery = time.Millisecond

	t.Cleanup(func() { ruling.WaitEvery = old })

	f := newBatchFixture(t)
	f.land("T-1", "dev", "a.go")
	f.review("T-4", "designer", task.VerdictAccept)

	id := f.decided()

	_, _, err := zm(t, f.file, "rules", "wait", id, "--timeout", "10ms")

	var ee *cli.ExitError
	require.True(t, errors.As(err, &ee), "%v", err)
	assert.Equal(t, ruling.WaitTimedOut, ee.Code)

	rulesPassFake(t, f.file)

	out, _, err := zm(t, f.file, "rules", "wait", strings.ToLower(id))
	require.NoError(t, err)
	assert.Equal(t, id+": the rule's pass is done\n", out)
	assert.NotContains(t, out, "yes")

	_, _, err = zm(t, f.file, "todo", "decided", "plain", "--reason", "r", "--from", "dev")
	require.NoError(t, err)

	_, _, err = zm(t, f.file, "rules", "wait", "A-2")
	require.Error(t, err, "an item with no rule has no pass to wait for")
}

// readyItem is a typed accept item in shadow made at, about a batch when branch is set, compared as agreed; design makes it one
// the rule sent to the owner by design (the rules fact failed) where its decider took it.
func readyItem(id, branch, agreed string, design bool, at time.Time) asks.Ask {
	r := &asks.Rule{Kind: rule.KindAccept, Mode: asks.RuleShadow, Branch: branch, At: at, Agreed: agreed, Version: 1,
		Answer: asks.AnswerYes, Facts: []asks.Fact{{Name: rule.FactRules, Held: !design}}}
	if design || agreed == asks.RuleMissed {
		r.Answer = asks.AnswerOwner
	}

	return asks.Ask{ID: id, Kind: asks.Decided, State: asks.Answered, Role: "dev", Created: at, Rule: r}
}

// The report counts accept's two forms apart; readiness reads both (the owner's O1), and an item the rule sent to the owner by
// design is no miss (his O2): it is shown apart, held by design.
func TestRuleReportBatchSplit(t *testing.T) {
	now := time.Now()
	at := now.Add(-8 * 24 * time.Hour)

	items := []asks.Ask{
		readyItem("A-1", "", asks.RuleAgree, false, at),
		readyItem("A-2", "", asks.RuleMissed, true, at),
		readyItem("A-3", "next", asks.RuleAgree, false, at),
		readyItem("A-4", "next", asks.RuleMissed, true, at),
		readyItem("A-5", "next", asks.RuleAgree, false, at),
	}

	r := rulework.RuleReport(items, rule.KindAccept, crew.RuleMode("shadow"), time.Time{}, now, time.Time{})
	assert.Equal(t, 5, r.Asks, "readiness reads both forms")
	assert.Equal(t, 0, r.Missed, "held by design is no miss")
	assert.Equal(t, 2, r.Held)
	require.NotNil(t, r.Task)
	require.NotNil(t, r.Batch)
	assert.Equal(t, rulework.RuleForm{Asks: 2, Answered: 2, Agree: 1, Held: 1}, *r.Task)
	assert.Equal(t, rulework.RuleForm{Asks: 3, Answered: 3, Agree: 2, Held: 1}, *r.Batch)
	assert.Contains(t, r.Line(), "batch 3 answered of 3")
	assert.Contains(t, r.Line(), "held by design 2 (outside missed) · readiness reads both forms")

	// With no batch item, no forms line: an item held by design is said in the counts.
	plain := rulework.RuleReport(items[:1], rule.KindAccept, crew.RuleMode("shadow"), time.Time{}, now, time.Time{})
	assert.NotContains(t, plain.Line(), "batch")
	assert.NotContains(t, plain.Line(), "held by design")

	held := rulework.RuleReport(items[:2], rule.KindAccept, crew.RuleMode("shadow"), time.Time{}, now, time.Time{})
	assert.Equal(t, 0, held.Missed)
	assert.Equal(t, 1, held.Held)
	assert.Contains(t, held.Line(), "0 missed, 1 held by design; 0 open")
	assert.NotContains(t, held.Line(), "batch")

	// Batch items alone: readiness reads them, as any.
	only := rulework.RuleReport(items[2:], rule.KindAccept, crew.RuleMode("shadow"), time.Time{}, now, time.Time{})
	assert.Equal(t, 3, only.Asks)
	assert.Contains(t, only.Line(), "accept (shadow): 3 asks, 3 answered")
	assert.Contains(t, only.Line(), "batch 3 answered of 3")
	assert.NotContains(t, only.Line(), "no task-form ask")
}

// O1: a batch verdict moves readiness's answered and missed numbers, and the report still shows both forms.
func TestRuleReadinessReadsBatchVerdicts(t *testing.T) {
	now := time.Now()
	at := now.Add(-8 * 24 * time.Hour)

	items := []asks.Ask{
		readyItem("A-1", "", asks.RuleAgree, false, at),
		readyItem("A-2", "next", asks.RuleMissed, false, at),
	}

	r := rulework.RuleReport(items, rule.KindAccept, crew.RuleShadow, time.Time{}, now, time.Time{})
	assert.Equal(t, 2, r.Answered)
	assert.Equal(t, 1, r.Missed)
	assert.Contains(t, r.Why, "1 of 2 missed, needs at most 20%")
	assert.Contains(t, r.Line(), "task 1 answered of 1 (1 agree, 0 false-yes, 0 missed)")
	assert.Contains(t, r.Line(), "batch 1 answered of 1 (0 agree, 0 false-yes, 1 missed)")
	assert.Contains(t, r.Line(), "readiness reads both forms")
}

// O2: an item the rule sent to the owner by design that its decider took is in neither the missed count nor the missed share; a
// miss not by design still is.
func TestRuleHeldByDesignIsNoMiss(t *testing.T) {
	now := time.Now()
	at := now.Add(-8 * 24 * time.Hour)

	var items []asks.Ask
	for i := range 10 {
		items = append(items, readyItem(fmt.Sprintf("A-%d", i+1), "", asks.RuleAgree, false, at))
	}

	for i := range 3 {
		items = append(items, readyItem(fmt.Sprintf("A-%d", i+11), "", asks.RuleMissed, true, at))
	}

	r := rulework.RuleReport(items, rule.KindAccept, crew.RuleShadow, time.Time{}, now, time.Time{})
	assert.Equal(t, 13, r.Answered)
	assert.Equal(t, 0, r.Missed)
	assert.Equal(t, 3, r.Held)
	assert.True(t, r.Ready, "3 held of 13 would be over a fifth as misses: %v", r.Why)
	assert.Contains(t, r.Line(), "0 missed, 3 held by design")

	items = append(items, readyItem("A-14", "", asks.RuleMissed, false, at))
	r = rulework.RuleReport(items, rule.KindAccept, crew.RuleShadow, time.Time{}, now, time.Time{})
	assert.Equal(t, 1, r.Missed, "a miss not by design")
	assert.Equal(t, 3, r.Held)
}
