package work

import (
	"fmt"
	"slices"
	"strings"
)

// CheckDependency checks a proposed local edge from a work to one it needs.
// A parent needs its parts even without an explicit wait. Remote references
// cannot establish a cycle in this book, even if they reuse a local ID.
func (b *Book) CheckDependency(from, to string) error {
	if _, ok := b.Get(to); !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, to)
	}
	edges := make(map[string][]string)
	for _, w := range b.Works {
		for _, p := range w.Parents {
			if r, err := ParseRef(p); err == nil && r.Local(b.Node, b.Crew) {
				edges[r.ID] = append(edges[r.ID], w.ID)
			}
		}
		if w.Wait != nil && w.Wait.On == OnWork && w.State.Open() {
			if r, err := ParseRef(w.Wait.What); err == nil && r.Local(b.Node, b.Crew) {
				edges[w.ID] = append(edges[w.ID], r.ID)
			}
		}
	}
	// Breadth first gives a short explanation, even with multiple parents or
	// existing cycles elsewhere in an older ledger.
	prev := map[string]string{to: ""}
	q := []string{to}
	for len(q) > 0 {
		id := q[0]
		q = q[1:]
		if id == from {
			var path []string
			for id != "" {
				path = append(path, id)
				id = prev[id]
			}
			slices.Reverse(path)
			return fmt.Errorf("circular wait: %s -> %s", from, strings.Join(path, " -> "))
		}
		for _, next := range edges[id] {
			if _, seen := prev[next]; !seen {
				prev[next] = id
				q = append(q, next)
			}
		}
	}
	return nil
}
