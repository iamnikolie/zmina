package move

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// samePlace reports whether two paths are one place, symbolic links followed.
func samePlace(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)

	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}

	return ra == rb
}

// FactOfRepo is what this node says of the repository at a home-relative top level: whether it is a checkout's top level, and its origin.
func FactOfRepo(top string) RepoFact {
	f := RepoFact{Top: top}
	abs := Expand(top)

	got, err := worktree.TopLevel(abs)
	if err != nil || !samePlace(got, abs) {
		return f
	}

	f.Found = true
	f.Origin, _ = worktree.Origin(got)
	f.Push, _ = worktree.PushOrigin(got)

	return f
}

// DirtyOf names the checkouts of the role that hold uncommitted work a move does not carry: its own directory, and the main checkout of
// a task that has no worktree of its own. The uncommitted work of a task's worktree is carried (a commit made of it).
func DirtyOf(r *crew.Role, tasks []task.Task) []string {
	var out []string

	seen := map[string]bool{}

	check := func(dir, what string) {
		top, err := worktree.TopLevel(dir)
		if err != nil || seen[top] {
			return
		}

		seen[top] = true

		if d, err := (&worktree.Tree{Repo: top, Path: top}).Dirty(); err == nil && d != "" {
			out = append(out, Portable(top)+" ("+what+")")
		}
	}

	if r != nil && r.Dir != "" {
		check(r.Dir, "the role's directory")
	}

	for _, t := range tasks {
		if t.Repo != "" && t.Worktree == "" {
			check(t.Repo, "the repository of "+t.ID+", which has no worktree")
		}
	}

	return out
}

// UnfitOf names the worktrees of the tasks whose uncommitted work cannot travel: a merge, rebase, cherry-pick or revert in progress,
// conflicts, a nested repository, a worktree that is not on the task's branch. No --force carries them, so the owner is told before the
// role is touched. Each is "T-n: <what>". A task another node asked for (remote_request) is one too, whatever its worktree holds: a
// move does not carry the request yet, and the outcome would go back from the wrong node.
func UnfitOf(tasks []task.Task) []string {
	var out []string

	for _, t := range tasks {
		if r := t.RemoteRequest; r != nil {
			out = append(out, fmt.Sprintf("%s: asked from %s (remote request %s), which a move does not carry yet; close it first", t.ID,
				strings.Join(strings.Fields(tmux.Printable(r.From.String())), " "), strings.Join(strings.Fields(tmux.Printable(r.ID)), " ")))

			continue
		}

		if t.Repo == "" || t.Branch == "" || !dirExists(t.Worktree) {
			continue
		}

		tree := &worktree.Tree{Repo: t.Repo, Path: t.Worktree, Branch: t.Branch, Base: t.Base}
		if err := tree.CheckCarry(); err != nil {
			out = append(out, t.ID+": "+err.Error())
		}
	}

	return out
}

// RepoFactsOf are the repositories a move of the role needs on both nodes: the one its own directory is in, and each task's.
func RepoFactsOf(r *crew.Role, tasks []task.Task) []RepoFact {
	var out []RepoFact

	seen := map[string]bool{}

	add := func(dir string) {
		top, err := worktree.TopLevel(dir)
		if err != nil || seen[top] {
			return
		}

		seen[top] = true
		out = append(out, FactOfRepo(Portable(top)))
	}

	if r != nil && r.Dir != "" {
		add(r.Dir)
	}

	for _, t := range tasks {
		if t.Repo != "" {
			add(t.Repo)
		}
	}

	return out
}

// AnswerOf is a journal as a poll says it.
func AnswerOf(j Journal, why string) PollAnswer {
	if j.Phase == PhaseReady {
		return PollAnswer{State: StateReady, Phase: j.Phase, Bundle: j.Bundle}
	}

	return PollAnswer{State: StatePending, Phase: j.Phase, Why: why}
}

// JournalHolds are the ids of the tasks a journal carries.
func JournalHolds(j Journal) []string {
	ids := make([]string, 0, len(j.Tasks))
	for _, t := range j.Tasks {
		ids = append(ids, t.ID)
	}

	return ids
}

// TakingWhy says what a marker of a take means: whether the take is running (its lock is held) or was cut short.
func TakingWhy(layout crew.Layout, role string, m Taking) string {
	release, err := Lock(layout, role, 0)
	if errors.Is(err, ErrBusy) {
		return "a take of " + m.ID + " is running here"
	}

	if err == nil {
		release()
	}

	return "a take of " + m.ID + " was cut short here: zmina seat move " + role + " <node> --resume " + m.ID + " takes it again, --abort " + m.ID + " takes away what it made and calls the move off"
}

func dirExists(p string) bool {
	st, err := os.Stat(p)

	return err == nil && st.IsDir()
}

// RefAt is a private ref of a move in a repository of this node.
type RefAt struct {
	Repo, Ref string
}

// DropRefs takes the private refs of a move away: the local ones now, and origin's as far as origin answers in the time given (a
// ref that stays there is clutter, not work: nothing is lost by it).
func DropRefs(ctx context.Context, refs []RefAt) (left []string) {
	for _, r := range refs {
		_ = worktree.DropRef(r.Repo, r.Ref)
	}

	ctx, cancel := context.WithTimeout(ctx, moveRefTimeout)
	defer cancel()

	done := map[string]bool{}

	for _, r := range refs {
		if key := r.Repo + "\x00" + r.Ref; !done[key] {
			done[key] = true

			if err := worktree.DeleteRemoteRef(ctx, r.Repo, r.Ref); err != nil {
				left = append(left, r.Ref+" ("+err.Error()+")")
			}
		}
	}

	return left
}

// moveRefTimeout is how long taking the private refs of a move off origin may take after the move is over or called off.
const moveRefTimeout = 10 * time.Second

// PlaceCheck is what placeRole asks before it writes anything, and what a take asks before it keeps its receipt: the file here is the one
// the move was made from (base) or already the one it makes (after), and the place edit this node makes of it is the one the move says
// (after): a node whose zmina writes the edit differently would otherwise leave the two files two files and say they were one. changed
// says the file has still to be written.
func PlaceCheck(cr *crew.Crew, role, from, node, base, after string) (raw []byte, changed bool, err error) {
	cur := cr.Sum()

	raw, rerr := os.ReadFile(cr.Path)
	if rerr == nil {
		cur = crew.SumOf(raw)
	}

	switch cur {
	case after:
		return raw, false, nil
	case base:
	default:
		return nil, false, fmt.Errorf("the crew file here is %s, not the one the move was made from (%s): it was changed meanwhile; "+
			"zmina crew push, then zmina seat move again", txt.Short12(cur), txt.Short12(base))
	}

	if rerr != nil {
		return nil, false, fmt.Errorf("crew: %w", rerr)
	}

	edited, err := crew.PlaceAfter(raw, role, from, node)
	if err != nil {
		return nil, false, err
	}

	if got := crew.SumOf(edited); got != after {
		return nil, false, fmt.Errorf("the place edit makes a crew file of %s here, not %s that the move was made for: the two nodes' zmina write the "+
			"file differently (update the older one); nothing was written", txt.Short12(got), txt.Short12(after))
	}

	return raw, true, nil
}

// HandTask is the task's part of the bundle, after its branch is on origin: the branch as it is, and the commit of the worktree's
// uncommitted work on the private ref of the move there. The journal is saved as soon as that commit is made, before anything is pushed:
// an abort that finds the journal finds the ref.
func HandTask(ctx context.Context, cr *crew.Crew, j Journal, jt *Task, t task.Task) (BTask, error) {
	bt := BTask{ID: t.ID, Asked: t.Asked, Title: t.Title, Criteria: t.Criteria, CriteriaBy: t.CriteriaBy, Project: t.Project, URL: t.URL, Budget: t.Budget,
		Note: t.Note, Incomplete: t.HandoffIncomplete}

	if t.Repo != "" {
		origin, err := worktree.Origin(t.Repo)
		if err != nil {
			return bt, err
		}

		if origin == "" {
			return bt, fmt.Errorf("the repository %s has no origin: a move carries a branch by origin (git remote add origin <url>)", t.Repo)
		}

		bt.Repo, bt.Origin = Portable(t.Repo), origin
		jt.Repo = bt.Repo
	}

	if t.Branch != "" {
		tree := &worktree.Tree{Repo: t.Repo, Path: t.Worktree, Branch: t.Branch, Base: t.Base}
		n := TaskNumber(t.ID)

		if jt.WIP == "" && dirExists(t.Worktree) {
			commit, made, err := tree.CommitWIP(j.ID, n)
			if err != nil {
				return bt, err
			}

			if made {
				jt.WIP = commit

				if err := Save(cr.Layout(), j); err != nil {
					return bt, err
				}
			}
		}

		tip, err := worktree.Branch(t.Repo, t.Branch)
		if err != nil {
			return bt, err
		}

		if tip == "" {
			return bt, fmt.Errorf("the branch %s is gone from %s", t.Branch, t.Repo)
		}

		if jt.WIP != "" {
			if parent, err := worktree.RevParse(t.Repo, jt.WIP+"^"); err != nil || parent != tip {
				return bt, fmt.Errorf("the branch %s moved since the uncommitted work was committed (it is at %s, the work is over %s)", t.Branch,
					txt.Short12(tip), strings.TrimSpace(parent))
			}
		}

		if !jt.Pushed || jt.Tip != tip {
			if err := worktree.PushContext(ctx, t.Repo, t.Branch); err != nil {
				return bt, err
			}
		}

		jt.Branch, jt.Tip, jt.Pushed = t.Branch, tip, true

		if jt.WIP != "" && !jt.WIPPushed {
			if err := worktree.PushWIP(ctx, t.Repo, jt.WIP, j.ID, n); err != nil {
				return bt, err
			}

			jt.WIPPushed = true
		}

		bt.Branch, bt.Base, bt.Fork, bt.Tip, bt.WIP = t.Branch, t.Base, t.Fork, tip, jt.WIP
	}

	for kind, ref := range map[string]*record.Ref{"checkpoint": t.Checkpoint, "result": t.Result} {
		if ref == nil {
			continue
		}

		src := ref.Task
		if src == "" {
			src = t.ID
		}

		d, err := record.Load(cr.StateDir(), kind, src, ref.Revision)
		if err != nil {
			// A record that is gone is no reason to keep the work here: the handoff says it is incomplete.
			bt.Incomplete = true

			continue
		}

		if kind == "checkpoint" {
			bt.Checkpoint = &d
		} else {
			bt.Result = &d
		}
	}

	return bt, nil
}

// TaskIDsOf names the tasks by id, or says there is none.
func TaskIDsOf(ts []task.Task) string {
	ids := make([]string, 0, len(ts))
	for _, t := range ts {
		ids = append(ids, t.ID)
	}

	if len(ids) == 0 {
		return "no task"
	}

	return strings.Join(ids, ", ")
}

// NoCrewForMove says what a node without the crew does about it: the owner sends it the file.
func NoCrewForMove(key string, err error) error {
	return fmt.Errorf("%w on this node: zmina crew push <node> --create sends %s the crew file first", err, key)
}
