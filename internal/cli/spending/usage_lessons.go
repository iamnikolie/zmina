package spending

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/usage"
)

// printLessons says what the lessons triage, and zmina learn's weekly passes, cost in the window, by crew.
func printLessons(out io.Writer, runs []usage.Lesson) {
	var learnRuns, passRuns []usage.Lesson

	runs = slices.DeleteFunc(slices.Clone(runs), func(r usage.Lesson) bool {
		switch r.Kind {
		case "learn":
			learnRuns = append(learnRuns, r)
		case "pass":
			passRuns = append(passRuns, r)
		}

		return r.Kind != ""
	})

	printRuns(out, "Lessons triage", runs)
	printRuns(out, "zmina learn", learnRuns)
	printRuns(out, "Dispatcher pass", passRuns)
}

// printRuns is one line of what a kind of run cost, by crew.
func printRuns(out io.Writer, what string, runs []usage.Lesson) {
	if len(runs) == 0 {
		return
	}

	by := map[string]float64{}
	n := map[string]int{}

	var (
		keys  []string
		total float64
	)

	for _, r := range runs {
		k := crewLabel(r.Node, r.Crew)
		if _, ok := by[k]; !ok {
			keys = append(keys, k)
		}

		by[k] += r.Cost
		n[k]++
		total += r.Cost
	}

	slices.Sort(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s $%.2f (%s)", k, by[k], times(n[k])))
	}

	fmt.Fprintf(out, "\n%s $%.2f: %s.\n", what, total, strings.Join(parts, ", "))
}
