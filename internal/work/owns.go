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

// Adopt makes the work own o. A branch can gain a worktree, and an explicit adoption
// supersedes a pile assignment even on the same work. Repeating it changes nothing.
func (w *Work) Adopt(o Owned, same func(a, b string) bool) bool {
	for i, p := range w.Adopted {
		if !p.Same(o, same) {
			continue
		}

		if p.How == OwnedPile && o.How == OwnedHand {
			p.How, p.From, p.By, p.At = o.How, o.From, o.By, o.At
			if o.Worktree != "" {
				p.Worktree = o.Worktree
			}
			if p.Branch == "" {
				p.Branch = o.Branch
			}

			w.Adopted[i] = p

			return true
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

// Forget removes an unchanged adoption from the snapshot taken before reading git.
// With treeOnly it keeps a single entry for the surviving branch.
func (w *Work) Forget(o Owned, treeOnly bool, same func(a, b string) bool) bool {
	o.At = o.At.UTC()
	for i, p := range w.Adopted {
		p.At = p.At.UTC()
		// A new adoption can name the very same paths. Compare the record as written,
		// including provenance, without following a link that may now point elsewhere.
		if p != o {
			continue
		}

		if treeOnly && p.Branch != "" {
			j := slices.IndexFunc(w.Adopted, func(q Owned) bool {
				return q.Worktree == "" && q.Branch == p.Branch && same(q.Repo, p.Repo)
			})
			if j < 0 {
				w.Adopted[i].Worktree = ""
				return true
			}

			// A pile entry can be released on a later adoption. Never let a
			// duplicate replace an explicit or landed branch with a pile entry.
			if w.Adopted[j].How == OwnedPile && p.How != OwnedPile {
				w.Adopted[j] = w.Adopted[i]
				w.Adopted[j].Worktree = ""
			}
		}

		w.Adopted = slices.Delete(w.Adopted, i, i+1)

		return true
	}

	return false
}

// Release takes o off the work when the pass over the ownerless put it here: one adopted by hand or by a landing stays. It
// reports whether it took it off.
func (w *Work) Release(o Owned, same func(a, b string) bool) bool {
	n := len(w.Adopted)
	w.Adopted = slices.DeleteFunc(w.Adopted, func(p Owned) bool { return p.How == OwnedPile && p.Same(o, same) })

	return len(w.Adopted) != n
}
