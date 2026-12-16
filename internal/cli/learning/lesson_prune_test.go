package learning_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/learning"
	"github.com/iamnikolie/zmina/internal/cli/ops/itemview"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pruneCrew is a crew with lessons and pruning per top, its agentic-os carrying two merged lessons on origin.
func pruneCrew(t *testing.T, top string) (file, origin, checkout string) {
	t.Helper()

	file = testCrew(t, "  dev:\n")
	origin, checkout = lessonsRepo(t)
	withTop(t, file, "agents: "+filepath.Join(checkout, "agents")+"\n"+top)

	add := func(id, rel, line string) {
		full := filepath.Join(checkout, rel)
		raw, err := os.ReadFile(full)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(full, append(raw, []byte(line+"\n")...), 0o644))
		testgit.Run(t, checkout, "commit", "-q", "-am", "A rule\n\nWhy: once\nLesson: "+id)
	}

	add("LS-1", "CLAUDE.md", "- Run tools/old.sh before a release.")
	add("LS-2", "agents/dev/AGENT.md", "- Name the worktree in a result.")
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "RELEASE.md"), []byte("make release; old.sh is gone\n"), 0o644))
	testgit.Run(t, checkout, "add", ".")
	testgit.Run(t, checkout, "commit", "-q", "-m", "release notes")
	testgit.Run(t, checkout, "push", "-q", "origin", "main")

	return file, origin, checkout
}

// withPruneSeat answers the prune seat: LS-1 stale, LS-2 kept; the checker passes LS-1.
func withPruneSeat(t *testing.T) *int {
	t.Helper()

	calls := 0
	was := (*learning.LessonSeat)
	t.Cleanup(func() { *learning.LessonSeat = was })

	*learning.LessonSeat = func(string) lesson.Seat {
		return func(_ context.Context, _, _, schema string, _ float64) ([]byte, error) {
			calls++

			var structured any = lesson.PrunePlan{Rules: []lesson.RuleVerdict{
				{ID: "LS-1", Verdict: lesson.PruneStale, EvidencePath: "RELEASE.md", Evidence: "old.sh is gone",
					Edits: []lesson.Edit{{File: "CLAUDE.md", Old: "- Run tools/old.sh before a release.\n"}}, Reason: "gone"},
				{ID: "LS-2", Verdict: lesson.PruneKeep, Reason: "holds"},
			}}
			if schema == lesson.PruneCheckSchema {
				structured = map[string]any{"checks": []lesson.Check{{ID: "LS-1", OK: true, Reason: "fine"}}}
			}

			raw, _ := json.Marshal(structured)

			return json.Marshal(map[string]any{"subtype": "success", "total_cost_usd": 0.5,
				"structured_output": json.RawMessage(raw)})
		}
	}

	return &calls
}

func TestLessonPruneIsOffByDefault(t *testing.T) {
	file, _, _ := pruneCrew(t, "lessons: on\n")
	calls := withPruneSeat(t)

	_, _, err := zm(t, file, "lesson", "prune")
	require.ErrorContains(t, err, "pruning is off")
	assert.Zero(t, *calls)

	c := mustCrew(t, file)
	assert.False(t, lesson.PruneDue(c, lesson.PruneState{}, lesson.RunState{}, time.Now()))
	assert.Empty(t, lesson.PruneDoctor(c))
}

// A pass by hand: the removal is one commit on a pushed branch, the owner's todo names the rule, its verdict, its
// evidence and each file's size before and after; nothing merges it. Merged on the forge, the todo closes and the
// checkout catches up.
func TestLessonPruneEndToEnd(t *testing.T) {
	file, origin, checkout := pruneCrew(t, "lessons:\n  prune: on\n")
	calls := withPruneSeat(t)

	before := len(testgit.Run(t, checkout, "show", "origin/main:CLAUDE.md")) + 1

	out, _, err := zm(t, file, "lesson", "prune")
	require.NoError(t, err)
	assert.Equal(t, 2, *calls, "the seat and the checker")
	assert.Contains(t, out, "LS-1 stale (CLAUDE.md")
	assert.Contains(t, out, "read 2 of 2 lesson rules, kept 1")
	assert.Contains(t, out, "cost $1.00")

	branch := testgit.Run(t, origin, "for-each-ref", "--format=%(refname:short)", "refs/heads/lessons/")
	require.NotEmpty(t, branch)
	assert.Equal(t, "1", testgit.Run(t, origin, "rev-list", "--count", "main.."+branch), "one commit a rule")
	assert.Contains(t, testgit.Run(t, origin, "show", "main:CLAUDE.md"), "old.sh", "nothing merged")

	c := mustCrew(t, file)
	pst, err := lesson.LoadPruneState(itemview.LessonDir(c))
	require.NoError(t, err)
	require.NotNil(t, pst.Open)
	assert.Equal(t, []string{"LS-1"}, pst.Open.Applied)
	assert.Contains(t, pst.Reviewed, "LS-2", "a kept rule is read again last")

	lst, err := lesson.LoadState(itemview.LessonDir(c))
	require.NoError(t, err)
	assert.Nil(t, lst.Open, "the lessons' own record never holds the prune MR")

	var text string

	a := over(&cli.App{Out: os.Stdout, Err: os.Stderr, CrewFile: file})
	require.NoError(t, a.ReadState(func(s *shift.Shift) error {
		ask, err := cli.AskStore(s.Crew).Get(pst.Open.Todo)
		require.NoError(t, err)
		text = ask.Text

		return nil
	}))

	after := before - len("- Run tools/old.sh before a release.\n")
	assert.Contains(t, text, "zmina never merges it")
	assert.Contains(t, text, "- LS-1 stale (CLAUDE.md): - Run tools/old.sh before a release. Evidence: old.sh is gone (RELEASE.md)")
	assert.Contains(t, text, "- CLAUDE.md "+strconv.Itoa(before)+" -> "+strconv.Itoa(after)+" bytes (-37, about 9 tokens on every seat's turn)")

	ls, _, err := zm(t, file, "ls")
	require.NoError(t, err)
	assert.Contains(t, ls, "prune MR open "+branch)

	// The next pass waits for this MR.
	_, _, err = zm(t, file, "lesson", "prune")
	require.ErrorContains(t, err, "waits on the owner")

	usage, _, err := zm(t, file, "usage", "--since", "24h")
	require.NoError(t, err)
	assert.Contains(t, usage, "Lessons triage $1.00", "the pass counts with the lessons")

	// The owner merges it with a squash and the source branch goes; the hourly look settles it.
	other := filepath.Join(t.TempDir(), "other")
	testgit.Run(t, filepath.Dir(other), "clone", "-q", origin, other)
	testgit.Run(t, other, "merge", "-q", "--squash", "origin/"+branch)
	testgit.Run(t, other, "commit", "-q", "-m", "Prune rules")
	testgit.Run(t, other, "push", "-q", "origin", "main", ":"+branch)

	a.PruneBeat(time.Now().Add(lesson.CheckEvery))

	pst, err = lesson.LoadPruneState(itemview.LessonDir(c))
	require.NoError(t, err)
	assert.Nil(t, pst.Open)

	todo, _, err := zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.NotContains(t, todo, lesson.PruneTodoTitle)
	assert.NotContains(t, testgit.Run(t, checkout, "show", "HEAD:CLAUDE.md"), "old.sh", "caught up")
}

func TestPruneDue(t *testing.T) {
	c := &crew.Crew{Lessons: crew.Lessons{On: true, At: "06:00", Prune: crew.Prune{On: true, Day: "mon"}}}
	monday := time.Date(2026, 11, 30, 6, 30, 0, 0, c.Location())
	require.Equal(t, time.Monday, monday.Weekday())

	none := lesson.RunState{}
	assert.True(t, lesson.PruneDue(c, lesson.PruneState{}, none, monday))
	assert.False(t, lesson.PruneDue(c, lesson.PruneState{LastRun: monday.AddDate(0, 0, -7).Add(time.Hour)}, none, monday.Add(-time.Hour)),
		"before its time on its day")
	assert.True(t, lesson.PruneDue(c, lesson.PruneState{}, none, monday.Add(-time.Hour)), "never run: the first beat after it is on")
	assert.True(t, lesson.PruneDue(c, lesson.PruneState{LastRun: monday.AddDate(0, 0, -7)}, none, monday), "last week's")
	assert.False(t, lesson.PruneDue(c, lesson.PruneState{LastRun: monday.Add(-10 * time.Minute)}, none, monday), "ran this week")
	assert.True(t, lesson.PruneDue(c, lesson.PruneState{LastRun: monday.AddDate(0, 0, -7)}, none, monday.AddDate(0, 0, 3)),
		"a machine asleep on Monday runs it later in the week")
	assert.False(t, lesson.PruneDue(c, lesson.PruneState{LastRun: monday}, none, monday.AddDate(0, 0, 6)), "once a week")
	assert.False(t, lesson.PruneDue(c, lesson.PruneState{Open: &lesson.Open{Branch: "lessons/prune-x"}}, none, monday), "an MR open")
	assert.False(t, lesson.PruneDue(c, lesson.PruneState{Held: "refused"}, none, monday), "held")
	assert.False(t, lesson.PruneDue(c, lesson.PruneState{}, lesson.RunState{Running: monday.Add(-time.Minute)}, monday), "the triage runs")

	off := &crew.Crew{Lessons: crew.Lessons{Prune: crew.Prune{On: true}}}
	assert.False(t, lesson.PruneDue(off, lesson.PruneState{}, none, monday), "the lessons block off")
}

func TestPruneReaders(t *testing.T) {
	cfg := lesson.Config{Repo: "/os", Agents: "/os/agents", Roles: []string{"dev", "ops"}, Targets: map[string]string{"ops": "docs/ops.md"}}

	assert.Equal(t, "every seat's turn", lesson.Readers(cfg, "CLAUDE.md"))
	assert.Equal(t, "each turn of dev", lesson.Readers(cfg, "agents/dev/AGENT.md"))
	assert.Equal(t, "each turn of ops", lesson.Readers(cfg, "docs/ops.md"))
	assert.Equal(t, "a turn that loads the skill review", lesson.Readers(cfg, "skills/review/SKILL.md"))
}

// A pass that fails before it cuts its branch leaves a branch of that name alone, the dry run's as the real one's:
// it is someone else's, maybe with work nobody pushed.
func TestLessonPruneNeverDeletesABranchItDidNotCut(t *testing.T) {
	file, _, checkout := pruneCrew(t, "lessons:\n  prune: on\n")
	calls := withPruneSeat(t)

	theirs := lesson.PruneBranchPrefix + time.Now().Format("2006-01-02")
	testgit.Run(t, checkout, "branch", theirs, "main")
	tip := testgit.Run(t, checkout, "rev-parse", theirs)
	testgit.Run(t, checkout, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))

	for _, args := range [][]string{{"lesson", "prune", "--dry-run"}, {"lesson", "prune"}} {
		_, _, err := zm(t, file, args...)
		require.Error(t, err, args)
		assert.Equal(t, tip, testgit.Run(t, checkout, "rev-parse", "--verify", "-q", "refs/heads/"+theirs), args)
	}

	assert.Zero(t, *calls, "no seat ran")
}

// Today's name taken, the pass takes the next one; its worktree cannot be added: the pass cuts no branch, and the one
// of today's name it found is left as it was.
func TestLessonPruneFailedWorktreeKeepsTheBranchItFound(t *testing.T) {
	file, _, checkout := pruneCrew(t, "lessons:\n  prune: on\n")
	calls := withPruneSeat(t)

	theirs := lesson.PruneBranchPrefix + time.Now().Format("2006-01-02")
	testgit.Run(t, checkout, "branch", theirs, "main")
	tip := testgit.Run(t, checkout, "rev-parse", theirs)

	work := filepath.Join(itemview.LessonDir(mustCrew(t, file)), "work")
	require.NoError(t, os.MkdirAll(work, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(work, strings.ReplaceAll(theirs, "/", "-")+"-2"), []byte("x"), 0o644))

	for _, args := range [][]string{{"lesson", "prune", "--dry-run"}, {"lesson", "prune"}} {
		_, _, err := zm(t, file, args...)
		require.ErrorContains(t, err, "worktree add", args)
		assert.Equal(t, tip, testgit.Run(t, checkout, "rev-parse", "--verify", "-q", "refs/heads/"+theirs), args)
		assert.Empty(t, testgit.Run(t, checkout, "branch", "--list", theirs+"-2"), "no branch of its own left: %v", args)
	}

	assert.Zero(t, *calls, "no seat ran")
}

// Another creator puts an unpushed commit on the pass's branch name before the worktree is added (cutting the name
// first, or replacing the pass's branch): after the whole command, that commit still has a branch, and nothing went
// to origin.
func TestLessonPruneKeepsForeignWorkOnItsBranchName(t *testing.T) {
	file, origin, repo := pruneCrew(t, "lessons:\n  prune: on\n")
	withPruneSeat(t)

	branch := lesson.PruneBranchPrefix + time.Now().Format("2006-01-02")
	base := testgit.Run(t, repo, "rev-parse", "main")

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
  if [ "$6" = -b ]; then
    "$MOVE_GIT" -C "$2" branch "$7" "$MOVE_TIP" || exit 91
  else
    old=$("$MOVE_GIT" -C "$2" rev-parse "$7") || exit 92
    "$MOVE_GIT" -C "$2" update-ref -d "refs/heads/$7" "$old" || exit 93
    "$MOVE_GIT" -C "$2" branch "$7" "$MOVE_TIP" || exit 94
  fi
fi
exec "$MOVE_GIT" "$@"
`
	require.NoError(t, os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755))
	t.Setenv("MOVE_GIT", real)
	t.Setenv("MOVE_TIP", foreign)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	_, _, err = zm(t, file, "lesson", "prune")
	require.Error(t, err)

	assert.Empty(t, testgit.Run(t, origin, "for-each-ref", "--format=%(objectname)", "refs/heads/"+branch))
	assert.NotEmpty(t, testgit.Run(t, repo, "for-each-ref", "--format=%(objectname)", "--contains", foreign, "refs/heads/"),
		"the other creator's unpushed commit keeps a branch")
}

// A rule zmina landed is on probation: the prune pass leaves it out (a removal would leave the lesson merged with its
// lines gone, free to land again), and zmina lesson revert waits while a pass works the repository.
func TestLessonPruneLeavesARuleOnProbationAndRevertWaitsForAPass(t *testing.T) {
	file, origin, checkout := pruneCrew(t, "lessons:\n  prune: on\n")
	calls := withPruneSeat(t)
	t.Setenv("ZMINA_ROLE", "")

	c := mustCrew(t, file)
	landed := testgit.Run(t, checkout, "log", "-1", "--format=%H", "--grep=^Lesson: LS-1$", "origin/main")
	require.NotEmpty(t, landed)

	l, err := itemview.LessonStore(c).Add(lesson.Lesson{Rule: "Run tools/old.sh before a release", Why: "once", Applies: lesson.Every},
		time.Now())
	require.NoError(t, err)
	require.Equal(t, "LS-1", l.ID)

	l.State, l.Commit, l.Landed = lesson.Merged, landed, time.Now()
	require.NoError(t, itemview.LessonStore(c).Put(l))

	out, _, err := zm(t, file, "lesson", "prune")
	require.NoError(t, err)
	assert.Equal(t, 1, *calls, "the seat only: it kept the one rule it was given")
	assert.Contains(t, out, "read 1 of 2 lesson rules (1 more on probation, left for later), kept 1")
	assert.NotContains(t, out, "LS-1 stale")
	assert.Empty(t, testgit.Run(t, origin, "for-each-ref", "refs/heads/lessons/"), "nothing to put to the owner")
	assert.Contains(t, testgit.Run(t, origin, "show", "main:CLAUDE.md"), "old.sh")

	pst, err := lesson.LoadPruneState(itemview.LessonDir(c))
	require.NoError(t, err)
	assert.NotContains(t, pst.Reviewed, "LS-1", "read once its probation is over")

	pst.Running = time.Now()
	require.NoError(t, lesson.SavePruneState(itemview.LessonDir(c), pst))

	tip := testgit.Run(t, origin, "rev-parse", "main")

	_, _, err = zm(t, file, "lesson", "revert", "LS-1")
	require.ErrorContains(t, err, "a prune pass is going since")
	assert.Equal(t, tip, testgit.Run(t, origin, "rev-parse", "main"), "nothing pushed")

	got, err := itemview.LessonStore(c).Get("LS-1")
	require.NoError(t, err)
	assert.Equal(t, lesson.Merged, got.State)

	// Once the pass is over the revert goes.
	pst.Running = time.Time{}
	require.NoError(t, lesson.SavePruneState(itemview.LessonDir(c), pst))

	out, _, err = zm(t, file, "lesson", "revert", "LS-1")
	require.NoError(t, err)
	assert.Contains(t, out, "LS-1 reverted on main")
}
