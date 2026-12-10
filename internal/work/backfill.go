package work

import (
	"regexp"
	"sort"

	"github.com/iamnikolie/zmina/internal/task"
)

// BackfillGroup is one work backfill files: its tasks, the first of them the one it is named after.
type BackfillGroup struct {
	Tasks []task.Task
	// Named are the other groups' first tasks this one's asked text names: maybe one work with them.
	Named []string
}

var backfillIDRe = regexp.MustCompile(`\bT-\d+\b`)

// BackfillGroups groups the tasks of no work among all: open ones (and the closed ones bound to them) unless every is
// set, then every one.
func BackfillGroups(all []task.Task, every bool) []BackfillGroup {
	byID := map[string]task.Task{}
	for _, t := range all {
		byID[t.ID] = t
	}

	// root is the task a review, a verify or an after-merge task is of, followed to the first.
	var root func(t task.Task, depth int) string
	root = func(t task.Task, depth int) string {
		of := ""

		switch {
		case t.Review != nil:
			of = t.Review.Of
		case t.Verify != nil:
			of = t.Verify.Task
		case t.AfterMergeOf != "":
			of = t.AfterMergeOf
		}

		if p, ok := byID[of]; ok && depth < 20 {
			return root(p, depth+1)
		}

		return t.ID
	}

	groups := map[string]*BackfillGroup{}

	var order []string

	for _, t := range all {
		r := root(t, 0)
		g, ok := groups[r]

		if !ok {
			g = &BackfillGroup{}
			groups[r] = g
			order = append(order, r)
		}

		g.Tasks = append(g.Tasks, t)
	}

	var out []BackfillGroup

	for _, r := range order {
		g := groups[r]

		// The task it is named after first, the rest as they were made.
		sort.SliceStable(g.Tasks, func(i, j int) bool {
			if ri, rj := g.Tasks[i].ID == r, g.Tasks[j].ID == r; ri != rj {
				return ri
			}

			return g.Tasks[i].Created.Before(g.Tasks[j].Created)
		})

		open, free := false, true
		for _, t := range g.Tasks {
			open = open || t.State.Active() || t.State == task.Parked
			free = free && len(t.Works) == 0
		}

		if !free || !open && !every {
			continue
		}

		for _, id := range backfillIDRe.FindAllString(g.Tasks[0].Asked, -1) {
			if o, ok := groups[id]; ok && id != r && len(o.Tasks) > 0 {
				g.Named = append(g.Named, id)
			}
		}

		out = append(out, *g)
	}

	return out
}
