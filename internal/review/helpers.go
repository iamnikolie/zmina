package review

import (
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
)

// The helpers in this file are copies of small helpers that cmd keeps because other commands use them too: plural, short12,
// quoteCommandArg, loopRunsHere and sameRepo.

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}

	return many
}

func short12(sum string) string {
	if len(sum) > 12 {
		return sum[:12]
	}

	return sum
}

func quoteCommandArg(v string) string { return "'" + strings.ReplaceAll(v, "'", "'\"'\"'") + "'" }

// loopRunsHere reports whether this machine runs the crew's loop: wherever the crew runs, when it has one.
func loopRunsHere(c *crew.Crew) bool { return c.Loop.On() }

// sameRepo compares two repositories as the crew file names them: the same path once resolved.
func sameRepo(c *crew.Crew) func(a, b string) bool {
	return func(x, y string) bool { return crew.ResolvePath(c.Dir, x) == crew.ResolvePath(c.Dir, y) }
}
