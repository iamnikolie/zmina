package work

import (
	"slices"
	"time"
)

// How a work came to own a branch or worktree (Owned.How).
const (
	// OwnedLand: a step of the work landed in the branch (zmina task land --into).
	OwnedLand = "land"
	// OwnedHand: adopted by hand (zmina work adopt).
	OwnedHand = "hand"
	// OwnedPile: put here by the pass over the ownerless (zmina work ownerless --adopt), sure of the work, or held by the
	// work that keeps the unsure ones until someone adopts each where it belongs.
	OwnedPile = "pile"
)

// Owned is a branch or a worktree of a repository that a work owns though no step of it made it: the repository's main
// checkout (Repo), the branch, the worktree's directory, or both when the worktree is on the branch; how it came (How), from
// what (a task that landed in it, why the pass chose the work), who adopted it and when.
type Owned struct {
	Repo     string    `json:"repo"`
	Branch   string    `json:"branch,omitempty"`
	Worktree string    `json:"worktree,omitempty"`
	How      string    `json:"how"`
	From     string    `json:"from,omitempty"`
	By       string    `json:"by,omitempty"`
	At       time.Time `json:"at,omitzero"`
}

// Same reports whether o and p name one branch or worktree: one repository, and one branch, or one worktree when both name
// one. same compares two paths (links resolved by the caller).
func (o Owned) Same(p Owned, same func(a, b string) bool) bool {
	if !same(o.Repo, p.Repo) {
		return false
	}

	if o.Worktree != "" && p.Worktree != "" {
		return same(o.Worktree, p.Worktree)
	}

	return o.Branch != "" && o.Branch == p.Branch
}

// Adopt makes the work own o; it reports false, and changes nothing, when it owns it already. A worktree the work owns by its
// branch alone gains the directory.
func (w *Work) Adopt(o Owned, same func(a, b string) bool) bool {
	for i, p := range w.Adopted {
		if !p.Same(o, same) {
			continue
		}

		if p.Worktree == "" && o.Worktree != "" {
			w.Adopted[i].Worktree = o.Worktree

			return true
		}

		return false
	}

	w.Adopted = append(w.Adopted, o)

	return true
}

// Release takes o off the work when the pass over the ownerless put it here: one adopted by hand or by a landing stays. It
// reports whether it took it off.
func (w *Work) Release(o Owned, same func(a, b string) bool) bool {
	n := len(w.Adopted)
	w.Adopted = slices.DeleteFunc(w.Adopted, func(p Owned) bool { return p.How == OwnedPile && p.Same(o, same) })

	return len(w.Adopted) != n
}
