package learn

import (
	"fmt"
	"math"
)

// The verdicts on a shipped candidate, counted by the counter with no model.
const (
	// Waiting is a window not over yet.
	Waiting = ""
	// Helped is a count after the change so low the old rate would give it at most 5% of the time.
	Helped = "helped"
	// NotHelped is a count at the old rate or above.
	NotHelped = "did not help"
	// Unclear is between the two.
	Unclear = "unclear"
	// Returned is a signal that helped and rose again since.
	Returned = "returned"
)

// HelpedP is the chance under the old rate below which a fall is taken as the change's doing.
const HelpedP = 0.05

// Window is how many weeks a verdict waits for at base m: two, or as many as the old rate needs to give eight events,
// eight at most.
func Window(m float64) int {
	m = math.Max(m, BaseFloor)

	return min(8, max(2, int(math.Ceil(8/m))))
}

// Verdict judges a change shipped on the day from (the first day it ran) against base m, the signal's mean week before
// it rose (not the week of the rise: a fall back to the mean is no help), over the rows up to last. It says the verdict,
// the count k in the window and the window in weeks; Waiting until the window has passed.
func Verdict(rows []Row, signal string, m float64, from, last string) (verdict string, k, weeks int) {
	weeks = Window(m)
	end := AddDays(from, 7*weeks-1)

	if end > last {
		return Waiting, 0, weeks
	}

	for _, r := range rows {
		if r.Day >= from && r.Day <= end {
			k += r.Total(signal)
		}
	}

	lambda := math.Max(m, BaseFloor) * float64(weeks)

	switch {
	case poissonCDF(k, lambda) <= HelpedP:
		return Helped, k, weeks
	case float64(k) >= lambda:
		return NotHelped, k, weeks
	}

	return Unclear, k, weeks
}

// VerdictLine says a verdict for the report.
func VerdictLine(id, signal, verdict string, k, weeks int, m float64) string {
	expect := math.Max(m, BaseFloor) * float64(weeks)

	return fmt.Sprintf("%s (%s): %s — %d in %d weeks after it shipped, the old rate would give %.1f", id, signal, verdict, k,
		weeks, expect)
}

// poissonCDF is P(X ≤ k) for X Poisson with mean lambda.
func poissonCDF(k int, lambda float64) float64 {
	sum, term := 0.0, math.Exp(-lambda)

	for i := 0; i <= k; i++ {
		if i > 0 {
			term *= lambda / float64(i)
		}

		sum += term
	}

	return sum
}
