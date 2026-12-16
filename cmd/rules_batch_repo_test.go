package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/task"
)

// ruleFact is the fact of the verdict on the ask by its name.
func ruleFact(t *testing.T, r *asks.Rule, name string) asks.Fact {
	t.Helper()

	i := slices.IndexFunc(r.Facts, func(x asks.Fact) bool { return x.Name == name })
	require.GreaterOrEqual(t, i, 0, "facts %+v", r.Facts)

	return r.Facts[i]
}

// A replace ref put in the repository after filing makes plain git read next's head as one commit of b.go straight on main: the
// designer's slice and the change to the rules gone from base..head. The gather reads the real objects: three members, the
// designer on the author side, the rules in the diff; owner, as without the ref.
func TestRuleAcceptBatchReplaceRefSeesRealObjects(t *testing.T) {
	f := newBatchFixture(t)
	base := f.git(f.repo, "rev-parse", "main")
	f.land("T-1", "designer", "a.go")
	f.land("T-2", "dev", "b.go")
	f.land("T-3", "dev", "internal/rule/x.go")
	head := f.git(f.next, "rev-parse", "HEAD")
	f.review("T-4", "designer", task.VerdictAccept)

	id := f.decided()

	fake := filepath.Join(t.TempDir(), "fake")
	f.git(f.repo, "worktree", "add", "-q", "--detach", fake, base)
	require.NoError(t, os.WriteFile(filepath.Join(fake, "b.go"), []byte("b.go"), 0o600))
	f.git(fake, "add", ".")
	f.git(fake, "commit", "-q", "-m", "change b.go")
	f.git(f.repo, "replace", head, f.git(fake, "rev-parse", "HEAD"))
	require.Equal(t, head, f.git(f.repo, "rev-list", base+".."+head), "plain git reads the replacement")

	rulesPassFake(t, f.file)

	item := ruleAskOf(t, f.file, id)
	assert.Equal(t, asks.AnswerOwner, item.Rule.Answer)
	assert.Equal(t, []string{"reviewer", rule.FactRules}, failed(item.Rule))
	assert.Equal(t, "T-1, T-2, T-3", ruleFact(t, item.Rule, "members").Got)
	assert.Equal(t, "all 3", ruleFact(t, item.Rule, "covered").Got)
	assert.True(t, ruleFact(t, item.Rule, "repo").Held)
}

// The pass reads the repository the item stored at filing, never one found now: another repository a member names (a clone,
// first by name) holds both commits too. Kept, the stored one is read and the member of the other one is named: owner; gone, or
// emptied of the commits, the stored one is named, the one fact that fails for it, and no gate runs.
func TestRuleAcceptBatchReadsTheStoredRepo(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(f *batchFixture)
		got  func(stored, head string) string
	}{
		{"kept", func(*batchFixture) {}, func(stored, _ string) string {
			return "T-1 of " + filepath.Join(filepath.Dir(stored), "aaa")
		}},
		{"gone", func(f *batchFixture) {
			require.NoError(f.t, os.Rename(f.repo, f.repo+"-gone"))
		}, func(stored, _ string) string { return stored + ": does not open" }},
		{"emptied", func(f *batchFixture) {
			require.NoError(f.t, os.Rename(f.repo, f.repo+"-gone"))
			require.NoError(f.t, os.MkdirAll(f.repo, 0o700))
			f.git(f.repo, "init", "-q", "-b", "main")
		}, func(stored, head string) string { return stored + ": no commit " + head[:7] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBatchFixture(t)
			f.land("T-1", "dev", "a.go")
			f.land("T-2", "dev#2", "b.go")
			f.land("T-3", "dev", "c.go")
			f.review("T-4", "designer", task.VerdictAccept)

			clone := filepath.Join(filepath.Dir(f.file), "aaa")
			f.git(filepath.Dir(f.file), "clone", "-q", f.repo, clone)

			store := cli.TaskStore(mustCrew(t, f.file))
			t1, err := store.Get("T-1")
			require.NoError(t, err)
			t1.Repo = "aaa"
			require.NoError(t, store.Put(t1))

			id := f.decided()
			item := ruleAskOf(t, f.file, id)
			require.NotNil(t, item.Rule.Snapshot)
			stored := item.Rule.Snapshot.Repo
			assert.Equal(t, "api", filepath.Base(stored), "the repository it was filed from")

			tc.edit(f)

			env := &testLoopEnv{}
			rulesPassWith(t, f.file, env)

			item = ruleAskOf(t, f.file, id)
			repo := ruleFact(t, item.Rule, "repo")
			assert.Equal(t, tc.got(stored, item.Rule.Head), repo.Got)

			assert.Equal(t, asks.AnswerOwner, item.Rule.Answer)
			assert.False(t, repo.Held)

			if tc.name == "kept" {
				assert.Equal(t, []string{"repo"}, failed(item.Rule))

				return
			}

			assert.Contains(t, failed(item.Rule), "repo")
			assert.NotContains(t, failed(item.Rule), "since filing", "the repository not read is one cause: one fact says it")
			assert.Empty(t, env.checked, "no gate run in a repository that does not hold the commits")
		})
	}
}
