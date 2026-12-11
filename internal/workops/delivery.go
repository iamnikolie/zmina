package workops

import (
	"context"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/acceptance"
	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/reached"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

// Book supplies the same delivery requirements to the board, command views
// and work beat. The beat additionally checks the live branches before closing.
func Book(c *crew.Crew, node, key string, works []work.Work, tasks []task.Task) *work.Book {
	owner, incomplete := ownerQuestions(c)
	b := &work.Book{Node: node, Crew: key, Works: works, Tasks: tasks, Owner: owner, Incomplete: incomplete}
	assess(c, b, nil)
	return b
}

type target struct{ line, head string }

type requirements struct {
	view  reached.View
	repo  string
	since time.Time
	dir   string
	tasks []task.Task
}

func deliveryRules(c *crew.Crew, tasks []task.Task) requirements {
	r := requirements{view: reached.NewView(tasks, nil), repo: c.LoopRepo(), dir: c.Dir, tasks: tasks}
	if r.repo != "" {
		r.since = loop.ReadRecord(c.Layout().Loop()).Since
	}
	return r
}

// A text description alone is not a request to merge every piece of work.
// The loop already has an explicit agreement to integrate the head it took.
func (r requirements) merge(w work.Work, t task.Task) (target, bool) {
	if !work.Author(t) {
		return target{}, false
	}
	head := work.Head(t)
	if w.Delivery == work.Merge && (t.Branch != "" || t.Reached != nil) {
		return target{r.view.Line(t), head}, true
	}
	if w.Delivery != "" && w.Delivery != work.Auto {
		return target{}, false
	}
	if r.repo != "" && t.Repo != "" && t.Worktree != "" && crew.ResolvePath(r.dir, t.Repo) == r.repo {
		if head := loop.AcceptedHead(t.ID, r.tasks, r.since); head != "" {
			return target{loop.Main, head}, true
		}
	}
	if failed(t.Loop) && (head == "" || head == t.Loop.Head) {
		return target{loop.Main, t.Loop.Head}, true
	}
	return target{}, false
}

func failed(g *task.Loop) bool {
	return g != nil && g.Head != "" && g.Merge == "" && (g.Gate == task.GateRed || g.Gate == task.GateConflict)
}

// Landings contains only checks made outside the state lock. A different
// task revision or branch under the lock requires another pass.
type Landings map[string]landing

type landing struct {
	// Work IDs (W-n) and task IDs (T-n) are disjoint. The acceptance
	// observation is taken outside the lock and bound to the reviewed state.
	acceptBinding string
	acceptWhy     string
	step          task.Task
	record        *task.Reached
	stale         *task.Reached
}

func (l landing) current(t task.Task) bool {
	p := l.step
	return t.ID == p.ID && t.State == task.Done && t.Repo == p.Repo && t.Branch == p.Branch && t.Base == p.Base &&
		t.Fork == p.Fork && t.Updated.Equal(p.Updated) && work.Head(t) == work.Head(p) &&
		(p.Reached == nil && t.Reached == nil || p.Reached != nil && t.Reached != nil && *p.Reached == *t.Reached)
}

// CheckLandings looks only at steps that can hold an open work for a merge.
// A rebase, a stacked branch and a hand-recorded squash use the same test as
// the after-merge check. Failure to read git is never evidence of delivery.
func CheckLandings(c *crew.Crew, b *work.Book, now time.Time) Landings {
	return CheckLandingsContext(context.Background(), c, b, now)
}

// CheckLandingsContext also carries the caller's deadline and Git isolation
// through the branch reads of a self-contained offline delivery.
func CheckLandingsContext(parent context.Context, c *crew.Crew, b *work.Book, now time.Time) Landings {
	found := Landings{}
	ctx, cancel := context.WithTimeout(parent, workBranchesFor)
	defer cancel()
	rules := deliveryRules(c, b.Tasks)
	var view *reached.View
	// A slow repository gets a fraction of the pass. Vary the starting
	// point so a long tail of unrelated works gets its turn too.
	start := rand.IntN(max(len(b.Works), 1))
	for i := range b.Works {
		if ctx.Err() != nil {
			break
		}
		w := b.Works[(start+i)%len(b.Works)]
		if !w.State.Open() || !b.Status(w.ID, now).Ready {
			continue
		}
		if w.Acceptance != "" {
			steps := b.Steps(w.ID)
			l := landing{acceptBinding: acceptance.Binding(w, steps)}
			if err := acceptance.CheckDelivery(c, w, steps); err != nil {
				l.acceptWhy = err.Error()
			}
			found[w.ID] = l
		}
		for _, t := range b.Steps(w.ID) {
			if ctx.Err() != nil {
				break
			}
			if _, needed := rules.merge(w, t); !needed {
				continue
			}
			if _, seen := found[t.ID]; seen {
				continue
			}
			if view == nil {
				items, _, _ := (&asks.Store{Dir: c.Layout().Asks(), Rename: c.Canonical}).Scan()
				v := reached.NewView(b.Tasks, items)
				view = &v
			}
			check, stop := context.WithTimeout(ctx, workBranchesFor/4)
			rec, _, stale, err := reached.Now(check, *view, t, "zmina", now)
			stop()
			if err != nil {
				rec = nil
			}
			found[t.ID] = landing{step: t, record: rec, stale: stale}
		}
	}
	return found
}

// ApplyLandings runs under the lock before the book has derived any status.
// Persist fresh evidence before it can support a closure.
func ApplyLandings(s *shift.Shift, b *work.Book, checks Landings) {
	verified := map[string]bool{}
	for i, t := range b.Tasks {
		l, ok := checks[t.ID]
		if !ok || l.record == nil || !l.current(t) {
			continue
		}
		if t.Reached == nil || l.stale != nil {
			if !reached.Keep(s, t.ID, l.record, l.stale) {
				continue
			}
			b.Tasks[i].Reached = l.record
		}
		verified[t.ID] = true
	}
	assess(s.Crew, b, verified)
	// An ordinary ready part can finish in this sweep. An acceptance
	// part still has a final byte check that can fail at commit. Its
	// parent waits for the recorded child closure regardless of order.
	for _, part := range b.Works {
		if !part.State.Open() || part.Acceptance == "" {
			continue
		}
		for _, raw := range part.Parents {
			ref, err := work.ParseRef(raw)
			if err == nil && ref.Local(b.Node, b.Crew) && b.Pending[ref.ID] == "" {
				b.Pending[ref.ID] = "confirmed delivery of " + part.ID
			}
		}
	}
	for _, w := range b.Works {
		if !w.State.Open() || w.Acceptance == "" || b.Pending[w.ID] != "" {
			continue
		}
		l := checks[w.ID]
		if l.acceptBinding != acceptance.Binding(w, b.Steps(w.ID)) {
			b.Pending[w.ID] = "fresh acceptance evidence"
		} else if l.acceptWhy != "" {
			b.Pending[w.ID] = l.acceptWhy
		}
	}
}

func assess(c *crew.Crew, b *work.Book, verified map[string]bool) {
	rules := deliveryRules(c, b.Tasks)
	b.Pending = map[string]string{}
	for _, w := range b.Works {
		if !w.State.Open() {
			continue
		}
		steps := b.Steps(w.ID)
		switch w.Delivery {
		case work.Out:
			if w.OutReceipt() == "" {
				b.Pending[w.ID] = "record an approved delivery with zmina work out " + w.ID
			}
		case work.Artifact:
			if !hasArtifact(c.StateDir(), steps) {
				b.Pending[w.ID] = "a saved author result with artifacts"
			}
		case "", work.Auto, work.Merge:
			b.Pending[w.ID] = rules.missing(w, steps, verified)
		default:
			b.Pending[w.ID] = "unknown delivery requirement " + w.Delivery
		}
		if w.Acceptance != "" && b.Pending[w.ID] == "" {
			r, err := acceptance.Load(c.StateDir(), w.ID, w.Acceptance)
			if err == nil {
				err = r.Approved(w, steps)
			}
			if err != nil {
				b.Pending[w.ID] = "acceptance: " + err.Error()
			} else if verified == nil {
				b.Pending[w.ID] = "acceptance: verify the staged files again at delivery"
			}
		}
	}
}

func (r requirements) missing(w work.Work, steps []task.Task, verified map[string]bool) string {
	needsMerge := false
	for _, t := range steps {
		want, needed := r.merge(w, t)
		if !needed {
			continue
		}
		needsMerge = true
		got := t.Reached
		if got == nil || got.Commit == "" || got.Into == "" || want.line != "" && got.Into != want.line ||
			want.head != "" && got.Head != want.head || work.Head(t) != "" && got.Head != work.Head(t) {
			return t.ID + " to reach " + targetName(want.line)
		}
		if !verified[t.ID] {
			return "confirmation of " + t.ID + " on " + targetName(want.line)
		}
	}
	if w.Delivery == work.Merge && !needsMerge {
		return "a step with a recorded merge"
	}
	return ""
}

func targetName(line string) string {
	if line == "" {
		return "its target branch"
	}
	return line
}

func hasArtifact(dir string, steps []task.Task) bool {
	for _, t := range steps {
		rev := work.ResultRevision(t)
		if rev == "" {
			continue
		}
		d, err := record.Load(dir, "result", t.ID, rev)
		if err != nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(d.Values["artifacts"])) {
		case "", "-", "none", "n/a", "null":
		default:
			return true
		}
	}
	return false
}
