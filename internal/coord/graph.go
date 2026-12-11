package coord

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// Scope is the evidence from one explicitly selected group of places.
// An unreadable place contributes a problem and no facts.
type Scope struct {
	Snapshots map[string]Snapshot
	Problems  []string
}

type Source struct {
	Place string    `json:"place"`
	Read  time.Time `json:"read"`
	Tick  time.Time `json:"tick,omitzero"`
}

type Edge struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
}

type Graph struct {
	Sources  []Source   `json:"sources"`
	Problems []string   `json:"problems"`
	Edges    []Edge     `json:"edges"`
	Cycles   [][]string `json:"cycles"`
}

func (s *Scope) Add(place, probe string, now time.Time, read Snapshot, err error) {
	if s.Snapshots == nil {
		s.Snapshots = map[string]Snapshot{}
	}
	if err == nil {
		err = read.Validate(place, probe, now)
	}
	if err != nil {
		s.Problems = append(s.Problems, place+": "+err.Error())
		return
	}
	s.Snapshots[place] = read
	for _, p := range read.Problems {
		s.Problems = append(s.Problems, place+": "+p)
	}
}

func (s Scope) lookup(ref string) (Item, bool) {
	place, id := split(ref)
	snap, ok := s.Snapshots[place]
	if !ok || len(snap.Problems) > 0 {
		return Item{}, false
	}
	i, ok := snap.Items[id]
	return i, ok
}

func (s Scope) Graph() Graph {
	g := Graph{Problems: slices.Clone(s.Problems)}
	unresolved := map[string]bool{}
	add := func(from, to, kind string) {
		src, srcOK := s.lookup(from)
		if srcOK && !src.active() {
			return
		}
		dst, ok := s.lookup(to)
		status := "unknown"
		switch {
		case !srcOK:
			unresolved[from] = true
		case !ok:
			unresolved[to] = true
		case dst.reviewBlock() != "":
			status = dst.reviewBlock()
		case dst.active():
			status = "waiting"
		default:
			status = dst.State
		}
		g.Edges = append(g.Edges, Edge{from, to, kind, status})
	}
	for _, p := range slices.Sorted(maps.Keys(s.Snapshots)) {
		snap := s.Snapshots[p]
		g.Sources = append(g.Sources, Source{p, snap.At, snap.Tick})
		for _, i := range snap.Items {
			ref := p + "/" + i.ID
			if i.active() && i.Wait != "" {
				add(ref, i.Wait, "wait")
			}
			if !i.active() && i.State != "parked" {
				continue
			}
			for _, parent := range i.Parents {
				kind := "part"
				if strings.HasPrefix(i.ID, "T-") {
					kind = "step"
				}
				add(parent, ref, kind)
			}
		}
	}
	for ref := range unresolved {
		g.Problems = append(g.Problems, ref+": outside scope, missing or incomplete ledger")
	}
	slices.Sort(g.Problems)
	slices.SortFunc(g.Edges, func(a, b Edge) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), cmp.Compare(a.Kind, b.Kind))
	})
	g.Edges = slices.Compact(g.Edges)
	g.Cycles = cycles(g.Edges)
	return g
}

// DFS records a witness path for each back edge. Completed, abandoned and
// unverified prerequisites never participate, including on partial scans.
func cycles(edges []Edge) [][]string {
	adj := map[string][]string{}
	for _, e := range edges {
		if e.Status == "waiting" || e.Status == reviewPending {
			adj[e.From] = append(adj[e.From], e.To)
		}
	}
	var out [][]string
	var path []string
	seen := map[string]bool{}
	stack := map[string]int{}
	var visit func(string)
	visit = func(ref string) {
		if n, ok := stack[ref]; ok {
			out = append(out, append(slices.Clone(path[n:]), ref))
			return
		}
		if seen[ref] {
			return
		}
		seen[ref] = true
		stack[ref] = len(path)
		path = append(path, ref)
		for _, next := range slices.Compact(adj[ref]) {
			visit(next)
		}
		path = path[:len(path)-1]
		delete(stack, ref)
	}
	for _, ref := range slices.Sorted(maps.Keys(adj)) {
		visit(ref)
	}
	return out
}

type Impact struct {
	Sources    []Source   `json:"sources"`
	Problems   []string   `json:"problems"`
	Seats      []Seat     `json:"seats"`
	Held       []string   `json:"held"`
	Dependents []Edge     `json:"dependents"`
	Gaps       []Coverage `json:"coverage_lost"`
}

// Impact walks prerequisite links backwards. A seat stop affects only that
// exact instance. A node stop also removes access to its open work records.
func (s Scope) Impact(place, role, node string, now time.Time) (Impact, error) {
	g := s.Graph()
	r := Impact{Sources: g.Sources, Problems: g.Problems}
	if (role == "") == (node == "") {
		return r, fmt.Errorf("choose either --role or --node")
	}
	affected := map[string]bool{}
	removed := map[string]bool{}
	included := false
	for _, src := range g.Sources {
		p := src.Place
		if role != "" && place != p || node != "" && !strings.HasPrefix(p, node+"/") {
			continue
		}
		snap := s.Snapshots[p]
		for _, name := range slices.Sorted(maps.Keys(snap.Seats)) {
			if role != "" && role != name {
				continue
			}
			included = true
			removed[p+"/"+name] = true
			r.Seats = append(r.Seats, snap.Seats[name])
		}
		if node != "" {
			included = true
		}
		for _, i := range snap.Items {
			if !i.active() {
				continue
			}
			ref := p + "/" + i.ID
			if node != "" || role == i.Role {
				affected[ref] = true
				r.Held = append(r.Held, ref)
			} else if i.WaitRole == role {
				affected[ref] = true
				r.Dependents = append(r.Dependents, Edge{ref, p + "/" + role, "role", "waiting"})
			}
		}
	}
	if !included {
		return r, fmt.Errorf("no matching seat or node in the readable scope, include its crew explicitly")
	}
	slices.Sort(r.Held)
	next := map[string][]Edge{}
	for _, e := range g.Edges {
		if e.Status == "waiting" || e.Status == reviewPending {
			next[e.To] = append(next[e.To], e)
		}
	}
	todo := slices.Sorted(maps.Keys(affected))
	for len(todo) > 0 {
		ref := todo[0]
		todo = todo[1:]
		for _, e := range next[ref] {
			if affected[e.From] {
				continue
			}
			affected[e.From] = true
			r.Dependents = append(r.Dependents, e)
			todo = append(todo, e.From)
		}
	}
	slices.SortFunc(r.Dependents, func(a, b Edge) int { return cmp.Compare(a.From, b.From) })
	for _, duty := range s.Coverage(now) {
		if duty.Status != "covered" {
			continue
		}
		after := s.cover(duty.Duty, now, removed)
		if after.Status != "covered" {
			r.Gaps = append(r.Gaps, after)
		}
	}
	return r, nil
}

// ConfirmCycles checks a second independent read of every participant of a
// cross-crew cycle. The first round finishes before the second starts. A wait
// removed or changed between reads never yields a confirmed cycle.
func (s Scope) ConfirmCycles(g *Graph, again Scope) {
	var confirmed [][]string
	for _, path := range g.Cycles {
		place, _ := split(path[0])
		multiple := slices.ContainsFunc(path, func(ref string) bool { p, _ := split(ref); return p != place })
		stable := true
		if multiple {
			for _, ref := range path {
				before, ok := s.lookup(ref)
				after, read := again.lookup(ref)
				if !ok || !read || before.Revision != after.Revision || before.Wait != after.Wait || !slices.Equal(before.Parents, after.Parents) {
					g.Problems = append(g.Problems, ref+": wait changed or could not be confirmed on second read")
					stable = false
					break
				}
			}
		}
		if stable {
			confirmed = append(confirmed, path)
		}
	}
	g.Cycles = confirmed
}
