package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// Every branch and worktree of the crew's repositories has an owner: a task (its own branch and worktree, recorded on it) or a
// work (Work.Adopted: an integration branch a step landed in, one adopted by hand, one the pass over the ownerless put there).
// A line (main, the main checkout's branch, a task's base) and a kept copy of dropped work (zmina-preserve/) need none.

// ownerlessTimeout bounds the git reads of one listing of the ownerless.
var ownerlessTimeout = 30 * time.Second

// sameDir compares two directories, links resolved: the one way the work file's paths are compared.
var sameDir = worktree.SamePath

// keepsWork is the title of the work the pass over the ownerless files to keep the branches and worktrees it could not place.
const keepsWork = "Branches and worktrees made outside tasks are each in their own work, or removed"

// looseItem is a branch or worktree no task and no work owns: its repository, branch, worktree (when there is one on it),
// head, how its work stands against the repository's main line, and the works the pass would give it (Works, sure) or why it
// is unsure.
type looseItem struct {
	Repo     string   `json:"repo"`
	Branch   string   `json:"branch,omitempty"`
	Worktree string   `json:"worktree,omitempty"`
	Head     string   `json:"head,omitempty"`
	Prunable bool     `json:"prunable,omitempty"`
	In       string   `json:"in,omitempty"`
	Works    []string `json:"works,omitempty"`
	Why      string   `json:"why"`
}

// owned is the item as a work owns it.
func (l looseItem) owned(how, from, by string, at time.Time) work.Owned {
	return work.Owned{Repo: l.Repo, Branch: l.Branch, Worktree: l.Worktree, How: how, From: from, By: by, At: at}
}

// name is the item in words: `branch ui/board`, `worktree /x (branch ui/board)`, `worktree /x (detached)`.
func (l looseItem) name() string {
	switch {
	case l.Worktree == "":
		return "branch " + l.Branch
	case l.Branch == "":
		return "worktree " + l.Worktree + " (detached)"
	}

	return "worktree " + l.Worktree + " (branch " + l.Branch + ")"
}

// key names the item once, for the sweep's tell-once mark.
func (l looseItem) key() string { return l.Repo + "\x00" + l.Branch + "\x00" + l.Worktree }

// repoTops maps each repository the crew's tasks name (as written on the task) to its main checkout; one gone is left out.
func repoTops(tasks []task.Task) map[string]string {
	tops := map[string]string{}
	seen := map[string]bool{}

	for _, t := range tasks {
		if t.Repo == "" || seen[t.Repo] {
			continue
		}

		seen[t.Repo] = true

		if fi, err := os.Stat(t.Repo); err != nil || !fi.IsDir() {
			continue
		}

		if top, err := worktree.MainCheckout(t.Repo); err == nil {
			tops[t.Repo] = worktree.Resolved(top)
		}
	}

	return tops
}

// ownerless lists the branches and worktrees of the crew's repositories (those its tasks name) that no task and no work owns,
// each with how its work stands against the main line and the works the pass would give it. A repository git cannot read is a
// problem, and the rest are listed.
func ownerless(ctx context.Context, tasks []task.Task, works []work.Work) (items []looseItem, problems []string) {
	tops := repoTops(tasks)

	var repos []string

	for _, top := range tops {
		if !slices.Contains(repos, top) {
			repos = append(repos, top)
		}
	}

	sort.Strings(repos)

	for _, repo := range repos {
		var here []task.Task

		for _, t := range tasks {
			if tops[t.Repo] == repo {
				here = append(here, t)
			}
		}

		got, err := ownerlessIn(ctx, repo, here, works)
		if err != nil {
			problems = append(problems, repo+": "+err.Error())

			if ctx.Err() != nil {
				break
			}

			continue
		}

		items = append(items, got...)
	}

	return items, problems
}

// ownerlessIn is ownerless for one repository, its main checkout, and the tasks of it.
func ownerlessIn(ctx context.Context, repo string, tasks []task.Task, works []work.Work) ([]looseItem, error) {
	branches, err := worktree.Branches(ctx, repo)
	if err != nil {
		return nil, err
	}

	trees, err := worktree.Worktrees(ctx, repo)
	if err != nil {
		return nil, err
	}

	mainLine := ""
	lines := map[string]bool{loop.Main: true, "master": true}

	if len(trees) > 0 && trees[0].Branch != "" {
		lines[trees[0].Branch] = true
		mainLine = trees[0].Branch
	}

	if slices.ContainsFunc(branches, func(b worktree.BranchAt) bool { return b.Name == loop.Main }) {
		mainLine = loop.Main
	}

	// Paths are compared as the files are, links resolved, and a task's worktree that is gone as written.
	ownBranch, ownTree := map[string]bool{}, map[string]bool{}

	for _, t := range tasks {
		if t.Branch != "" {
			ownBranch[t.Branch] = true
		}

		if t.Base != "" {
			lines[t.Base] = true
		}

		if t.Worktree != "" {
			ownTree[worktree.Resolved(t.Worktree)] = true
		}
	}

	for _, w := range works {
		for _, o := range w.Adopted {
			if !sameDir(o.Repo, repo) {
				continue
			}

			if o.Branch != "" {
				ownBranch[o.Branch] = true
			}

			if o.Worktree != "" {
				ownTree[worktree.Resolved(o.Worktree)] = true
			}
		}
	}

	owned := func(b string) bool {
		return lines[b] || ownBranch[b] || strings.HasPrefix(b, "zmina-preserve/")
	}

	var items []looseItem

	looseTree := map[string]bool{}

	for _, wt := range trees {
		if wt.Main {
			continue
		}

		if ownTree[worktree.Resolved(wt.Path)] {
			// A branch checked out in a worktree a task or a work owns goes with it.
			if wt.Branch != "" {
				ownBranch[wt.Branch] = true
			}

			continue
		}

		if wt.Branch != "" && owned(wt.Branch) {
			continue
		}

		looseTree[wt.Branch] = wt.Branch != ""
		items = append(items, looseItem{Repo: repo, Branch: wt.Branch, Worktree: wt.Path, Head: wt.Head, Prunable: wt.Prunable})
	}

	for _, b := range branches {
		if owned(b.Name) || looseTree[b.Name] {
			continue
		}

		items = append(items, looseItem{Repo: repo, Branch: b.Name, Head: b.Head})
	}

	for i := range items {
		items[i].In = standing(ctx, repo, mainLine, items[i].Head)
		items[i].Works, items[i].Why = placeLoose(items[i], tasks, works)
	}

	return items, nil
}

// standing says how head's work stands against line, as the landing record judges it (a merge, or every commit's patch in
// it): `in main (merge)`, `in main (patch)`, `3 commits not in main`; empty when git cannot tell.
func standing(ctx context.Context, repo, line, head string) string {
	if line == "" || head == "" || strings.Trim(head, "0") == "" {
		return ""
	}

	how, _, err := worktree.Reach(ctx, repo, line, head, "")
	if err != nil {
		return ""
	}

	if how != "" {
		return "in " + line + " (" + how + ")"
	}

	n, err := worktree.Ahead(ctx, repo, line, head)
	if err != nil {
		return ""
	}

	return strconv.Itoa(n) + " " + plural(n, "commit", "commits") + " not in " + line
}

// looseIDRe is a task's id in a branch's or a worktree's name: zmina/t-12, next-T-12, zmina-T-12.
var looseIDRe = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])t-(\d+)(?:$|[^0-9])`)

// placeLoose is the works an item goes to when the pass is sure, else none and why not: every task its name names, or that
// landed in it (an integration branch), is a step of works of this crew, and the item goes to them all.
func placeLoose(l looseItem, tasks []task.Task, works []work.Work) ([]string, string) {
	byID := map[string]task.Task{}
	for _, t := range tasks {
		byID[t.ID] = t
	}

	var (
		from []string
		why  string
	)

	for _, name := range []string{l.Branch, filepath.Base(l.Worktree)} {
		if name == "" || name == "." {
			continue
		}

		for _, m := range looseIDRe.FindAllStringSubmatch(name, -1) {
			id := "T-" + m[1]
			if _, ok := byID[id]; ok && !slices.Contains(from, id) {
				from = append(from, id)
			}
		}
	}

	if len(from) > 0 {
		why = "its name names " + strings.Join(from, ", ")
	}

	if l.Branch != "" {
		var landed []string

		for _, t := range tasks {
			if (t.Landed != nil && t.Landed.Into == l.Branch || t.Landing != nil && t.Landing.Into == l.Branch) &&
				!slices.Contains(from, t.ID) {
				landed = append(landed, t.ID)
			}
		}

		if len(landed) > 0 {
			from = append(from, landed...)

			if why != "" {
				why += "; "
			}

			why += strings.Join(landed, ", ") + " landed in it"
		}
	}

	if len(from) == 0 {
		return nil, "no task names it or landed in it"
	}

	var out []string

	for _, id := range from {
		var local []string

		for _, ref := range byID[id].Works {
			if slices.ContainsFunc(works, func(w work.Work) bool { return w.ID == ref }) {
				local = append(local, ref)
			}
		}

		if len(local) == 0 {
			return nil, why + ", and " + id + " is a step of no work here"
		}

		for _, ref := range local {
			if !slices.Contains(out, ref) {
				out = append(out, ref)
			}
		}
	}

	sort.Slice(out, func(i, j int) bool { return workNum(out[i]) < workNum(out[j]) })

	return out, why
}

func workNum(id string) int {
	n, _ := strconv.Atoi(strings.TrimPrefix(work.Normalize(id), "W-"))

	return n
}

// readOwnerless lists the crew's ownerless branches and worktrees from the files as they are, no lock held while git reads.
func readOwnerless(ctx context.Context, s *shift.Shift) ([]looseItem, []string, error) {
	tasks, _, err := taskStore(s.Crew).Scan()
	if err != nil {
		return nil, nil, err
	}

	works, _, err := workStore(s.Crew).Scan()
	if err != nil {
		return nil, nil, err
	}

	items, problems := ownerless(ctx, tasks, works)

	return items, problems, nil
}

func (a *app) workOwnerlessCommand() *cobra.Command {
	var (
		adopt, asJSON bool
	)

	c := &cobra.Command{
		Use: "ownerless [--adopt] [--json]",
		Short: "List the branches and worktrees of the crew's repositories that no task and no work owns, each with where its " +
			"work stands and the work it would go to; --adopt gives each its work and asks the owner once about the unsure",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			var items []looseItem

			err := a.readState(func(s *shift.Shift) error {
				ctx, cancel := context.WithTimeout(cmd.Context(), ownerlessTimeout)
				defer cancel()

				got, problems, err := readOwnerless(ctx, s)
				for _, p := range problems {
					fmt.Fprintln(a.err, "zmina: "+p)
				}

				items = got

				return err
			})
			if err != nil {
				return err
			}

			if asJSON && !adopt {
				if items == nil {
					items = []looseItem{}
				}

				return json.NewEncoder(a.out).Encode(items)
			}

			if len(items) == 0 {
				fmt.Fprintln(a.out, "every branch and worktree has its task or its work")

				return nil
			}

			if !adopt {
				a.printLoose(items)

				return nil
			}

			return a.withState(func(s *shift.Shift) error { return a.adoptPile(s, items) })
		},
	}

	c.Flags().BoolVar(&adopt, "adopt", false, "give each its work: the sure ones the works named, the rest one work that keeps them, "+
		"and the owner one check about those")
	c.Flags().BoolVar(&asJSON, "json", false, "the list as JSON")

	return c
}

// printLoose prints the items by repository.
func (a *app) printLoose(items []looseItem) {
	repo, sure := "", 0

	for _, l := range items {
		if l.Repo != repo {
			repo = l.Repo
			fmt.Fprintln(a.out, repo)
		}

		fmt.Fprintf(a.out, "  %s\n", looseLine(l))

		if len(l.Works) > 0 {
			sure++
		}
	}

	fmt.Fprintf(a.out, "%d ownerless, %d of them sure of their work; zmina work ownerless --adopt gives each its work, or zmina "+
		"work adopt W-n --branch <name> | --worktree <dir> one\n", len(items), sure)
}

// looseLine is an item in one line: what it is, its head, where its work stands, where it goes.
func looseLine(l looseItem) string {
	line := l.name()

	if l.Head != "" {
		line += " " + shortSHA(l.Head)
	}

	if l.Prunable {
		line += " · prunable"
	}

	if l.In != "" {
		line += " · " + l.In
	}

	if len(l.Works) > 0 {
		return line + " → " + strings.Join(l.Works, ", ") + " (" + l.Why + ")"
	}

	return line + " → unsure: " + l.Why
}

// adoptPile gives each item its work: a sure one the works it names, the unsure ones one work filed to keep them, with one
// check for the owner listing them. Nothing is removed. It runs under the state lock, on the works as they are now.
func (a *app) adoptPile(s *shift.Shift, items []looseItem) error {
	store := workStore(s.Crew)

	adopt := func(id string, o work.Owned, what string) error {
		w, err := store.Get(id)
		if err != nil {
			return err
		}

		if !w.Adopt(o, sameDir) {
			return nil
		}

		w.Updated = s.Now()
		if err := store.Put(w); err != nil {
			return err
		}

		s.Log("", "work", w.ID, "adopted "+what)

		return nil
	}

	var unsure []looseItem

	for _, l := range items {
		if len(l.Works) == 0 {
			unsure = append(unsure, l)

			continue
		}

		for _, id := range l.Works {
			if err := adopt(id, l.owned(work.OwnedPile, l.Why, s.By, s.Now()), l.name()); err != nil {
				fmt.Fprintf(a.err, "zmina: %s: %s: %v\n", id, l.name(), err)

				continue
			}

			fmt.Fprintf(a.out, "%s adopted %s (%s)\n", id, l.name(), l.Why)
		}
	}

	if len(unsure) == 0 {
		return nil
	}

	keep, err := a.keepingWork(s)
	if err != nil {
		return err
	}

	lines := make([]string, 0, len(unsure))

	for _, l := range unsure {
		if err := adopt(keep.ID, l.owned(work.OwnedPile, l.Why, s.By, s.Now()), l.name()); err != nil {
			return err
		}

		fmt.Fprintf(a.out, "%s keeps %s (%s)\n", keep.ID, l.name(), l.Why)
		lines = append(lines, l.Repo+": "+looseLine(l))
	}

	ask, err := s.Asks.Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Role: "zmina", By: "zmina work ownerless", Work: keep.ID,
		Title: fmt.Sprintf("%d branches and worktrees have no work", len(unsure)),
		Text: keep.ID + " keeps them for now; nothing was removed. Give each the work it belongs to (zmina work adopt W-n --branch " +
			"<name> or --worktree <dir> takes it off " + keep.ID + "), or say which may go:\n" + strings.Join(lines, "\n")}, s.Now())
	if err != nil {
		return err
	}

	fmt.Fprintf(a.out, "%s: %d unsure, kept by %s; the owner is asked once, %s\n", keep.ID, len(unsure), keep.ID, ask.ID)

	return nil
}

// keepingWork is the open work that keeps the unsure ones: the one an earlier pass filed while it is open, else a new one.
func (a *app) keepingWork(s *shift.Shift) (work.Work, error) {
	works, _, err := workStore(s.Crew).Scan()
	if err != nil {
		return work.Work{}, err
	}

	for _, w := range works {
		if w.Title == keepsWork && w.State.Open() {
			return w, nil
		}
	}

	w := work.Work{Title: keepsWork, Why: "zmina found them with no task and no work to own them (zmina work ownerless)",
		DoneWhen: "zmina work show lists no branch or worktree adopted here", By: s.By, Lang: s.Crew.OwnerLang}

	made, err := workStore(s.Crew).Add(w, s.Now())
	if err != nil {
		return work.Work{}, err
	}

	s.Log("", "work", made.ID, "new, to keep the ownerless: "+made.Title)

	return made, nil
}

func (a *app) workAdoptCommand() *cobra.Command {
	var branch, tree, repo string

	c := &cobra.Command{
		Use:   "adopt <W-n> --branch <name> | --worktree <dir> [--repo <dir>]",
		Short: "Make a work own a branch or worktree made outside its steps (an integration branch, one made by hand or by an agent)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if (branch == "") == (tree == "") {
				return errors.New("name one: --branch <name> or --worktree <dir>")
			}

			o, err := handOwned(cmd.Context(), branch, tree, repo)
			if err != nil {
				return err
			}

			return a.withState(func(s *shift.Shift) error {
				store := workStore(s.Crew)

				w, err := store.Get(args[0])
				if err != nil {
					return err
				}

				o.By, o.At = s.By, s.Now()
				what := looseItem{Branch: o.Branch, Worktree: o.Worktree}.name()

				if !w.Adopt(o, sameDir) {
					fmt.Fprintf(a.out, "%s owns %s already\n", w.ID, what)

					return nil
				}

				w.Updated = s.Now()
				if err := store.Put(w); err != nil {
					return err
				}

				s.Log("", "work", w.ID, "adopted "+what+" by hand")
				fmt.Fprintf(a.out, "%s adopted %s in %s\n", w.ID, what, o.Repo)

				// A work the pass made to keep it, or one it was sure of, lets it go: by hand is where it belongs.
				all, _, err := store.Scan()
				if err != nil {
					return err
				}

				for _, other := range all {
					if other.ID == w.ID || !other.Release(o, sameDir) {
						continue
					}

					other.Updated = s.Now()
					if err := store.Put(other); err != nil {
						return err
					}

					s.Log("", "work", other.ID, "let go of "+what+": "+w.ID+" adopted it")
					fmt.Fprintf(a.out, "%s let go of it\n", other.ID)
				}

				return nil
			})
		},
	}

	c.Flags().StringVar(&branch, "branch", "", "a local branch of the repository")
	c.Flags().StringVar(&tree, "worktree", "", "a worktree's directory (its branch goes with it)")
	c.Flags().StringVar(&repo, "repo", "", "the repository of --branch (default: the one this directory is in)")

	return c
}

// handOwned reads what zmina work adopt names from git: a branch of the repository, or a worktree git lists, with its branch.
func handOwned(parent context.Context, branch, tree, repo string) (work.Owned, error) {
	ctx, cancel := context.WithTimeout(parent, ownerlessTimeout)
	defer cancel()

	if tree != "" {
		abs, err := filepath.Abs(tree)
		if err != nil {
			return work.Owned{}, err
		}

		top, err := worktree.MainCheckout(abs)
		if err != nil {
			return work.Owned{}, err
		}

		trees, err := worktree.Worktrees(ctx, top)
		if err != nil {
			return work.Owned{}, err
		}

		for _, wt := range trees {
			if !sameDir(wt.Path, abs) {
				continue
			}

			if wt.Main {
				return work.Owned{}, fmt.Errorf("%s is the repository's main checkout: it is no work's", abs)
			}

			return work.Owned{Repo: top, Branch: wt.Branch, Worktree: wt.Path, How: work.OwnedHand}, nil
		}

		return work.Owned{}, fmt.Errorf("%s: %w %s", abs, worktree.ErrNotAWorktree, top)
	}

	if repo == "" {
		repo = "."
	}

	abs, err := filepath.Abs(repo)
	if err != nil {
		return work.Owned{}, err
	}

	top, err := worktree.MainCheckout(abs)
	if err != nil {
		return work.Owned{}, err
	}

	head, err := worktree.BranchHead(ctx, top, branch)
	if err != nil {
		return work.Owned{}, err
	}

	if head == "" {
		return work.Owned{}, fmt.Errorf("%s has no branch %s", top, branch)
	}

	if branch == loop.Main {
		return work.Owned{}, fmt.Errorf("%s is the main line: it is no work's", branch)
	}

	return work.Owned{Repo: top, Branch: branch, How: work.OwnedHand}, nil
}

// adoptLanded makes the works t is a step of own the integration branch it landed in. A work that does not read is a line on
// stderr: the landing stands.
func (a *app) adoptLanded(s *shift.Shift, t task.Task, l task.Landed) {
	if t.Repo == "" || len(t.Works) == 0 {
		return
	}

	repo := t.Repo
	if top, err := worktree.MainCheckout(t.Repo); err == nil {
		repo = top
	}

	store := workStore(s.Crew)

	for _, id := range t.Works {
		if !work.ValidID(id) {
			continue // a work of another crew keeps its own branches
		}

		w, err := store.Get(id)
		if err != nil {
			fmt.Fprintf(a.err, "zmina: %s does not own %s: %v\n", id, l.Into, err)

			continue
		}

		o := work.Owned{Repo: repo, Branch: l.Into, How: work.OwnedLand, From: t.ID, By: s.By, At: s.Now()}
		if !w.Adopt(o, sameDir) {
			continue
		}

		w.Updated = s.Now()
		if err := store.Put(w); err != nil {
			fmt.Fprintf(a.err, "zmina: %s does not own %s: %v\n", id, l.Into, err)

			continue
		}

		s.Log(t.Role, "work", w.ID, "adopted branch "+l.Into+": "+t.ID+" landed in it")
	}
}

// ownerlessBeat is the daily sweep pass's look for branches and worktrees no task and no work owns: the dispatcher is told of the
// new ones once, in one note. No lock is held while git reads.
func (a *app) ownerlessBeat(parent context.Context, s *shift.Shift) []string {
	ctx, cancel := context.WithTimeout(parent, ownerlessTimeout)
	defer cancel()

	items, problems, err := readOwnerless(ctx, s)
	if err != nil {
		return []string{"ownerless: " + err.Error()}
	}

	lines := make([]string, 0, len(problems))
	for _, p := range problems {
		lines = append(lines, "ownerless: "+p)
	}

	var fresh []looseItem

	for _, l := range items {
		if firstNoiseNotice(s.Crew.StateDir(), "ownerless", l.key()) {
			fresh = append(fresh, l)
		}
	}

	if len(fresh) == 0 {
		return lines
	}

	names := make([]string, 0, len(fresh))
	for _, l := range fresh[:min(len(fresh), 5)] {
		names = append(names, l.name())
	}

	if len(fresh) > 5 {
		names = append(names, fmt.Sprintf("%d more", len(fresh)-5))
	}

	text := fmt.Sprintf("%d new %s no work owns: %s; zmina work ownerless lists them with their work, zmina work adopt W-n "+
		"--branch <name> gives one its work", len(fresh), plural(len(fresh), "branch or worktree", "branches and worktrees"),
		strings.Join(names, ", "))

	err = a.withState(func(s *shift.Shift) error {
		_, err := s.Note("worktree sweep", text, false)

		return err
	})
	if err != nil {
		return append(lines, "ownerless: "+err.Error())
	}

	return append(lines, fmt.Sprintf("worktree sweep: %d new ownerless, the dispatcher is told", len(fresh)))
}
