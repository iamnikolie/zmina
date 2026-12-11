package loop

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/task"
)

const repo = "/src/acme"

// fakeGit is the repository as the loop sees it through git: main's commit and checkout, the commits main has, each
// worktree's head, and what the gate's merge gives.
type fakeGit struct {
	main, branch, status string
	has                  map[string]bool   // commits main has
	heads                map[string]string // worktree -> HEAD
	mergeOf              map[string]string // the gate's merge -> the head it merged
	conflict             string            // files a merge conflicts in
	merges               int
	gates                map[string]bool // the gate worktrees git lists
	adds, prunes         int             // worktrees added, worktree prune runs
	stray                string          // what git status --porcelain --ignored says in a gate worktree until clean runs
	resetErr             error           // checkout --detach --force fails in a gate worktree
	addErr               error           // worktree add fails
	leave, keepHead      bool            // clean leaves what stray says; checkout leaves HEAD where it is
	onGate               func()          // runs while the gate merges, as if it took long
	ffs                  []string
	calls                []string
	lastMerged           string            // the head the gate's last merge took
	trees                map[string]string // commit -> tree, for rev-parse <c>^{tree}
	mergeTree            map[string]string // head -> what merge-tree says of it (a conflict)
}

func newGit() *fakeGit {
	return &fakeGit{main: "base1", branch: "main", has: map[string]bool{"base1": true}, heads: map[string]string{},
		mergeOf: map[string]string{}, gates: map[string]bool{}}
}

func (g *fakeGit) run(dir string, args ...string) (string, error) {
	g.calls = append(g.calls, dir+": git "+strings.Join(args, " "))
	cmd := strings.Join(args, " ")

	switch {
	case dir == repo && cmd == "symbolic-ref --short -q HEAD":
		return g.branch + "\n", nil
	case dir == repo && cmd == "status --porcelain":
		return g.status, nil
	case dir == repo && cmd == "rev-parse --verify main", dir == repo && cmd == "rev-parse --verify HEAD":
		return g.main + "\n", nil
	case args[0] == "merge-base":
		if g.has[args[2]] {
			return "", nil
		}

		return "", errors.New("exit status 1")
	case args[0] == "worktree" && args[1] == "add":
		if g.addErr != nil {
			return "fatal: cannot add", g.addErr
		}

		g.adds++
		g.gates[args[3]], g.heads[args[3]] = true, args[4]

		return "", nil
	case dir == repo && cmd == "worktree list --porcelain":
		out := "worktree " + repo + "\nHEAD " + g.main + "\nbranch refs/heads/main\n\n"
		for _, d := range slices.Sorted(maps.Keys(g.gates)) {
			out += "worktree " + d + "\nHEAD " + g.heads[d] + "\ndetached\n\n"
		}

		return out, nil
	case args[0] == "worktree" && args[1] == "prune":
		g.prunes++

		return "", nil
	case args[0] == "worktree":
		return "", nil
	case g.gates[dir] && cmd == "rev-parse --show-toplevel":
		return dir + "\n", nil
	case g.gates[dir] && cmd == "checkout --detach --force "+args[len(args)-1]:
		if g.resetErr != nil {
			return "fatal: cannot checkout", g.resetErr
		}

		if !g.keepHead {
			g.heads[dir] = args[len(args)-1]
		}

		return "", nil
	case g.gates[dir] && cmd == "clean -ffdx":
		if !g.leave {
			g.stray = ""
		}

		return "", nil
	case g.gates[dir] && cmd == "status --porcelain --ignored":
		return g.stray, nil
	case g.gates[dir] && args[0] == "rev-parse" && strings.HasSuffix(args[2], "^{commit}"):
		return strings.TrimSuffix(args[2], "^{commit}") + "\n", nil
	case g.gates[dir] && args[0] == "merge" && args[1] == "--no-ff":
		g.merges++
		g.lastMerged = args[len(args)-1]
		g.mergeOf[fmt.Sprintf("merge%d", g.merges)] = args[len(args)-1]
		g.heads[dir] = fmt.Sprintf("merge%d", g.merges)

		if g.onGate != nil {
			g.onGate()
		}

		if g.conflict != "" {
			return "CONFLICT (content): Merge conflict", errors.New("exit status 1")
		}

		return "", nil
	case g.gates[dir] && cmd == "diff --name-only --diff-filter=U":
		return g.conflict, nil
	case g.gates[dir] && cmd == "rev-parse --verify HEAD^{tree}":
		if tree, ok := g.trees[g.lastMerged]; ok {
			return tree + "\n", nil
		}
	case args[0] == "rev-parse" && strings.HasSuffix(args[2], "^{tree}"):
		if tree, ok := g.trees[strings.TrimSuffix(args[2], "^{tree}")]; ok {
			return tree + "\n", nil
		}
	case args[0] == "merge-tree":
		if out, ok := g.mergeTree[args[len(args)-1]]; ok {
			return out, errors.New("exit status 1")
		}

		return "abc1234\n", nil
	case g.gates[dir] && cmd == "rev-parse --verify HEAD":
		return g.heads[dir] + "\n", nil
	case args[0] == "merge" && args[1] == "--abort":
		return "", nil
	case dir == repo && args[0] == "merge" && args[1] == "--ff-only":
		g.ffs = append(g.ffs, args[2])
		g.main, g.has[args[2]], g.has[g.mergeOf[args[2]]] = args[2], true, true

		return "", nil
	case cmd == "rev-parse --verify HEAD":
		if h, ok := g.heads[dir]; ok {
			return h + "\n", nil
		}
	}

	return "", fmt.Errorf("fake git: no answer to %q in %s", cmd, dir)
}

type fakeEnv struct {
	git    *fakeGit
	now    time.Time
	verify error
	// verifies, when set, are the errors of the gate's make verify runs in turn (nil passes); mainRed is make verify on main alone.
	verifies []error
	mainRed  error
	onMake   func(target string)
	made     []string
	removed  []string
	// locked says the gate's fixed directory is held by another gate: this one gets a directory of its own, which release takes
	// away. gateDirs is the directory each gate got, in turn.
	locked   bool
	gateDirs []string
	released int
}

// gateDir is the gate's fixed directory in the fake.
const gateDir = "/tmp/zmina-gate/acme-1a2b3c4d"

func (e *fakeEnv) Git(_ context.Context, dir string, args ...string) (string, error) {
	return e.git.run(dir, args...)
}

func (e *fakeEnv) Make(_ context.Context, dir, target string) (string, error) {
	e.made = append(e.made, target+" in "+dir)

	if e.onMake != nil {
		e.onMake(target)
	}

	if target == "verify" && e.git.lastMerged == e.git.main {
		if e.mainRed != nil {
			return "--- FAIL: TestSomething\nFAIL\n", &Failed{Err: e.mainRed, Lines: "--- FAIL: TestSomething"}
		}

		return "ok\n", nil
	}

	if target == "verify" && len(e.verifies) > 0 {
		err := e.verifies[0]
		e.verifies = e.verifies[1:]

		if err != nil {
			return "--- FAIL: TestSomething\nFAIL\n", &Failed{Err: err, Lines: "--- FAIL: TestSomething"}
		}

		return "ok\n", nil
	}

	if target == "verify" && e.verify != nil {
		return "--- FAIL: TestSomething\nFAIL\n", e.verify
	}

	return "ok\n", nil
}

func (e *fakeEnv) GateDir(string) (string, func(), error) {
	dir := gateDir
	if e.locked {
		dir = fmt.Sprintf("/tmp/zmina-loop-%d", len(e.gateDirs))
	}

	e.gateDirs = append(e.gateDirs, dir)

	return dir, func() {
		e.released++

		if e.locked {
			_ = e.Remove(dir)
		}
	}, nil
}

// Remove takes dir away, and the worktree in it with it.
func (e *fakeEnv) Remove(dir string) error {
	e.removed = append(e.removed, dir)
	delete(e.git.gates, dir)
	delete(e.git.heads, dir)

	return nil
}

func (e *fakeEnv) Now() time.Time { return e.now }

type fakeCrew struct {
	tasks       map[string]task.Task
	on          bool
	putErr      func(t task.Task) error
	sendBackErr error
	sentBack    []string
	asks        map[string]bool
	events      []string
	filed       []string
	told        []string
}

func (c *fakeCrew) File(t task.Task, title, _ string) (string, error) {
	id := fmt.Sprintf("T-%d", 9+len(c.filed))
	c.filed = append(c.filed, id+" "+title)
	c.tasks[id] = task.Task{ID: id, Title: title, State: task.Open, Role: "dev", Repo: t.Repo}

	return id, nil
}

func (c *fakeCrew) Active(title string) (string, bool) {
	for _, t := range c.tasks {
		if t.Title == title && t.State == task.Open {
			return t.ID, true
		}
	}

	return "", false
}

func (c *fakeCrew) Tell(role, id, text string) error {
	c.told = append(c.told, role+" "+id+" "+text)

	return nil
}

func (c *fakeCrew) Tasks() ([]task.Task, error) {
	out := make([]task.Task, 0, len(c.tasks))
	for _, t := range c.tasks {
		out = append(out, t)
	}

	slices.SortFunc(out, func(a, b task.Task) int { return strings.Compare(a.ID, b.ID) })

	return out, nil
}

func (c *fakeCrew) Get(id string) (task.Task, error) {
	t, ok := c.tasks[id]
	if !ok {
		return t, errors.New("no task " + id)
	}

	return t, nil
}

func (c *fakeCrew) Put(t task.Task) error {
	if c.putErr != nil {
		if err := c.putErr(t); err != nil {
			return err
		}
	}

	cur := c.tasks[t.ID]
	cur.Loop = t.Loop

	if cur.Reached == nil && t.Reached != nil && t.Reached.By == "loop" {
		cur.Reached = t.Reached
	}

	if t.AfterMerge != nil && t.AfterMerge.Ended != "" && cur.AfterMerge.Pending() {
		cur.AfterMerge.Ended = t.AfterMerge.Ended
	}

	c.tasks[t.ID] = cur

	return nil
}

func (c *fakeCrew) Merge(fn func([]task.Task, bool) (*task.Task, error)) error {
	tasks, _ := c.Tasks()

	t, err := fn(tasks, c.on)
	if err != nil || t == nil {
		return err
	}

	return c.Put(*t)
}

func (c *fakeCrew) SendBack(t task.Task, why string) error {
	if c.sendBackErr != nil {
		return c.sendBackErr
	}

	t = c.tasks[t.ID]
	t.State = task.Open
	c.tasks[t.ID] = t
	c.sentBack = append(c.sentBack, t.ID+": "+why)

	return nil
}

func (c *fakeCrew) Ask(_ task.Task, title, _ string) (string, error) {
	id := fmt.Sprintf("A-%d", len(c.asks)+1)
	c.asks[id] = true
	c.events = append(c.events, "ask "+id+" "+title)

	return id, nil
}

func (c *fakeCrew) AskOpen(id string) bool { return c.asks[id] }

func (c *fakeCrew) Log(_, kind, id, detail string) {
	c.events = append(c.events, kind+" "+id+" "+detail)
}

func (c *fakeCrew) logged(kind string) bool {
	return slices.ContainsFunc(c.events, func(e string) bool { return strings.HasPrefix(e, kind+" ") })
}

type fix struct {
	l    *Loop
	git  *fakeGit
	env  *fakeEnv
	crew *fakeCrew
}

var start = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

// fixture is a loop on repo that started an hour ago, with T-1 done at head h1 and its review T-2 accepting h1.
func fixture(t *testing.T) fix {
	t.Helper()

	g := newGit()
	g.heads["/wt/T-1"] = "h1"

	env := &fakeEnv{git: g, now: start}
	crew := &fakeCrew{tasks: map[string]task.Task{}, asks: map[string]bool{}, on: true}
	crew.tasks["T-1"] = task.Task{ID: "T-1", Role: "dev", Title: "Make the widget faster", State: task.Done, Repo: repo,
		Worktree: "/wt/T-1", Branch: "zmina/t-1", Base: "main", Closed: &task.Closure{At: start.Add(-30 * time.Minute)}}
	crew.tasks["T-2"] = review("T-2", "T-1", 1, "h1", start.Add(-10*time.Minute))

	dir := t.TempDir()
	l := &Loop{Config: Config{Repo: repo, Record: filepath.Join(dir, "loop.json")}, Env: env, Crew: crew}
	require.NoError(t, l.save(&Record{Since: start.Add(-time.Hour)}))

	return fix{l: l, git: g, env: env, crew: crew}
}

func review(id, of string, round int, head string, at time.Time) task.Task {
	return task.Task{ID: id, Role: "reviewer", State: task.Done, Closed: &task.Closure{At: at},
		Review: &task.Review{Of: of, Round: round, Verdict: task.VerdictAccept, Head: head}}
}

// another adds T-7 done at h7 and its review T-8 accepting it, closed after T-1.
func (f fix) another() {
	f.git.heads["/wt/T-7"] = "h7"
	f.crew.tasks["T-7"] = task.Task{ID: "T-7", Role: "dev", Title: "Other work", State: task.Done, Repo: repo, Worktree: "/wt/T-7",
		Closed: &task.Closure{At: start}}
	f.crew.tasks["T-8"] = review("T-8", "T-7", 1, "h7", start.Add(time.Minute))
}

func (f fix) pass(t *testing.T) []string {
	t.Helper()

	lines, err := f.l.Pass(context.Background())
	require.NoError(t, err)

	return lines
}

// at moves the clock.
func (f fix) at(d time.Duration) { f.env.now = start.Add(d) }

func (f fix) record() Record { return ReadRecord(f.l.Record) }

// An accepted task goes through: the merge built on main and verified, main fast-forwarded to it, the task recorded; nothing
// is installed, and nothing is left in hand.
func TestAcceptedTaskIsMerged(t *testing.T) {
	f := fixture(t)

	lines := f.pass(t)
	assert.Equal(t, []string{"loop T-1: merged into main at merge1"}, lines)

	assert.Equal(t, []string{"merge1"}, f.git.ffs, "main fast-forwarded to the gated merge")
	assert.Equal(t, []string{"verify in " + gateDir}, f.env.made, "make verify on the merge, no make install")
	assert.Contains(t, f.git.calls, gateDir+": git merge --no-ff -m Merge Make the widget faster h1")
	assert.NotContains(t, f.git.calls, repo+": git worktree remove --force "+gateDir, "the gate's worktree stays for the next run")
	assert.Equal(t, 1, f.git.adds)
	assert.Equal(t, 1, f.env.released)

	tk := f.crew.tasks["T-1"]
	require.NotNil(t, tk.Loop)
	assert.Equal(t, task.GateGreen, tk.Loop.Gate)
	assert.Equal(t, "merge1", tk.Loop.Merge)
	require.NotNil(t, tk.Reached, "the loop's merge is where the work reached main")
	assert.Equal(t, task.Reached{Into: Main, Commit: "merge1", Head: tk.Loop.Head, How: task.ReachedMerge, By: "loop", At: tk.Loop.Merged},
		*tk.Reached)
	assert.True(t, f.crew.logged("loop-merged"))
	assert.Empty(t, f.record().Phase, "nothing in hand: the next merge may go")

	// Taken at this head: not taken again.
	assert.Empty(t, f.pass(t))
	assert.Equal(t, 1, f.git.merges)
}

// One merge at a time, in the order the tasks were closed: the second goes on the next pass.
// A reject whose verify held back every finding passes the head as an accept does: the loop merges it. A reject still being
// verified, or one whose findings went to the author, is no pass.
func TestAVerifyPassIsMergedAsAnAccept(t *testing.T) {
	for _, tc := range []struct {
		name   string
		verify *task.ReviewVerify
		merged bool
	}{
		{"passed", &task.ReviewVerify{Task: "T-3", Outcome: task.VerifyPass, Findings: 1,
			Held: []task.FindingVerdict{{ID: "F1", Verdict: task.FindingCosmetic, Why: "wording"}}}, true},
		{"under way", &task.ReviewVerify{Task: "T-3", Findings: 1}, false},
		{"reopened", &task.ReviewVerify{Task: "T-3", Outcome: task.VerifyReopen, Findings: 1, Sent: []string{"F1"}}, false},
		{"unverified", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fixture(t)
			r := f.crew.tasks["T-2"]
			rr := *r.Review
			rr.Verdict, rr.Verify = task.VerdictReject, tc.verify
			r.Review = &rr
			f.crew.tasks["T-2"] = r

			lines := f.pass(t)
			if !tc.merged {
				assert.Empty(t, lines)
				assert.Empty(t, f.git.ffs)

				return
			}

			assert.Equal(t, []string{"loop T-1: merged into main at merge1"}, lines)
			assert.Equal(t, []string{"merge1"}, f.git.ffs)
		})
	}
}

func TestOneMergeAtATimeInCloseOrder(t *testing.T) {
	f := fixture(t)
	f.git.heads["/wt/T-3"] = "h3"
	f.crew.tasks["T-3"] = task.Task{ID: "T-3", Role: "dev2", Title: "Earlier work", State: task.Done, Repo: repo, Worktree: "/wt/T-3",
		Closed: &task.Closure{At: start.Add(-50 * time.Minute)}}
	f.crew.tasks["T-4"] = review("T-4", "T-3", 1, "h3", start.Add(-5*time.Minute))

	lines := f.pass(t)
	require.NotEmpty(t, lines)
	assert.Contains(t, lines[0], "loop T-3: merged", "T-3 was closed first")
	assert.Nil(t, f.crew.tasks["T-1"].Loop)

	lines = f.pass(t)
	require.NotEmpty(t, lines)
	assert.Contains(t, lines[0], "loop T-1: merged")
}

// Only the last review counts, at exactly the head it accepted: a head moved since, a review that rejected, an older accept, a
// review accepted before the loop ran, and work main has already are not taken.
func TestOnlyTheLastReviewAcceptingTheCurrentHeadIsTaken(t *testing.T) {
	for name, change := range map[string]func(f fix){
		"head moved since": func(f fix) { f.git.heads["/wt/T-1"] = "h2" },
		"last review rejected": func(f fix) {
			r := review("T-5", "T-1", 2, "h1", start)
			r.Review.Verdict = task.VerdictReject
			f.crew.tasks["T-5"] = r
		},
		"accepted before since": func(f fix) { f.crew.tasks["T-2"] = review("T-2", "T-1", 1, "h1", start.Add(-2*time.Hour)) },
		"main has it":           func(f fix) { f.git.has["h1"] = true },
		"task reopened":         func(f fix) { tk := f.crew.tasks["T-1"]; tk.State = task.Open; f.crew.tasks["T-1"] = tk },
		"other repository":      func(f fix) { tk := f.crew.tasks["T-1"]; tk.Repo = "/src/other"; f.crew.tasks["T-1"] = tk },
	} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t)
			change(f)

			assert.Empty(t, f.pass(t))
			assert.Zero(t, f.git.merges)
		})
	}
}

// The checkout must be on main and clean: else the loop waits, says so once, and gates nothing.
func TestDirtyMainWaits(t *testing.T) {
	for name, change := range map[string]func(g *fakeGit){
		"dirty":       func(g *fakeGit) { g.status = " M cmd/skill.md\n" },
		"not on main": func(g *fakeGit) { g.branch = "feature" },
	} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t)
			change(f.git)

			lines := f.pass(t)
			require.Len(t, lines, 1)
			assert.Contains(t, lines[0], "loop T-1: waits: the checkout "+repo)
			assert.Empty(t, f.pass(t), "said once")
			assert.Zero(t, f.git.merges, "nothing gated")
			assert.Nil(t, f.crew.tasks["T-1"].Loop)

			f.git.status, f.git.branch = "", "main"
			lines = f.pass(t)
			require.NotEmpty(t, lines)
			assert.Contains(t, lines[0], "merged")
		})
	}
}

// A merge that conflicts with main, or a red make verify, merges nothing: the task goes back to its author with why. The second
// failure in a row asks the owner instead, and the loop takes nothing more until he closed the ask.
func TestFailedGateSendsTheTaskBackThenHoldsForTheOwner(t *testing.T) {
	for name, fail := range map[string]func(f fix){
		"conflict": func(f fix) { f.git.conflict = "cmd/skill.md\ninternal/shift/tick.go\n" },
		"red gate": func(f fix) {
			f.env.verify = &Failed{Err: errors.New("exit 2"), Lines: "--- FAIL: TestSomething (0.01s)\n    x_test.go:3: want 1\nFAIL\tacme/x\t0.1s\n"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t)
			fail(f)

			lines := f.pass(t)
			require.Len(t, lines, 1)
			assert.Contains(t, lines[0], "back to dev")
			assert.Equal(t, "base1", f.git.main, "main did not move")
			assert.Empty(t, f.git.ffs)

			tk := f.crew.tasks["T-1"]
			assert.Equal(t, task.Open, tk.State, "back to its author")
			require.Len(t, f.crew.sentBack, 1)
			require.NotNil(t, tk.Loop)
			assert.Equal(t, 1, tk.Loop.Fails)

			if name == "conflict" {
				assert.Equal(t, task.GateConflict, tk.Loop.Gate)
				assert.Contains(t, f.crew.sentBack[0], "conflicts in cmd/skill.md, internal/shift/tick.go")
				assert.Contains(t, f.git.calls, gateDir+": git merge --abort")
			} else {
				assert.Equal(t, task.GateRed, tk.Loop.Gate)
				assert.Contains(t, f.crew.sentBack[0], "make verify on the merge with main failed: exit 2: FAIL")
				// The author reads what failed under the note; the loop's line and its record keep the one line.
				assert.Contains(t, f.crew.sentBack[0], "\nWhat failed:\n--- FAIL: TestSomething (0.01s)\n    x_test.go:3: want 1\nFAIL\tacme/x\t0.1s")
				assert.NotContains(t, lines[0], "x_test.go")
				assert.NotContains(t, tk.Loop.Why, "x_test.go")
			}

			// The author commits again, closes it, the review accepts the new head: the gate fails a second time.
			f.git.heads["/wt/T-1"] = "h2"
			tk.State = task.Done
			tk.Closed = &task.Closure{At: start.Add(time.Minute)}
			f.crew.tasks["T-1"] = tk
			f.crew.tasks["T-6"] = review("T-6", "T-1", 2, "h2", start.Add(2*time.Minute))
			f.at(5 * time.Minute)

			lines = f.pass(t)
			require.Len(t, lines, 1)
			assert.Contains(t, lines[0], "holds: "+f.crew.tasks["T-1"].Loop.Gate+" a second time in a row")
			assert.Contains(t, lines[0], "(A-1)")
			assert.Len(t, f.crew.sentBack, 1, "not sent back again")
			assert.Equal(t, task.Done, f.crew.tasks["T-1"].State)
			assert.Equal(t, 2, f.crew.tasks["T-1"].Loop.Fails)
			assert.Equal(t, "A-1", f.crew.tasks["T-1"].Loop.Ask)
			assert.Equal(t, Held, f.record().Phase)

			// Another accepted task is not taken while the owner has not answered.
			f.git.conflict, f.env.verify = "", nil
			f.another()
			assert.Empty(t, f.pass(t))
			// A red gate runs twice, and the first red one also runs main alone once (main not known green yet).
			if f.git.mergeOf["merge3"] != "" {
				assert.Equal(t, 5, f.git.merges)
			} else {
				assert.Equal(t, 2, f.git.merges)
			}

			f.crew.asks["A-1"] = false
			assert.Empty(t, f.pass(t), "released; the next pass takes the next task")
			assert.True(t, f.crew.logged("loop-released"))

			lines = f.pass(t)
			require.NotEmpty(t, lines)
			assert.Contains(t, lines[0], "loop T-7: merged", "the same head of T-1 is not gated a third time")
		})
	}
}

// A green gate after a red one sets the count back: a later failure sends the task back again.
func TestGreenGateSetsTheFailuresBack(t *testing.T) {
	f := fixture(t)
	tk := f.crew.tasks["T-1"]
	tk.Loop = &task.Loop{Head: "h0", Gate: task.GateRed, Fails: 1}
	f.crew.tasks["T-1"] = tk

	f.pass(t)
	assert.Equal(t, 0, f.crew.tasks["T-1"].Loop.Fails)
	assert.Equal(t, task.GateGreen, f.crew.tasks["T-1"].Loop.Gate)
}

// While the gate ran, main moved, the task moved on, its acceptance was replaced, or the loop was turned off: nothing is merged;
// what is still accepted is gated again.
func TestWhatChangedDuringTheGateIsNotMerged(t *testing.T) {
	for name, c := range map[string]struct {
		change func(f fix)
		says   string
	}{
		"main moved": {func(f fix) { f.git.main = "elsewhere" }, "main moved during the gate"},
		"head moved": {func(f fix) { f.git.heads["/wt/T-1"] = "h2" }, "its worktree is no longer at h1"},
		"task dropped": {func(f fix) {
			tk := f.crew.tasks["T-1"]
			tk.State = task.Dropped
			f.crew.tasks["T-1"] = tk
		}, "it is dropped, no longer done"},
		"acceptance replaced": {func(f fix) {
			r := review("T-5", "T-1", 2, "h1", start)
			r.Review.Verdict = task.VerdictReject
			f.crew.tasks["T-5"] = r
		}, "its last review does not accept h1"},
		"loop turned off": {func(f fix) { f.crew.on = false }, "the loop is off or the crew stopped"},
	} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t)
			f.git.onGate = func() { c.change(f) }

			lines := f.pass(t)
			assert.Equal(t, []string{"loop T-1: green, not merged: " + c.says}, lines)
			assert.Empty(t, f.git.ffs, "main not moved")
			assert.Nil(t, f.crew.tasks["T-1"].Loop)
			assert.Empty(t, f.record().Phase)
		})
	}

	f := fixture(t)
	f.git.onGate = func() { f.git.main = "elsewhere"; f.git.has["elsewhere"] = true; f.git.onGate = nil }
	f.pass(t)

	lines := f.pass(t)
	require.NotEmpty(t, lines)
	assert.Contains(t, lines[0], "merged", "gated again on the new main")
	assert.Equal(t, 2, f.git.merges)
}

// A pass that died half way is finished by the next one from the step it reached, without doing a step twice.
func TestPassThatDiedIsFinished(t *testing.T) {
	t.Run("task not recorded after main moved", func(t *testing.T) {
		f := fixture(t)
		failed := false
		f.crew.putErr = func(tk task.Task) error {
			if !failed && tk.Loop != nil && tk.Loop.Merge != "" {
				failed = true

				return errors.New("disk full")
			}

			return nil
		}

		_, err := f.l.Pass(context.Background())
		require.Error(t, err)
		assert.Equal(t, "merge1", f.git.main)
		assert.Equal(t, Merging, f.record().Phase)

		assert.Empty(t, f.pass(t), "main has the merge: only the task is recorded")
		assert.Equal(t, "merge1", f.crew.tasks["T-1"].Loop.Merge)
		require.NotNil(t, f.crew.tasks["T-1"].Reached, "the pass that finishes records the landing too")
		assert.Equal(t, "merge1", f.crew.tasks["T-1"].Reached.Commit)
		assert.Empty(t, f.record().Phase)
		assert.Equal(t, []string{"merge1"}, f.git.ffs, "main moved once")
	})

	t.Run("send back failed", func(t *testing.T) {
		f := fixture(t)
		f.env.verify = errors.New("exit 2")
		f.crew.sendBackErr = errors.New("state locked")

		_, err := f.l.Pass(context.Background())
		require.Error(t, err)
		assert.Equal(t, Failing, f.record().Phase)
		assert.Equal(t, task.Done, f.crew.tasks["T-1"].State)

		f.crew.sendBackErr = nil
		lines := f.pass(t)
		require.Len(t, lines, 1)
		assert.Contains(t, lines[0], "back to dev")
		assert.Equal(t, task.Open, f.crew.tasks["T-1"].State)
		assert.Equal(t, 3, f.git.merges, "not gated again: twice the merge and once main alone, all in the first pass")
	})
}

// The first pass only notes when the loop began: work accepted before is the owner's to merge.
func TestFirstPassOnlyStarts(t *testing.T) {
	f := fixture(t)
	require.NoError(t, os.Remove(f.l.Record))

	assert.Empty(t, f.pass(t))
	assert.Equal(t, start, f.record().Since)
	assert.Empty(t, f.pass(t), "T-2 accepted before the loop began")
	assert.Zero(t, f.git.merges)
}

// Due needs no git: it is true for a task in hand the ticker finishes, or an accepted head not taken.
func TestDue(t *testing.T) {
	f := fixture(t)
	tasks, _ := f.crew.Tasks()
	same := func(a, b string) bool { return a == b }
	since := start.Add(-time.Hour)

	assert.True(t, Due(Record{}, nil, repo, start, same), "the first pass")
	assert.True(t, Due(Record{Since: since}, tasks, repo, start, same))
	assert.False(t, Due(Record{Since: since}, tasks, "/src/other", start, same))
	assert.True(t, Due(Record{Since: since, Phase: Held}, nil, repo, start, same))
	assert.True(t, Due(Record{Since: since, Phase: Failing}, nil, repo, start, same))

	tk := f.crew.tasks["T-1"]
	tk.Loop = &task.Loop{Head: "h1"}
	f.crew.tasks["T-1"] = tk
	tasks, _ = f.crew.Tasks()
	assert.False(t, Due(Record{Since: since}, tasks, repo, start, same), "taken at that head")
}

func TestMergeMessageIsTheTitle(t *testing.T) {
	assert.Equal(t, "Merge Make the widget faster", MergeMessage(task.Task{ID: "T-1", Title: "Make the  widget\nfaster"}))
	assert.Equal(t, "Merge the accepted work", MergeMessage(task.Task{ID: "T-1"}))
}

// A gate the machine could not run judges nothing: no task goes back, the loop waits and says why once, and gates again.
func TestGateThatCouldNotRunWaits(t *testing.T) {
	f := fixture(t)
	f.env.verify = fmt.Errorf("%w: exit 127: make: not found", ErrEnv)

	lines := f.pass(t)
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "loop T-1: waits: make verify could not run")
	assert.Empty(t, f.crew.sentBack)
	assert.Nil(t, f.crew.tasks["T-1"].Loop, "no verdict on the work")
	assert.Empty(t, f.pass(t), "said once")

	f.env.verify = nil
	lines = f.pass(t)
	require.NotEmpty(t, lines)
	assert.Contains(t, lines[0], "merged")
}

// A gate cut short by a signal sends nothing back and records nothing.
func TestGateCutShortRecordsNothing(t *testing.T) {
	f := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.env.verify = errors.New("killed")
	f.env.onMake = func(string) { cancel() }

	lines, err := f.l.Pass(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"loop T-1: the gate was cut short; it is gated again"}, lines)
	assert.Empty(t, f.crew.sentBack)
	assert.Nil(t, f.crew.tasks["T-1"].Loop)
	assert.Empty(t, f.git.ffs)
}

// A gate red on its first run and green on its second, on the same merge, is a flake: the task is merged, not sent back, and
// one fix of the tests that failed is filed once main has it.
func TestAFlakyGateMergesAndFilesAFix(t *testing.T) {
	f := fixture(t)
	f.env.verifies = []error{errors.New("exit 2"), nil}

	lines := f.pass(t)
	require.NotEmpty(t, lines)
	assert.Contains(t, lines[0], "loop T-1: merged")
	assert.Empty(t, f.crew.sentBack)
	assert.Equal(t, []string{"T-9 Flaky in the merge gate: TestSomething"}, f.crew.filed)
	assert.True(t, f.crew.logged("loop-flaky"))
	assert.Empty(t, f.record().Flaky, "the flake is filed once and not kept")
	assert.Equal(t, "merge2", f.record().MainGreen, "main the loop moved to passed make verify")

	// The same tests flake again while the fix is open: nothing more is filed.
	f.another()
	f.env.verifies = []error{errors.New("exit 2"), nil}
	lines = f.pass(t)
	assert.Contains(t, strings.Join(lines, "\n"), "flaky again, T-9 is open for it")
	assert.Len(t, f.crew.filed, 1)
}

// A gate that stays red on a main that fails make verify alone is not the task's: nothing is sent back, one fix is filed, and the
// loop gates only that fix until main moves.
func TestARedMainHoldsTheMergesForItsFix(t *testing.T) {
	f := fixture(t)
	f.env.verify = &Failed{Err: errors.New("exit 2"), Lines: "--- FAIL: TestSomething"}
	f.env.mainRed = errors.New("exit 2")

	lines := f.pass(t)
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "main base1 fails alone")
	assert.Empty(t, f.crew.sentBack, "the red is main's, not T-1's")
	assert.Equal(t, task.Done, f.crew.tasks["T-1"].State)
	assert.Equal(t, []string{"T-9 Main fails make verify on this machine: TestSomething"}, f.crew.filed)
	rec := f.record()
	assert.Equal(t, "base1", rec.MainRed)
	assert.Equal(t, "T-9", rec.Fix)
	assert.True(t, f.crew.logged("loop-main-red"))

	merges := f.git.merges
	lines = f.pass(t)
	assert.Contains(t, strings.Join(lines, "\n"), "waits: main fails make verify alone at base1")
	assert.Equal(t, merges, f.git.merges, "nothing gated while main is red and its fix is not accepted")

	// Main moves (the fix landed by hand): the loop gates again.
	f.git.main, f.git.has["base2"] = "base2", true
	f.env.verify, f.env.mainRed = nil, nil
	lines = f.pass(t)
	assert.True(t, f.crew.logged("loop-main-moved"))
	assert.Contains(t, strings.Join(lines, "\n"), "loop T-1: merged")
	assert.Empty(t, f.record().MainRed)
}

// A red gate on a main the loop knows green is the task's own: sent back, main is not run alone again.
func TestARedGateOnAGreenMainIsTheTasks(t *testing.T) {
	f := fixture(t)
	require.NoError(t, f.l.save(&Record{Since: start.Add(-time.Hour), MainGreen: "base1"}))
	f.env.verify = errors.New("exit 2")

	lines := f.pass(t)
	require.Len(t, lines, 1)
	assert.Contains(t, lines[0], "back to dev")
	assert.Equal(t, 2, f.git.merges, "the merge twice, main alone never")
	assert.Equal(t, "T-1", f.record().LastRed)
}

// The merge of a head whose tree the crew's own check passed on at close is not checked again.
func TestTheCheckedTreeIsNotVerifiedAgain(t *testing.T) {
	f := fixture(t)
	tk := f.crew.tasks["T-1"]
	tk.Closed.Check = &donecheck.Result{Run: "done-check", Source: donecheck.FromCrew, Commit: "h1", Exit: 0}
	f.crew.tasks["T-1"] = tk
	f.git.trees = map[string]string{"h1": "tree1"}

	lines := f.pass(t)
	require.NotEmpty(t, lines)
	assert.Contains(t, lines[0], "loop T-1: merged")
	assert.Empty(t, f.env.made, "make verify did not run")

	// A merge that is another tree than the checked one is verified.
	f2 := fixture(t)
	tk2 := f2.crew.tasks["T-1"]
	tk2.Closed.Check = &donecheck.Result{Run: "done-check", Source: donecheck.FromCrew, Commit: "h0", Exit: 0}
	f2.crew.tasks["T-1"] = tk2
	f2.git.trees = map[string]string{"h1": "tree1", "h0": "tree0"}
	f2.pass(t)
	assert.Len(t, f2.env.made, 1)
}

// Once main moved, each branch still out that no longer merges with it is told now, once per main.
func TestABranchThatNoLongerMergesIsToldEarly(t *testing.T) {
	f := fixture(t)
	f.git.heads["/wt/T-3"] = "h3"
	f.git.mergeTree = map[string]string{"h3": "4b825dc642cb\ncmd/skill.md\n"}
	f.crew.tasks["T-3"] = task.Task{ID: "T-3", Role: "dev#2", State: task.Open, Repo: repo, Worktree: "/wt/T-3"}
	f.git.heads["/wt/T-4"] = "h4"
	f.crew.tasks["T-4"] = task.Task{ID: "T-4", Role: "dev#3", State: task.Open, Repo: repo, Worktree: "/wt/T-4"}

	lines := f.pass(t)
	assert.Contains(t, strings.Join(lines, "\n"), "loop T-3: told dev#2 its branch conflicts with main in cmd/skill.md")
	require.Len(t, f.crew.told, 1)
	assert.Contains(t, f.crew.told[0], "dev#2 T-3 [zmina T-3] main moved to merge1")
	assert.True(t, f.crew.logged("loop-conflict-ahead"))
	assert.Equal(t, map[string]string{"T-3": "merge1"}, f.record().Told)
}

func TestFailingTests(t *testing.T) {
	out := "=== RUN   TestA\n--- FAIL: TestA (0.1s)\n    --- FAIL: TestA/sub (0.0s)\n--- FAIL: TestB (2s)\nFAIL\tacme/x\n--- FAIL: TestA (0.1s)"
	assert.Equal(t, []string{"TestA", "TestB"}, FailingTests(out))
	assert.Empty(t, FailingTests("ok\tacme/x\t0.1s"))
}

// callsIn is what git was asked in dir since call from.
func (g *fakeGit) callsIn(dir string, from int) []string {
	var out []string

	for _, c := range g.calls[from:] {
		if rest, ok := strings.CutPrefix(c, dir+": git "); ok {
			out = append(out, rest)
		}
	}

	return out
}

// The gate builds in one directory for the repository, kept between runs: the second run finds the worktree the first left, resets
// it to the new base (the merge left undone, the files the run wrote taken away, base checked out) and builds there, with no
// new worktree made and nothing removed, so that what a build keeps by its directory stays warm.
func TestGateReusesItsDirectoryAndResetsIt(t *testing.T) {
	f := fixture(t)
	ctx := context.Background()

	first := GateWith(ctx, f.env, repo, "base1", "h1", "Merge one", Check{})
	assert.Equal(t, GateRun{Merge: "merge1", Gate: task.GateGreen}, first)
	assert.Equal(t, 1, f.git.adds, "the first run makes the worktree")
	assert.Equal(t, "merge1", f.git.heads[gateDir], "and leaves it where it is")

	f.env.removed, f.git.prunes = nil, 0 // the first run took away what was not there, and pruned
	f.git.stray = "?? out.txt\n!! build/\n"
	mark := len(f.git.calls)

	second := GateWith(ctx, f.env, repo, "base2", "h2", "Merge two", Check{})
	assert.Equal(t, GateRun{Merge: "merge2", Gate: task.GateGreen}, second)

	assert.Equal(t, []string{gateDir, gateDir}, f.env.gateDirs, "one directory for both runs")
	assert.Equal(t, 2, f.env.released)
	assert.Equal(t, 1, f.git.adds, "the second run makes no worktree")
	assert.Empty(t, f.env.removed, "nothing is taken away")
	assert.Zero(t, f.git.prunes)
	assert.Empty(t, f.git.stray, "what the first run left is gone")

	assert.Equal(t, []string{
		"merge --abort",
		"checkout --detach --force base2",
		"clean -ffdx",
		"status --porcelain --ignored",
		"rev-parse --verify HEAD",
		"rev-parse --verify base2^{commit}",
		"merge --no-ff -m Merge two h2",
		"rev-parse --verify HEAD",
	}, f.git.callsIn(gateDir, mark)[1:], "the reset, then the merge, in the gate's directory (after the check that it is a worktree)")
	assert.Contains(t, f.git.calls[mark:], repo+": git worktree list --porcelain", "the worktree is the repository's")
	assert.Equal(t, "rev-parse --show-toplevel", f.git.callsIn(gateDir, mark)[0])
}

// A gate whose directory another gate holds builds in a directory of its own and takes it away; the held one is not touched.
func TestGateFallsBackToADirectoryOfItsOwnWhenTheFixedOneIsHeld(t *testing.T) {
	f := fixture(t)
	f.env.locked = true

	first := GateWith(context.Background(), f.env, repo, "base1", "h1", "Merge one", Check{})
	second := GateWith(context.Background(), f.env, repo, "base1", "h2", "Merge two", Check{})

	assert.Equal(t, task.GateGreen, first.Gate)
	assert.Equal(t, task.GateGreen, second.Gate)
	assert.Equal(t, []string{"/tmp/zmina-loop-0", "/tmp/zmina-loop-1"}, f.env.gateDirs)
	assert.NotContains(t, f.env.gateDirs, gateDir)
	assert.Equal(t, 2, f.git.adds, "each a worktree of its own")
	assert.Contains(t, f.env.removed, "/tmp/zmina-loop-0")
	assert.Contains(t, f.env.removed, "/tmp/zmina-loop-1")
	assert.Equal(t, 2, f.env.released)
	assert.Empty(t, f.git.gates, "none is left")
}

// A gate worktree that does not reset to a clean base is made again: its directory taken away, the stale entries pruned, a new one added.
func TestGateRemakesAWorktreeThatDoesNotReset(t *testing.T) {
	for name, damage := range map[string]func(g *fakeGit){
		"checkout fails":    func(g *fakeGit) { g.resetErr = errors.New("exit status 128") },
		"a file is left":    func(g *fakeGit) { g.leave = true; g.stray = "!! locked.file\n" },
		"head is elsewhere": func(g *fakeGit) { g.heads[gateDir] = "elsewhere"; g.keepHead = true },
		"not listed":        func(g *fakeGit) { delete(g.gates, gateDir) },
	} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t)

			GateWith(context.Background(), f.env, repo, "base1", "h1", "Merge one", Check{})
			require.Equal(t, 1, f.git.adds)

			f.env.removed, f.git.prunes = nil, 0
			damage(f.git)

			g := GateWith(context.Background(), f.env, repo, "base1", "h1", "Merge one", Check{})
			assert.Equal(t, task.GateGreen, g.Gate, g.Why)
			assert.Equal(t, 2, f.git.adds, "made again")
			assert.Equal(t, 1, f.git.prunes)
			assert.Equal(t, []string{gateDir}, f.env.removed)
			assert.Equal(t, []string{gateDir, gateDir}, f.env.gateDirs)
		})
	}
}

// A gate that cannot make its worktree judged nothing.
func TestGateThatCannotMakeItsWorktreeIsTheEnvs(t *testing.T) {
	f := fixture(t)
	f.git.addErr = errors.New("exit status 128")

	g := GateWith(context.Background(), f.env, repo, "base1", "h1", "Merge one", Check{})
	assert.Equal(t, GateEnv, g.Gate)
	assert.Contains(t, g.Why, "git worktree add for the gate")
	assert.Equal(t, 1, f.env.released, "the directory is let go")
}

// A merge that conflicts is aborted, and the worktree is left clean for the next run, which reuses it.
func TestGateAbortsAConflictAndKeepsTheWorktree(t *testing.T) {
	f := fixture(t)
	f.git.conflict = "a.go\n"

	g := GateWith(context.Background(), f.env, repo, "base1", "h1", "Merge one", Check{})
	assert.Equal(t, task.GateConflict, g.Gate)
	assert.Contains(t, f.git.callsIn(gateDir, 0), "merge --abort")

	f.env.removed = nil
	f.git.conflict = ""
	g = GateWith(context.Background(), f.env, repo, "base1", "h1", "Merge one", Check{})
	assert.Equal(t, task.GateGreen, g.Gate)
	assert.Equal(t, 1, f.git.adds)
	assert.Empty(t, f.env.removed)
}

func TestIsGateDir(t *testing.T) {
	// The user's cache dir, where the gates are kept.
	assert.True(t, IsGateDir("/Users/alex/Library/Caches/zmina/gate/acme-1a2b3c4d"))
	assert.True(t, IsGateDir("/home/alex/.cache/zmina/gate/acme-1a2b3c4d/"))
	assert.True(t, IsGateDir("/Users/alex/library/caches/Zmina/Gate/acme-1a2b3c4d"), "without case")
	assert.False(t, IsGateDir("/home/alex/.cache/zmina/gate"), "the folder is not a gate")
	assert.False(t, IsGateDir("/home/alex/.cache/zmina/gate/acme-1a2b3c4d/sub"))
	assert.False(t, IsGateDir("/home/alex/work/gate/acme"), "a folder named gate alone is no gate folder")
	assert.False(t, IsGateDir("/home/alex/.cache/zmina/acme"))

	// The temp dir, where an earlier zmina kept them and where they stay when there is no cache dir.
	assert.True(t, IsGateDir("/var/folders/x/T/zmina-gate/acme-1a2b3c4d"))
	assert.True(t, IsGateDir("/tmp/zmina-gate/acme-1a2b3c4d/"))
	assert.False(t, IsGateDir("/tmp/zmina-gate"))

	assert.False(t, IsGateDir("/home/alex/work/acme"))
	assert.False(t, IsGateDir("/tmp/zmina-loop-1234"))
}
