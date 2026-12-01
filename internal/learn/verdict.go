package learn

import (
	"fmt"
	"math"
	"slices"
	"strings"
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
// the count k in the window and the window in weeks; Waiting until the window has passed. crews are the crews the base
// was counted over: every one of them must have a row for every day of the window, as a day not counted is not a day
// with none; with crews not given, those the window's rows name. A window with a day missing is Unclear, never Helped.
func Verdict(rows []Row, signal string, m float64, from, last string, crews ...string) (verdict string, k, weeks int) {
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
	case float64(k) >= lambda:
		return NotHelped, k, weeks
	case Missing(rows, from, end, crews...) > 0:
		return Unclear, k, weeks
	case poissonCDF(k, lambda) <= HelpedP:
		return Helped, k, weeks
	}

	return Unclear, k, weeks
}

// Missing is how many crew-days from first to last have no row: of crews, or with none given, of the crews the rows of
// those days name (none at all is every day missing).
func Missing(rows []Row, first, last string, crews ...string) int {
	have := map[string]bool{}
	named := crews == nil

	for _, r := range rows {
		if r.Day < first || r.Day > last {
			continue
		}

		key := r.Node + "/" + r.Crew
		have[key+" "+r.Day] = true

		if named && !slices.Contains(crews, key) {
			crews = append(crews, key)
		}
	}

	days := Days(first, last)
	if len(crews) == 0 {
		return len(days)
	}

	n := 0

	for _, c := range crews {
		if !strings.Contains(c, "/") {
			c = "/" + c
		}

		for _, d := range days {
			if !have[c+" "+d] {
				n++
			}
		}
	}

	return n
}

// VerdictLine says a verdict for the report.
func VerdictLine(id, signal, verdict string, k, weeks int, m float64) string {
	expect := math.Max(m, BaseFloor) * float64(weeks)

	return fmt.Sprintf("%s (%s): %s — %d in %d weeks after it shipped, the old rate would give %.1f", id, signal, verdict, k,
		weeks, expect)
}

// poissonCDF is P(X ≤ k) for X Poisson with mean lambda, summed in logs: exp(-lambda) alone is zero for a large mean.
func poissonCDF(k int, lambda float64) float64 {
	if k < 0 {
		return 0
	}

	if lambda <= 0 {
		return 1
	}

	logLambda := math.Log(lambda)
	terms := make([]float64, k+1)
	top := math.Inf(-1)

	for i := range terms {
		logFact, _ := math.Lgamma(float64(i) + 1)
		terms[i] = -lambda + float64(i)*logLambda - logFact
		top = math.Max(top, terms[i])
	}

	sum := 0.0
	for _, t := range terms {
		sum += math.Exp(t - top)
	}

	return math.Min(1, math.Exp(top+math.Log(sum)))
}
