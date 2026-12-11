package onboarding

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
	"github.com/iamnikolie/zmina/internal/worktree"
)

const (
	initialPage = "<!doctype html>\n<h1>Project home</h1>\n"
	updatedPage = initialPage + "<p>Release date: 12 January 2031</p>\n"
)

// Delivery is printed only after re-reading the receipt and the merged file.
type Delivery struct {
	Directory string `json:"directory,omitempty"`
	Work      string `json:"work"`
	Request   string `json:"request"`
	Author    string `json:"author_task"`
	Revision  string `json:"result_revision"`
	Review    string `json:"review_task"`
	Waiting   string `json:"before_merge"`
	Base      string `json:"base"`
	Head      string `json:"head"`
	Merge     string `json:"merge"`
	Receipt   string `json:"receipt"`
	Artifact  string `json:"artifact"`
	SHA256    string `json:"sha256"`
}

type demo struct {
	Delivery
	home  string
	crew  *crew.Crew
	works *work.Store
	tasks *task.Store
	asks  *asks.Store
	shift *shift.Shift
}

// Demo never opens the configured crew. It creates a new local repository and
// simulates both roles with fixed inputs and an exact content check.
func Demo(parent context.Context, keep bool) (out Delivery, err error) {
	dir, err := os.MkdirTemp("", "zmina-demo-")
	if err != nil {
		return out, err
	}
	defer func() {
		if err != nil || !keep {
			err = errors.Join(err, os.RemoveAll(dir))
		}
	}()
	home, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return out, err
	}
	home, err = filepath.Abs(home)
	if err != nil {
		return out, err
	}
	if err = fsx.MkdirAll(filepath.Join(home, "empty"), 0700); err != nil {
		return out, err
	}
	c, err := Generate("software", filepath.Join(home, "crew"), "")
	if err != nil {
		return out, err
	}
	d := demo{home: home, crew: c, works: &work.Store{Dir: c.Layout().Works()}, tasks: &task.Store{Dir: c.Layout().Tasks()}, asks: &asks.Store{Dir: c.Layout().Asks()}}
	d.shift = &shift.Shift{Crew: c, Tasks: d.tasks, Asks: d.asks, Events: &events.Log{Path: c.Layout().Events()}, By: "demo", Now: time.Now}
	ctx, cancel := context.WithTimeout(worktree.OfflineGit(parent, home), time.Minute)
	defer cancel()
	if err = d.run(ctx); err != nil {
		return out, fmt.Errorf("offline demo: %w", err)
	}
	if keep {
		d.Directory = home
	}
	return d.Delivery, nil
}

func (d *demo) run(ctx context.Context) error {
	if err := d.request(); err != nil {
		return err
	}
	path := filepath.Join(d.crew.Dir, "index.html")
	if err := fsx.CreateFile(path, []byte(initialPage), 0600); err != nil {
		return err
	}
	if err := d.commands(ctx, []string{"init", "-b", "main"}, []string{"add", "index.html"}, []string{"commit", "-m", "Create project home"}, []string{"switch", "-c", "release-date"}); err != nil {
		return err
	}
	var err error
	if d.Base, err = d.rev(ctx, "main"); err != nil {
		return err
	}
	if err = fsx.WriteFile(path, []byte(updatedPage), 0600); err != nil {
		return err
	}
	if err = d.commands(ctx, []string{"add", "index.html"}, []string{"commit", "-m", "Display release date"}); err != nil {
		return err
	}
	if d.Head, err = d.rev(ctx, "release-date"); err != nil {
		return err
	}
	if err = d.require(ctx, "index.html\n", "diff", "--name-only", d.Base, d.Head); err != nil {
		return err
	}
	if err = d.require(ctx, updatedPage, "show", d.Head+":index.html"); err != nil {
		return err
	}
	if err = d.review(); err != nil {
		return err
	}
	if err = d.settle(ctx, false); err != nil {
		return err
	}
	if err = d.commands(ctx, []string{"switch", "main"}, []string{"merge", "--no-ff", "-m", "Publish release date", "release-date"}); err != nil {
		return err
	}
	if d.Merge, err = d.rev(ctx, "main"); err != nil {
		return err
	}
	if err = d.require(ctx, d.Base+"\n"+d.Head+"\n", "rev-parse", "main^1", "main^2"); err != nil {
		return err
	}
	if err = d.require(ctx, "", "remote"); err != nil {
		return err
	}
	if err = d.require(ctx, updatedPage, "show", "main:index.html"); err != nil {
		return err
	}
	d.Artifact = "main:index.html"
	d.SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(updatedPage)))
	return d.settle(ctx, true)
}

func (d *demo) request() error {
	l, err := shift.Lock(d.crew.StateDir())
	if err != nil {
		return err
	}
	defer l.Release()
	sample := Scenarios()[0]
	d.Request = sample.Request
	w, err := d.works.Add(work.Work{By: "demo", Title: d.Request, Why: "Visitors need to know when to return.", DoneWhen: sample.Check, Delivery: work.Merge}, time.Now())
	if err != nil {
		return err
	}
	d.Work = w.ID
	t, err := d.tasks.Add(task.Task{Role: "developer", Works: []string{d.Work}, Asked: d.Request, Repo: d.crew.Dir, Branch: "release-date", Base: "main"}, time.Now())
	if err != nil {
		return err
	}
	d.Author = t.ID
	d.shift.Log("dispatcher", "work", w.ID, w.Title)
	d.shift.Log(t.Role, "task", t.ID, t.Asked)
	return nil
}

func (d *demo) review() error {
	l, err := shift.Lock(d.crew.StateDir())
	if err != nil {
		return err
	}
	defer l.Release()
	t, err := d.tasks.Get(d.Author)
	if err != nil {
		return err
	}
	now := time.Now()
	ref, err := record.Save(d.crew.StateDir(), record.Document{
		Version: 1, Kind: "result", Task: t.ID, Role: t.Role, By: "demo", At: now, Shape: d.crew.HandoffFor(d.crew.Roles[t.Role]),
		Values: map[string]string{
			"summary": "The project page shows the release date.", "done": "Added 12 January 2031 in " + d.Head,
			"remaining": "Local merge into main.", "open_questions": "None.", "artifacts": "index.html", "next_step": "Review the date and heading.",
		},
	})
	if err != nil {
		return err
	}
	d.Revision = ref.Revision
	r, err := d.tasks.Add(task.Task{Role: "reviewer", Works: []string{d.Work}, Asked: "Check the proposed page against the original request.",
		State: task.Done, Review: &task.Review{Of: t.ID, Head: d.Head, Round: 1, Verdict: task.VerdictAccept},
		Closed: &task.Closure{By: "demo", At: now, State: task.Done, Note: "Exact page content and changed paths verified."}}, now)
	if err != nil {
		return err
	}
	d.Review = r.ID
	t.State, t.Updated, t.Result, t.Fork = task.Done, now, &ref, d.Base
	t.Closed = &task.Closure{By: "demo", At: now, State: task.Done, Review: &task.ReviewDue{Task: r.ID, Round: 1, Head: d.Head}}
	if err = d.tasks.Put(t); err != nil {
		return err
	}
	d.shift.Log(t.Role, "result", t.ID, d.Revision)
	d.shift.Log(r.Role, "review", r.ID, r.Closed.Note)
	return nil
}

func (d *demo) snapshot() (*work.Book, error) {
	w, err := d.works.Get(d.Work)
	if err != nil {
		return nil, err
	}
	tasks, bad, err := d.tasks.Scan()
	if err != nil {
		return nil, err
	}
	if !w.State.Open() || len(bad) != 0 || len(tasks) != 2 {
		return nil, errors.New("incomplete demo ledger")
	}
	return &work.Book{Node: "offline", Crew: d.crew.Name, Works: []work.Work{w}, Tasks: tasks}, nil
}

// Use the production merge gate twice. The pre-merge pass must refuse delivery
// even though both tasks have finished. Read Git outside the crew lock.
func (d *demo) settle(ctx context.Context, merged bool) error {
	before, err := d.snapshot()
	if err != nil {
		return err
	}
	checks := workops.CheckLandingsContext(ctx, d.crew, before, time.Now())
	if err := ctx.Err(); err != nil {
		return err
	}
	l, err := shift.Lock(d.crew.StateDir())
	if err != nil {
		return err
	}
	defer l.Release()
	b, err := d.snapshot()
	if err != nil {
		return err
	}
	workops.ApplyLandings(d.shift, b, checks)
	st := b.Status(d.Work, time.Now())
	if !merged {
		if st.Ready || st.WaitsOn != "delivery" {
			return errors.New("expected work to wait for the merge")
		}
		d.Waiting = st.Now
		return nil
	}
	if !st.Ready {
		return fmt.Errorf("merge unconfirmed: %s", st.Now)
	}
	if err = workops.Complete(d.shift, b, b.Works[0], time.Now()); err != nil {
		return err
	}
	w, err := d.works.Get(d.Work)
	if err != nil {
		return err
	}
	if w.State != work.Done || w.Closed == nil || len(w.Closed.Proof) != 2 {
		return errors.New("incomplete closure evidence")
	}
	for _, p := range w.Closed.Proof {
		switch p.Task {
		case d.Author:
			if p.Head != d.Head || p.Commit != d.Merge || p.Into != "main" || p.Revision != d.Revision {
				return errors.New("author proof mismatch")
			}
		case d.Review:
			if p.ReviewOf != d.Author || p.Head != d.Head || p.Verdict != task.VerdictAccept {
				return errors.New("review proof mismatch")
			}
		default:
			return errors.New("unexpected proof")
		}
	}
	if _, err = record.Load(d.crew.StateDir(), "result", d.Author, d.Revision); err != nil {
		return err
	}
	item, err := d.asks.Get(w.Closed.Notice)
	if err != nil {
		return err
	}
	if !item.Quiet || item.Work != d.Work || item.Receipt == "" || item.Receipt != w.Closed.Receipt {
		return errors.New("receipt mismatch")
	}
	d.Receipt = item.ID
	return nil
}

func (d *demo) git(ctx context.Context, args ...string) (string, error) {
	raw, err := worktree.OfflineCommand(ctx, d.home, d.crew.Dir, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", args[0], err, strings.TrimSpace(string(raw)))
	}
	return string(raw), nil
}

func (d *demo) commands(ctx context.Context, commands ...[]string) error {
	for _, args := range commands {
		if _, err := d.git(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}

func (d *demo) rev(ctx context.Context, ref string) (string, error) {
	out, err := d.git(ctx, "rev-parse", "--verify", ref)
	return strings.TrimSpace(out), err
}

func (d *demo) require(ctx context.Context, want string, args ...string) error {
	got, err := d.git(ctx, args...)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("unexpected git %s output", args[0])
	}
	return nil
}
