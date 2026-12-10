package learn

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// What the owner picked and how it came out: a pick is a task, its commit once the task is merged, the first day a
// counted zmina held that commit, and the verdict on the rows from then on.

// Open is the week's question while it waits on the owner: its candidates, and the base of each risen signal
// (this node's own count, the mean week before the rise) a pick is frozen with.
type Open struct {
	Ask        string             `json:"ask"`
	Day        string             `json:"day"`
	Candidates []Candidate        `json:"candidates"`
	Base       map[string]float64 `json:"base"`
	// Crews are the crews the base was counted over: a verdict wants each of them counted on every day of its window.
	Crews []string `json:"crews,omitempty"`
	// After is the highest task number before the pick's task was first tried: a try again finds a task the last one
	// made among those above it, and makes no second. Failed is the last try's error, logged once.
	After  *int   `json:"after,omitempty"`
	Failed string `json:"failed,omitempty"`
}

// Pick is a candidate the owner picked: the task made of it, what it was frozen with, and its verdict.
type Pick struct {
	ID       string   `json:"id"`
	Signal   string   `json:"signal"`
	Change   string   `json:"change"`
	Forecast string   `json:"forecast"`
	Base     float64  `json:"base"`
	Task     string   `json:"task,omitempty"`
	Picked   string   `json:"picked"`
	Crews    []string `json:"crews,omitempty"`
	// Commit is the task's head once it is in its base, in Repo; a reopened task loses it until it is done again.
	Repo   string `json:"repo,omitempty"`
	Commit string `json:"commit,omitempty"`
	// From is the first day the change ran: the day after the first count whose zmina holds Commit.
	From    string `json:"from,omitempty"`
	Verdict string `json:"verdict,omitempty"`
	Line    string `json:"line,omitempty"`
}

// PastKeep is how many past candidates the state keeps for the next passes.
const PastKeep = 30

// Shipped follows a pick's task: once it is done and its head is in its base the commit is frozen, and the first
// day after a count whose zmina holds that commit is the first day the change ran. A task opened again starts over.
func Shipped(tasks *task.Store, p *Pick, rows []Row, has Versions) {
	t, err := tasks.Get(p.Task)
	if err != nil {
		return
	}

	if t.State != task.Done {
		p.Commit, p.Repo, p.From = "", "", ""

		return
	}

	if p.Commit == "" {
		var known []string
		if t.Closed != nil && t.Closed.Check != nil {
			known = append(known, t.Closed.Check.Commit)
		}

		ctx, cancel := context.WithTimeout(context.Background(), afterMergeGit)
		head, merged, err := worktree.MergedHead(ctx, t.Repo, t.Branch, t.Base, t.Fork, known...)

		cancel()

		if err != nil || !merged {
			return
		}

		p.Commit, p.Repo = head, t.Repo
	}

	if p.From != "" {
		return
	}

	for _, r := range sortedRows(rows) {
		if r.Node == "" && r.Version != "" && has.Holds(p.Repo, p.Commit, r.Version) == Holds {
			p.From = AddDays(r.Day, 1)

			return
		}
	}
}

// Since are the rows a pick's verdict counts: from the day it shipped, only a row counted on a zmina known to hold
// its commit. One known not to (rolled back, or not deployed yet), and one whose zmina is not known (a day counted
// later, from what the log kept, carries none; a build git cannot place) are days not counted.
func Since(rows []Row, p *Pick, has Versions) []Row {
	if p.Commit == "" {
		return rows
	}

	out := make([]Row, 0, len(rows))

	for _, r := range rows {
		if r.Day >= p.From && has.Holds(p.Repo, p.Commit, r.Version) != Holds {
			continue
		}

		out = append(out, r)
	}

	return out
}

func sortedRows(rows []Row) []Row {
	out := slices.Clone(rows)
	slices.SortStableFunc(out, func(x, y Row) int { return strings.Compare(x.Day, y.Day) })

	return out
}

// What git says of a zmina version and a commit.
const (
	Unknown = iota
	Holds
	Lacks
)

// Versions remembers, for one look, what git said of each version.
type Versions map[string]int

// learnVersionRe is the commit in a version git describe made (v0.1.0-4-g1a2b3c4).
var learnVersionRe = regexp.MustCompile(`-g([0-9a-f]{7,40})$`)

// Holds says whether the zmina of version (git describe, or a tag) has commit, by git in repo; a version git cannot
// place (dev, a build from elsewhere) is unknown.
func (h Versions) Holds(repo, commit, version string) int {
	key := repo + " " + commit + " " + version
	if v, ok := h[key]; ok {
		return v
	}

	rev := strings.TrimSuffix(version, "-dirty")
	if m := learnVersionRe.FindStringSubmatch(rev); m != nil {
		rev = m[1]
	} else if !strings.HasPrefix(rev, "v") {
		rev = ""
	}

	v := Unknown

	ctx, cancel := context.WithTimeout(context.Background(), afterMergeGit)
	defer cancel()

	if rev != "" && repo != "" {
		if _, err := lesson.GitContext(ctx, repo, "rev-parse", "--verify", "--quiet", rev+"^{commit}"); err == nil {
			v = Lacks
			if _, err := lesson.GitContext(ctx, repo, "merge-base", "--is-ancestor", commit, rev); err == nil {
				v = Holds
			}
		}
	}

	h[key] = v

	return v
}

// TaskRetry is how long a pick waits to try its task again once two tries were dropped.
const TaskRetry = 24 * time.Hour

// Checked are the verdicts the next revision shows under Checked.
func Checked(st State) []string {
	var out []string

	for _, p := range st.Picks {
		switch {
		case p.Line != "":
			out = append(out, p.Line)
		case p.From != "":
			out = append(out, p.ID+" ("+p.Signal+"): shipped "+p.From+", its window is not over")
		case p.Commit != "":
			out = append(out, p.ID+" ("+p.Signal+"): "+p.Task+" merged at "+p.Commit[:min(10, len(p.Commit))]+
				", no count has run a zmina with it yet")
		case p.Task != "":
			out = append(out, p.ID+" ("+p.Signal+"): picked, "+p.Task+" not done and merged yet")
		}
	}

	return out
}

// afterMergeGit bounds the git calls of one look at what a version holds; it is cmd's afterMergeGit, copied.
const afterMergeGit = 30 * time.Second
