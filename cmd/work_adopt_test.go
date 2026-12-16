package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func adoptWork(t *testing.T, file, id string) work.Work {
	t.Helper()

	w, err := worklist.WorkStore(mustCrew(t, file)).Get(id)
	require.NoError(t, err)

	return w
}

func ownedNames(w work.Work) []string {
	var out []string

	for _, o := range w.Adopted {
		out = append(out, workops.LooseItem{Branch: o.Branch, Worktree: baseOf(o.Worktree)}.Name()+" "+o.How)
	}

	return out
}

// baseOf is a worktree's directory's last name, "" for none.
func baseOf(dir string) string {
	if dir == "" {
		return ""
	}

	return filepath.Base(dir)
}

func listLoose(t *testing.T, file string) []workops.LooseItem {
	t.Helper()

	out, _, err := zm(t, file, "work", "ownerless", "--json")
	require.NoError(t, err)

	var items []workops.LooseItem
	require.NoError(t, json.Unmarshal([]byte(out), &items))

	return items
}

func looseNames(items []workops.LooseItem) []string {
	var out []string

	for _, l := range items {
		out = append(out, workops.LooseItem{Branch: l.Branch, Worktree: baseOf(l.Worktree)}.Name())
	}

	slices.Sort(out)

	return out
}

// The listing names every branch and worktree no task and no work owns, never a line, a task's own or a kept copy, each with
// where its work stands; --adopt gives the sure ones their works, keeps the rest in one work with one check for the owner, and
// removes nothing; zmina work adopt takes one by hand off the work that keeps it.
func TestWorkOwnerlessListsAndAdoptsThePile(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")

	commitOn := func(branch, name string) {
		git(repo, "checkout", "-q", "-b", branch, "main")
		require.NoError(t, os.WriteFile(filepath.Join(repo, name), []byte(name), 0o600))
		git(repo, "add", name)
		git(repo, "commit", "-q", "-m", name)
		git(repo, "checkout", "-q", "main")
	}

	commitOn("ui/board", "board") // a hand-made branch with work main has not
	commitOn("next-t-1", "batch") // a batch named after a task of a work
	commitOn("old", "old")        // made by hand and merged since
	git(repo, "merge", "-q", "--no-ff", "-m", "merge old", "old")
	git(repo, "branch", "zmina-preserve/T-9-abcdef12", "main") // a dropped task's kept work
	agent := filepath.Join(filepath.Dir(file), "agent-x")
	git(repo, "worktree", "add", "-q", "-b", "worktree-agent-x", agent, "main") // an agent's worktree
	gate := filepath.Join(filepath.Dir(file), loop.GateDirName, "api-1a2b3c4d")
	git(repo, "worktree", "add", "-q", "--detach", gate, "main") // the merge gate's, kept between its runs: no work
	oldGate := filepath.Join(filepath.Dir(file), loop.TempGateDirName, "api-1a2b3c4d")
	git(repo, "worktree", "add", "-q", "--detach", oldGate, "main") // one an earlier zmina left in the temp dir: no work either

	items := listLoose(t, file)
	assert.Equal(t, []string{"branch next-t-1", "branch old", "branch ui/board", "worktree agent-x (branch worktree-agent-x)"},
		looseNames(items))

	byName := map[string]workops.LooseItem{}
	for _, l := range items {
		byName[l.Branch] = l
	}

	assert.Equal(t, "1 commit not in main", byName["ui/board"].In)
	assert.Equal(t, "in main (merge)", byName["old"].In)
	assert.Equal(t, []string{"W-1"}, byName["next-t-1"].Works)
	assert.Equal(t, "its name names T-1", byName["next-t-1"].Why)
	assert.Empty(t, byName["ui/board"].Works)
	assert.Equal(t, "no task names it or landed in it", byName["ui/board"].Why)

	out, _, err := zm(t, file, "work", "ownerless")
	require.NoError(t, err)
	assert.Contains(t, out, "branch next-t-1 ")
	assert.Contains(t, out, " → W-1 (its name names T-1)")
	assert.Contains(t, out, "branch ui/board ")
	assert.Contains(t, out, " · 1 commit not in main → unsure: no task names it or landed in it")
	assert.Contains(t, out, "4 ownerless, 1 of them sure of their work")

	out, _, err = zm(t, file, "work", "ownerless", "--adopt")
	require.NoError(t, err)
	assert.Contains(t, out, "W-1 adopted branch next-t-1 (its name names T-1)")
	assert.Contains(t, out, "W-2 keeps branch ui/board")
	assert.Contains(t, out, "W-2: 3 unsure, kept by W-2; the owner is asked once, A-1")
	assert.Equal(t, 1, linesWith(t, file, "zmina made W-2 to keep the branches and worktrees no task or work owns"),
		"the work zmina made is told at once, not left with no step")

	assert.Equal(t, []string{"branch next-t-1 pile"}, ownedNames(adoptWork(t, file, "W-1")))
	keep := adoptWork(t, file, "W-2")
	assert.Equal(t, workops.KeepsWork, keep.Title)
	kept := ownedNames(keep)
	slices.Sort(kept)
	assert.Equal(t, []string{"branch old pile", "branch ui/board pile", "worktree agent-x (branch worktree-agent-x) pile"}, kept)

	all, _, err := cli.AskStore(mustCrew(t, file)).Scan()
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, asks.Check, all[0].Kind)
	assert.Equal(t, "W-2", all[0].Work)
	assert.Equal(t, "3 branches and worktrees have no work", all[0].Title)
	assert.Contains(t, all[0].Text, "nothing was removed")
	assert.Contains(t, all[0].Text, "branch ui/board ")

	assert.Empty(t, listLoose(t, file), "every one has its work now")

	for _, b := range []string{"ui/board", "next-t-1", "old", "worktree-agent-x"} {
		assert.NotEmpty(t, testgit.Run(t, repo, "branch", "--list", b), "nothing removed: "+b)
	}

	assert.DirExists(t, agent)

	// A second pass finds nothing and asks nothing.
	out, _, err = zm(t, file, "work", "ownerless", "--adopt")
	require.NoError(t, err)
	assert.Equal(t, "every branch and worktree has its task or its work\n", out)

	// By hand: the branch goes where it belongs, and the work that kept it lets it go.
	out, _, err = zm(t, file, "work", "adopt", "W-1", "--branch", "ui/board", "--repo", repo)
	require.NoError(t, err)
	assert.Contains(t, out, "W-1 adopted branch ui/board in ")
	assert.Contains(t, out, "W-2 let go of it")

	out, _, err = zm(t, file, "work", "adopt", "W-1", "--worktree", agent)
	require.NoError(t, err)
	assert.Contains(t, out, "W-1 adopted worktree ")
	assert.Contains(t, out, "agent-x (branch worktree-agent-x) in ")
	assert.Contains(t, out, "W-2 let go of it")

	assert.Equal(t, []string{"branch next-t-1 pile", "branch ui/board hand", "worktree agent-x (branch worktree-agent-x) hand"},
		ownedNames(adoptWork(t, file, "W-1")))
	assert.Equal(t, []string{"branch old pile"}, ownedNames(adoptWork(t, file, "W-2")))

	out, _, err = zm(t, file, "work", "adopt", "W-1", "--branch", "ui/board", "--repo", repo)
	require.NoError(t, err)
	assert.Equal(t, "W-1 owns branch ui/board already\n", out)

	// What adopt refuses.
	_, _, err = zm(t, file, "work", "adopt", "W-1", "--branch", "gone", "--repo", repo)
	require.ErrorContains(t, err, "has no branch gone")
	_, _, err = zm(t, file, "work", "adopt", "W-1", "--branch", "main", "--repo", repo)
	require.ErrorContains(t, err, "main is the main line")
	_, _, err = zm(t, file, "work", "adopt", "W-1", "--worktree", repo)
	require.ErrorContains(t, err, "is the repository's main checkout")
	_, _, err = zm(t, file, "work", "adopt", "W-1", "--worktree", filepath.Dir(file))
	require.Error(t, err)
	_, _, err = zm(t, file, "work", "adopt", "W-1", "--branch", "old", "--worktree", agent)
	require.ErrorContains(t, err, "name one")
	_, _, err = zm(t, file, "work", "adopt", "W-9", "--branch", "old", "--repo", repo)
	require.ErrorIs(t, err, work.ErrNotFound)
}

// A task landed in an integration branch makes the works it is a step of own that branch; the work shows it, and the listing of
// the ownerless does not name it.
func TestTaskLandAdoptsTheBatchBranchForItsWorks(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")
	tk := afterMergeTask(t, file, "T-1")
	require.Equal(t, []string{"W-1"}, tk.Works)

	git(repo, "branch", "next", "main")
	assert.Equal(t, []string{"branch next"}, looseNames(listLoose(t, file)), "made outside a task: nobody's")

	t.Chdir(tk.Worktree)
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err := zm(t, file, "task", "land", "T-1", "--into", "next")
	require.NoError(t, err)

	w := adoptWork(t, file, "W-1")
	require.Len(t, w.Adopted, 1)
	assert.Equal(t, "next", w.Adopted[0].Branch)
	assert.Equal(t, work.OwnedLand, w.Adopted[0].How)
	assert.Equal(t, "T-1", w.Adopted[0].From)
	assert.True(t, workops.SameDir(repo, w.Adopted[0].Repo))

	assert.Empty(t, listLoose(t, file))

	out, _, err := zm(t, file, "work", "show", "W-1")
	require.NoError(t, err)
	assert.Contains(t, out, "\nowns\n  branch next in ")
	assert.Contains(t, out, "(land: T-1)")
}

// A branch an earlier landing put a task in is that task's work's, sure; a branch named after a task of no work is unsure.
func TestWorkOwnerlessPlacesByLandingAndNeedsAWork(t *testing.T) {
	file, git := afterMergeCrew(t)
	repo := filepath.Join(filepath.Dir(file), "api")

	git(repo, "branch", "batch-a", "main")
	git(repo, "branch", "t-1-copy", "main")

	c := mustCrew(t, file)
	tk := afterMergeTask(t, file, "T-1")
	tk.Landed = &task.Landed{Into: "batch-a", Commit: strings.Repeat("a", 40)}
	require.NoError(t, cli.TaskStore(c).Put(tk))

	byName := map[string]workops.LooseItem{}
	for _, l := range listLoose(t, file) {
		byName[l.Branch] = l
	}

	assert.Equal(t, []string{"W-1"}, byName["batch-a"].Works)
	assert.Equal(t, "T-1 landed in it", byName["batch-a"].Why)

	tk.Works = nil
	require.NoError(t, cli.TaskStore(c).Put(tk))

	byName = map[string]workops.LooseItem{}
	for _, l := range listLoose(t, file) {
		byName[l.Branch] = l
	}

	assert.Empty(t, byName["t-1-copy"].Works)
	assert.Equal(t, "its name names T-1, and T-1 is a step of no work here", byName["t-1-copy"].Why)
}

// The daily sweep tells the dispatcher of branches and worktrees no work owns, each once.
func TestTickSweepTellsOfTheOwnerlessOnce(t *testing.T) {
	sc := newSweepCrew(t, "worktree_gc: daily\n")
	testgit.Run(t, sc.repo, "branch", "hand-made", "main")

	signals := func() string {
		st, err := shift.Read(mustCrew(t, sc.file).StateDir())
		require.NoError(t, err)

		return strings.Join(st.Signals, "\n")
	}

	out, _, err := zm(t, sc.file, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "worktree sweep: 1 new ownerless, the dispatcher is told")
	assert.Contains(t, signals(), "worktree sweep: 1 new branch or worktree no work owns: branch hand-made")

	sc.setSweptAt(t, time.Now().Add(-25*time.Hour))

	out, _, err = zm(t, sc.file, "tick")
	require.NoError(t, err)
	assert.NotContains(t, out, "new ownerless", "told once")

	testgit.Run(t, sc.repo, "branch", "hand-2", "main")
	sc.setSweptAt(t, time.Now().Add(-25*time.Hour))

	out, _, err = zm(t, sc.file, "tick")
	require.NoError(t, err)
	assert.Contains(t, out, "worktree sweep: 1 new ownerless, the dispatcher is told")
	assert.Contains(t, signals(), "branch hand-2")
}
