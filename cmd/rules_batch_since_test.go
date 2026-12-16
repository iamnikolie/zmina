package cmd

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/task"
)

// sinceFiling is the batch verdict's since filing fact on the ask.
func sinceFiling(t *testing.T, r *asks.Rule) asks.Fact {
	t.Helper()

	i := slices.IndexFunc(r.Facts, func(x asks.Fact) bool { return x.Name == "since filing" })
	require.GreaterOrEqual(t, i, 0, "facts %+v", r.Facts)

	return r.Facts[i]
}

// After the batch is filed, its designer's member moves to dev in three ordinary steps: reopened, given to dev while open, closed
// done again (by the owner's hand or by dev). The item judges what it stored, the designer's slice reviewed by the designer, and
// the ledger read again names the seat that moved: owner, whoever closed it and whether accept reads on. Nothing is taken.
func TestRuleAcceptBatchReopenRoleClose(t *testing.T) {
	for _, c := range []struct{ name, closer, reCloser, mode string }{
		{"hand closed, hand again", "hand", "", "shadow"},
		{"designer closed, hand again", "designer", "", "shadow"},
		{"designer closed, dev again", "designer", "dev", "shadow"},
		{"accept on", "designer", "", "on"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("CODEX_THREAD_ID", "")

			f := newBatchFixture(t)
			f.git(f.next, "checkout", "-q", "--detach")
			store := cli.TaskStore(mustCrew(t, f.file))

			for _, tk := range []task.Task{{ID: "T-1", Role: "designer"}, {ID: "T-2", Role: "dev"}} {
				by := tk.Role
				if tk.ID == "T-1" {
					by = c.closer
				}

				tk.Repo, tk.Asked, tk.State = f.repo, "slice "+tk.ID, task.Done
				tk.Closed = &task.Closure{By: by, State: task.Done, At: time.Now()}
				_, err := store.Add(tk, time.Now())
				require.NoError(t, err)
			}

			if c.mode == "on" {
				_, _, err := zm(t, f.file, "rules", "set", "accept", "on")
				require.NoError(t, err)
			}

			t.Chdir(f.next)

			f.commit("first.go")
			checkedAtHead(t, f.file, "T-1")
			_, _, err := zm(t, f.file, "task", "land", "T-1", "--into", "next")
			require.NoError(t, err)
			f.commit("second.go")
			checkedAtHead(t, f.file, "T-2")
			_, _, err = zm(t, f.file, "task", "land", "T-2", "--into", "next")
			require.NoError(t, err)

			f.review("T-3", "designer", task.VerdictAccept)
			id := f.decided()

			_, _, err = zm(t, f.file, "task", "set", "T-1", "open")
			require.NoError(t, err)
			_, _, err = zm(t, f.file, "task", "set", "T-1", "--role", "dev")
			require.NoError(t, err)
			t.Setenv("ZMINA_ROLE", c.reCloser)
			_, _, err = zm(t, f.file, "task", "set", "T-1", "done", "--note", "again")
			require.NoError(t, err)
			t.Setenv("ZMINA_ROLE", "")

			mainWas, nextWas := f.git(f.repo, "rev-parse", "main"), f.git(f.repo, "rev-parse", "next")

			rulesPassFake(t, f.file)

			item := ruleAskOf(t, f.file, id)
			require.True(t, item.Rule.Gathered())
			assert.Equal(t, asks.AnswerOwner, item.Rule.Answer)
			assert.Contains(t, failed(item.Rule), "reviewer", "the stored member is the designer's")

			since := sinceFiling(t, item.Rule)
			assert.False(t, since.Held)
			assert.Equal(t, "T-1 seat designer now dev", since.Got)

			assert.Equal(t, asks.RuleShadow, item.Rule.Mode)
			assert.True(t, item.Open())
			assert.Equal(t, mainWas, f.git(f.repo, "rev-parse", "main"))
			assert.Equal(t, nextWas, f.git(f.repo, "rev-parse", "next"))
			assert.NotContains(t, loopEvents(t, f.file), "rule-taken")
			assert.NotContains(t, loopEvents(t, f.file), "loop-merged")
		})
	}
}

// A member's criteria set again after filing, by a seat of the author side: the item stored none, the ledger read again has them.
func TestRuleAcceptBatchCriteriaResetAfterFiling(t *testing.T) {
	f := newBatchFixture(t)
	f.land("T-1", "dev", "a.go")
	f.land("T-2", "dev#2", "b.go")
	f.review("T-4", "designer", task.VerdictAccept)

	id := f.decided()

	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err := zm(t, f.file, "task", "set", "T-2", "--criteria", "it works")
	require.NoError(t, err)
	t.Setenv("ZMINA_ROLE", "")

	rulesPassFake(t, f.file)

	item := ruleAskOf(t, f.file, id)
	assert.Equal(t, asks.AnswerOwner, item.Rule.Answer)
	assert.Equal(t, []string{"since filing"}, failed(item.Rule), "the stored member had none")
	assert.Equal(t, "T-2 criteria false now true", sinceFiling(t, item.Rule).Got)
}

// A member's criteria or check of its own replaced after filing by the same setter (the owner), the member keeping its worktree for
// the check: presence and setter read as filed, the value does not. Owner, the member and the field named.
func TestRuleAcceptBatchValueReplacedAfterFiling(t *testing.T) {
	for _, tc := range []struct{ flag, before, after, got string }{
		{"--criteria", "old requirement", "new requirement", "T-1 criteria changed"},
		{"--check", "true", "false", "T-1 check changed"},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			t.Setenv("CODEX_THREAD_ID", "")
			t.Setenv("ZMINA_ROLE", "")

			f := newBatchFixture(t)
			f.land("T-1", "dev", "a.go")
			f.review("T-2", "designer", task.VerdictAccept)

			store := cli.TaskStore(mustCrew(t, f.file))
			member, err := store.Get("T-1")
			require.NoError(t, err)
			member.Worktree = f.next
			require.NoError(t, store.Put(member))

			_, _, err = zm(t, f.file, "task", "set", "T-1", tc.flag, tc.before)
			require.NoError(t, err)

			id := f.decided()

			_, _, err = zm(t, f.file, "task", "set", "T-1", tc.flag, tc.after)
			require.NoError(t, err)

			rulesPassFake(t, f.file)

			item := ruleAskOf(t, f.file, id)
			assert.Equal(t, asks.AnswerOwner, item.Rule.Answer)
			assert.Equal(t, []string{"since filing"}, failed(item.Rule))
			assert.Equal(t, tc.got, sinceFiling(t, item.Rule).Got)
		})
	}
}

// A crew-file rename after filing that makes the reviewer one of the author side, either way round: the slices' seat folded into
// the reviewer's role, or the reviewer's into the slices'. The ledger reads the old names as their roles now, which is no move since
// filing; the names as they stand now hold the batch. A rename that keeps them apart still says yes.
func TestRuleAcceptBatchRenameMakesReviewerAnAuthor(t *testing.T) {
	for _, c := range []struct{ name, roles, got string }{
		{"dev into designer", "  designer:\n    was: [dev]\n", "designer"},
		{"designer into dev", "  dev:\n    was: [designer]\n", "designer, now dev"},
		{"designer into qa", "  dev:\n  qa:\n    was: [designer]\n", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newBatchFixture(t)
			f.land("T-1", "dev", "a.go")
			f.land("T-2", "dev", "b.go")
			f.review("T-4", "designer", task.VerdictAccept)

			id := f.decided()

			raw, err := os.ReadFile(f.file)
			require.NoError(t, err)
			require.Contains(t, string(raw), "  dev:\n  designer:\n")
			require.NoError(t, os.WriteFile(f.file, []byte(strings.Replace(string(raw), "  dev:\n  designer:\n", c.roles, 1)), 0o600))

			rulesPassFake(t, f.file)

			item := ruleAskOf(t, f.file, id)
			if c.got == "" {
				assert.Equal(t, asks.AnswerYes, item.Rule.Answer, "failed: %v", failed(item.Rule))

				return
			}

			assert.Equal(t, asks.AnswerOwner, item.Rule.Answer)
			assert.Equal(t, []string{"reviewer"}, failed(item.Rule))

			for _, x := range item.Rule.Facts {
				if x.Name == "reviewer" {
					assert.Equal(t, c.got, x.Got)
				}
			}
		})
	}
}
