package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/rule"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/task"
)

// A batch item keeps, when it is filed, what zmina reads of the branch: three members with their seats, closers, landed commits and
// the decided item still open on one, each landing with the commit it was made on, the review within base..head (not one of main), the landing still under way and the
// repository. Its rule's branch, head and base are as before, the snapshot reads back from the ask file as stored, and a pass keeps it.
func TestBatchFilingStoresSnapshot(t *testing.T) {
	f := newBatchFixture(t)
	base := f.git(f.repo, "rev-parse", "main")

	f.land("T-1", "dev", "a.go")
	c1 := f.git(f.next, "rev-parse", "HEAD")
	f.land("T-2", "dev#2", "b.go")
	c2 := f.git(f.next, "rev-parse", "HEAD")
	f.land("T-3", "dev", "c.go")
	c3 := f.git(f.next, "rev-parse", "HEAD")
	f.review("T-4", "designer", task.VerdictAccept)

	store := cli.TaskStore(mustCrew(t, f.file))
	_, err := store.Add(task.Task{ID: "T-5", Role: "dev", Asked: "slice T-5", Repo: "api", State: task.Open,
		Landing: &task.Landed{Into: "next", Commit: c3}}, time.Now())
	require.NoError(t, err)
	_, err = store.Add(task.Task{ID: "T-6", Role: "designer", Asked: "review next", Repo: "api", State: task.Done,
		Closed: &task.Closure{By: "designer", At: time.Now(), State: task.Done},
		Review: &task.Review{Branch: "next", Head: base, Round: 1, Verdict: task.VerdictAccept}}, time.Now())
	require.NoError(t, err)

	_, _, err = zm(t, f.file, "todo", "decided", "kept the old name", "--task", "T-1", "--reason", "fewer moves", "--from", "designer")
	require.NoError(t, err)

	id := f.decided()

	item := ruleAskOf(t, f.file, id)
	require.NotNil(t, item.Rule)
	assert.Equal(t, rule.KindAccept, item.Rule.Kind)
	assert.Equal(t, asks.RuleShadow, item.Rule.Mode)
	assert.Equal(t, "next", item.Rule.Branch)
	assert.Equal(t, c3, item.Rule.Head)
	assert.Equal(t, base, item.Rule.Base)

	// The repository is kept as routeRepo names it, links resolved (macOS's /var is /private/var).
	repo, err := filepath.EvalSymlinks(f.repo)
	require.NoError(t, err)

	none := rulework.ValueSum(nil) // no criteria and no check of its own: the digest of none, never empty
	want := &asks.Snapshot{
		Landed: []asks.LandedTask{
			{Task: "T-1", Status: "done", Seat: "dev", Closer: "dev", Commit: c1, Prev: base, CriteriaSum: none, CheckSum: none,
				OpenDecided: []string{"designer"}},
			{Task: "T-2", Status: "done", Seat: "dev#2", Closer: "dev#2", Commit: c2, Prev: c1, CriteriaSum: none, CheckSum: none},
			{Task: "T-3", Status: "done", Seat: "dev", Closer: "dev", Commit: c3, Prev: c2, CriteriaSum: none, CheckSum: none},
		},
		Reviews:  []asks.BranchReview{{Task: "T-4", Head: c3, Round: 1, Seat: "designer", Closer: "designer", Bound: true, Passes: true}},
		Landings: []asks.Landing{{Task: "T-5", Commit: c3}},
		Repo:     repo,
	}
	assert.Equal(t, want, item.Rule.Snapshot)

	rulesPassFake(t, f.file)

	item = ruleAskOf(t, f.file, id)
	require.True(t, item.Rule.Gathered())
	assert.Equal(t, want, item.Rule.Snapshot, "the pass keeps what was filed")
}

// A ledger with a file that does not load at filing stores no snapshot, and the lander is told; the item is filed with its branch,
// head and base all the same, and the pass says owner as before.
func TestBatchFilingUnreadableLedgerStoresNone(t *testing.T) {
	f := newBatchFixture(t)
	f.land("T-1", "dev", "a.go")
	f.land("T-2", "designer", "b.go")
	f.review("T-4", "designer", task.VerdictAccept)

	require.NoError(t, os.WriteFile(filepath.Join(cli.TaskStore(mustCrew(t, f.file)).Dir, "T-2.json"), []byte("{"), 0o600))

	out, errOut, err := zm(t, f.file, "todo", "decided", "--rule", "accept", "--branch", "next", "--repo", f.repo, "--reason", "reviewed",
		"--from", "dev")
	require.NoError(t, err)
	assert.Contains(t, errOut, "nothing stored: the rule will say owner (not read: task T-2.json)")

	item := ruleAskOf(t, f.file, strings.TrimSpace(out))
	require.NotNil(t, item.Rule)
	assert.Nil(t, item.Rule.Snapshot)
	assert.Equal(t, "next", item.Rule.Branch)
	assert.Equal(t, f.git(f.repo, "rev-parse", "next"), item.Rule.Head)
	assert.Equal(t, f.git(f.repo, "rev-parse", "main"), item.Rule.Base)

	rulesPassFake(t, f.file)

	assert.Equal(t, asks.AnswerOwner, ruleAskOf(t, f.file, item.ID).Rule.Answer)
}

// An item filed before snapshots (none on its rule) loads, and the rule says owner naming it: there is nothing stored to judge, and
// no gate runs for it. Its three members, review and green gate would have said yes before.
func TestBatchItemWithoutSnapshotSaysOwner(t *testing.T) {
	f := newBatchFixture(t)
	f.land("T-1", "dev", "a.go")
	f.land("T-2", "dev#2", "b.go")
	f.land("T-3", "dev", "c.go")
	f.review("T-4", "designer", task.VerdictAccept)

	id := f.decided()
	store := cli.AskStore(mustCrew(t, f.file))
	item, err := store.Get(id)
	require.NoError(t, err)
	require.NotNil(t, item.Rule.Snapshot)

	item.Rule.Snapshot = nil
	require.NoError(t, store.Put(item))

	raw, err := os.ReadFile(filepath.Join(store.Dir, id+".json"))
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "snapshot")

	env := &testLoopEnv{}
	rulesPassWith(t, f.file, env)

	item = ruleAskOf(t, f.file, id)
	assert.Equal(t, asks.AnswerOwner, item.Rule.Answer)
	assert.Nil(t, item.Rule.Snapshot)
	assert.Empty(t, env.checked, "no gate run on nothing stored")

	since := sinceFiling(t, item.Rule)
	assert.False(t, since.Held)
	assert.Equal(t, "nothing stored at filing", since.Got)
}

// An item filed by a build that kept a member's criteria and check as presence only loads, and the rule says owner naming the
// member: a value replaced since then could not be told.
func TestBatchItemPresenceOnlySaysOwner(t *testing.T) {
	f := newBatchFixture(t)
	f.land("T-1", "dev", "a.go")
	f.land("T-2", "dev#2", "b.go")
	f.review("T-4", "designer", task.VerdictAccept)

	id := f.decided()
	store := cli.AskStore(mustCrew(t, f.file))
	path := filepath.Join(store.Dir, id+".json")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"criteria_sum"`)

	old := regexp.MustCompile(`,\s*"(criteria_sum|check_sum)": "[0-9a-f]+"`).ReplaceAllString(string(raw), "")
	require.NotContains(t, old, "_sum")
	require.NoError(t, os.WriteFile(path, []byte(old), 0o600))

	rulesPassFake(t, f.file)

	item := ruleAskOf(t, f.file, id)
	assert.Equal(t, asks.AnswerOwner, item.Rule.Answer)
	assert.Equal(t, []string{"since filing"}, failed(item.Rule))
	assert.Equal(t, "T-1 criteria/check not stored at filing", sinceFiling(t, item.Rule).Got)
}

// The task form of accept stores no snapshot.
func TestTaskFormFilingStoresNoSnapshot(t *testing.T) {
	file := ruleCrew(t, "shadow", task.VerdictAccept)
	afterMergeTask(t, file, "T-1")

	_, errOut, err := zm(t, file, "todo", "decided", "--rule", "accept", "--task", "T-1", "--reason", "it was reviewed", "--from", "dev")
	require.NoError(t, err)
	assert.NotContains(t, errOut, "nothing stored")

	item := ruleAskOf(t, file, "A-1")
	require.NotNil(t, item.Rule)
	assert.Nil(t, item.Rule.Snapshot)
}
