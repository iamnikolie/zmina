package cmd

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/iamnikolie/zmina/internal/claim"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// marksShown is how many marks task show and a record's view print before they point at --full; marksAsked how many of
// what is only claimed a review task's text lists.
const (
	marksShown = 10
	marksAsked = 12
)

// taskWorld is what is so for a task's record: git in the task's repo for commits, the task's worktree for relative paths.
type taskWorld struct {
	t        task.Task
	head     string
	headErr  error
	headRead bool
}

func newTaskWorld(t task.Task) *taskWorld { return &taskWorld{t: t} }

// repo is the repository to ask git in: the task's repo, else its worktree.
func (w *taskWorld) repo() string {
	if w.t.Repo != "" {
		return w.t.Repo
	}

	return w.t.Worktree
}

func (w *taskWorld) Commit(name string) (string, error) {
	repo := w.repo()
	if repo == "" {
		return "", errors.New("the task has no repo to look in")
	}

	return worktree.RevParse(repo, name)
}

func (w *taskWorld) Where(id string) (string, bool, bool, error) {
	branch := w.t.Branch
	if branch == "" {
		return "", false, false, nil
	}

	if !w.headRead {
		w.headRead = true
		w.head, w.headErr = worktree.Branch(w.repo(), branch)

		if w.headErr == nil && w.head == "" {
			w.headErr = fmt.Errorf("the branch %s is gone", branch)
		}
	}

	if w.headErr != nil {
		return branch, false, false, w.headErr
	}

	on, err := worktree.IsAncestor(w.repo(), id, w.head)
	if err != nil || !on {
		return branch, false, false, err
	}

	before := false
	if worktree.IsSHA(w.t.Fork) {
		before, _ = worktree.IsAncestor(w.repo(), id, w.t.Fork)
	}

	return branch, true, before, nil
}

func (w *taskWorld) Exists(p string) (bool, error) {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return false, err
		}

		p = filepath.Join(home, rest)
	}

	if !filepath.IsAbs(p) {
		base := w.t.Worktree
		if base == "" {
			base = w.t.Repo
		}

		if base == "" {
			return false, errors.New("the task has no worktree to look in")
		}

		if _, err := os.Stat(base); err != nil {
			return false, fmt.Errorf("its worktree %s is gone", base)
		}

		p = filepath.Join(base, p)
	}

	_, err := os.Stat(p)

	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, err
	}
}

// judgeRecord marks what a record of the task says, as it is now.
func judgeRecord(t task.Task, d record.Document) []claim.Mark {
	return claim.Judge(claim.Input{Values: d.Values, Order: sectionNames(d.Shape), Criteria: t.Criteria, Result: d.Kind == "result"},
		newTaskWorld(t))
}

func sectionNames(shape crew.HandoffShape) []string {
	names := make([]string, 0, len(shape.Sections))
	for _, s := range shape.Sections {
		names = append(names, s.Name)
	}

	return names
}

// checkOf is the done check the task was closed on, for claim.Overlay; nil when none ran.
func checkOf(t task.Task) *claim.Check {
	if t.Closed == nil || t.Closed.Check == nil {
		return nil
	}

	c := t.Closed.Check

	return &claim.Check{Run: c.Run, Commit: c.Commit, Passed: c.Passed(), Nothing: c.Nothing()}
}

// taskMarks are the marks of the task's current record of kind, with what its done check backs, worst first; nil when the
// record has none (none was found, or it was saved before zmina marked records).
func taskMarks(t task.Task, kind, revision string) []claim.Mark {
	ref := t.Result
	if kind == "checkpoint" {
		ref = t.Checkpoint
	}

	if ref == nil || ref.Revision != revision || len(ref.Marks) == 0 {
		return nil
	}

	return claim.Sorted(claim.Overlay(ref.Marks, t.Criteria, checkOf(t)))
}

// printMarks prints the marks of the task's record of kind at revision under its view: their tally and each in a line,
// worst first; the first marksShown of them unless full.
func printMarks(w io.Writer, t task.Task, kind, revision string, full bool) {
	marks := taskMarks(t, kind, revision)
	if len(marks) == 0 {
		return
	}

	ref := t.Result
	if kind == "checkpoint" {
		ref = t.Checkpoint
	}

	fmt.Fprintf(w, "  marks: %s · what zmina saw itself of the text when it was saved (%s), no model; claimed is the worker's word\n",
		claim.Tally(marks), ref.At.Local().Format("2006-01-02 15:04"))

	for i, m := range marks {
		if !full && i == marksShown {
			fmt.Fprintf(w, "    … %d more: zmina task show %s --full\n", len(marks)-i, t.ID)
			break
		}

		line := donecheck.Line(m.Line())
		if !full {
			line = clip(line, 200)
		}

		fmt.Fprintln(w, "    "+line)
	}
}

// reviewMarks is what a review task's text says of the author's result: zmina marks it now (git, the file system and the check
// the task was closed on) and lists what it did not see itself, so that the reviewer starts from it.
func reviewMarks(stateDir string, of task.Task, crewCmd string) string {
	if of.Result == nil {
		return ""
	}

	d, err := record.Load(stateDir, "result", recordTask(of, "result", of.Result.Revision), of.Result.Revision)
	if err != nil {
		return ""
	}

	marks := claim.Sorted(claim.Overlay(judgeRecord(of, d), of.Criteria, checkOf(of)))
	if len(marks) == 0 {
		return "zmina found no fact in it to check (a commit, a path, a test run, a criterion): all of it is the author's word.\n"
	}

	var open []claim.Mark

	for _, m := range marks {
		if m.Open() {
			open = append(open, m)
		}
	}

	var b strings.Builder

	fmt.Fprintf(&b, "zmina's marks on that result (git, the file system and the task's done check, no model): %s.", claim.Tally(marks))

	if len(open) == 0 {
		b.WriteString(" Every fact of it zmina can check held; the rest of what it says is the author's word.\n")

		return b.String()
	}

	b.WriteString(" Start from what zmina did not see itself:\n")

	for i, m := range open {
		if i == marksAsked {
			fmt.Fprintf(&b, "- … %d more: %s task show %s --full\n", len(open)-i, crewCmd, of.ID)
			break
		}

		fmt.Fprintf(&b, "- %s\n", clip(donecheck.Line(m.Line()), 240))
	}

	return b.String()
}
