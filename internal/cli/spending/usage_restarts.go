package spending

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/iamnikolie/zmina/internal/usage"
)

// printRestarts says how often roles were restarted fresh, by role, and what for.
func printRestarts(out io.Writer, rs []usage.Restart, manyCrews bool) {
	if len(rs) == 0 {
		return
	}

	type count struct {
		all, context, idle, done int
		// outcomes counts the restarts a record says how they ended; unrecorded those with none.
		outcomes   map[string]int
		unrecorded int
	}

	by := map[string]*count{}

	var keys []string

	for _, r := range rs {
		key := r.Role
		if manyCrews {
			key = crewLabel(r.Node, r.Crew) + " " + r.Role
		}

		c := by[key]
		if c == nil {
			c = &count{}
			by[key] = c
			keys = append(keys, key)
		}

		c.all++

		if r.Outcome != "" {
			if c.outcomes == nil {
				c.outcomes = map[string]int{}
			}

			c.outcomes[r.Outcome]++
		} else {
			c.unrecorded++
		}

		switch {
		case strings.HasPrefix(r.Why, "context"):
			c.context++
		case strings.HasPrefix(r.Why, "idle"):
			c.idle++
		case strings.HasPrefix(r.Why, "task done"):
			c.done++
		}
	}

	slices.SortFunc(keys, func(a, b string) int {
		if d := by[b].all - by[a].all; d != 0 {
			return d
		}

		return strings.Compare(a, b)
	})

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		c := by[k]
		what := fmt.Sprintf("context %d, idle %d", c.context, c.idle)
		if c.done > 0 {
			what += fmt.Sprintf(", task done %d", c.done)
		}

		// How they ended, where the rotation records say: said only when some do, and then also how many they do not.
		if len(c.outcomes) > 0 {
			var ended []string

			for _, o := range []string{"rebuilt", "resumed", "lost", "open"} {
				if n := c.outcomes[o]; n > 0 {
					ended = append(ended, fmt.Sprintf("%s %d", o, n))
				}
			}

			if c.unrecorded > 0 {
				ended = append(ended, fmt.Sprintf("no record %d", c.unrecorded))
			}

			what += "; " + strings.Join(ended, ", ")
		}

		parts = append(parts, fmt.Sprintf("%s %d (%s)", k, c.all, what))
	}

	fmt.Fprintf(out, "\nRestarted fresh %s: %s.\n", times(len(rs)), strings.Join(parts, ", "))
}

func times(n int) string {
	switch n {
	case 1:
		return "once"
	case 2:
		return "twice"
	}

	return strconv.Itoa(n) + " times"
}
