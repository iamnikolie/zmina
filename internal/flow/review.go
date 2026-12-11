package flow

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/txt"
)

// RepeatReview identifies a second or later review of one task. Cause is how the task
// was sent back before this round. A reviewer accepting a change can still be followed
// by another review after a failed integration.
type RepeatReview struct {
	Task   string `json:"task"`
	Review string `json:"review"`
	Round  int    `json:"round"`
	Cause  string `json:"cause"`
}

const (
	rejected = "reject"
	redGate  = "red_gate"
	conflict = "conflict"
	other    = "other"
)

// The review event always names the review task and its subject before any free text.
// Skip other kinds of review event, including "no review" and reviews of whole branches.
var reviewRound = regexp.MustCompile(`^round ([1-9][0-9]*) of [1-9][0-9]*: (T-[0-9]+) of (T-[0-9]+)( |$)`)

// repeatReviews follows the subject across rounds, including send-backs before the
// requested window. Only a logged reopen explains a round. A gate can also be held
// for the owner without reopening anything, and a reject can be set aside by verify.
func repeatReviews(evs []events.Event, from, to time.Time, loc *time.Location) map[string][]RepeatReview {
	byDay := map[string][]RepeatReview{}
	pending := map[string]string{}
	seen := map[string]bool{}
	const awaitingGate = "awaiting_gate"

	for _, e := range evs {
		if e.Task == "" || !e.TS.Before(to) {
			continue
		}

		switch e.Event {
		case "task-reopened":
			// A new reopen supersedes an earlier send-back. Its specific event follows it.
			delete(pending, e.Task)
		case "review-reopened":
			pending[e.Task] = rejected
		case "loop-reopened":
			pending[e.Task] = awaitingGate
		case eventGate:
			if pending[e.Task] == awaitingGate {
				gate, _, _ := strings.Cut(e.Detail, ":")
				switch gate {
				case "red":
					pending[e.Task] = redGate
				case "conflict":
					pending[e.Task] = conflict
				}
			}
		case "review":
			m := reviewRound.FindStringSubmatch(e.Detail)
			if m == nil || e.Task != m[2] || seen[e.Task] {
				continue
			}

			seen[e.Task] = true
			task := m[3]
			cause := pending[task]
			delete(pending, task)

			round, err := strconv.Atoi(m[1])
			if err != nil || round < 2 || e.TS.Before(from) {
				continue
			}
			if cause == "" || cause == awaitingGate {
				cause = other
			}

			date := e.TS.In(loc).Format(time.DateOnly)
			byDay[date] = append(byDay[date], RepeatReview{Task: task, Review: e.Task, Round: round, Cause: cause})
		}
	}

	return byDay
}

func (d Day) reviewWords() string {
	counts := map[string]int{}
	for _, r := range d.RepeatReviews {
		counts[r.Cause]++
	}

	var parts []string
	for _, cause := range []struct{ key, one, many string }{
		{rejected, "reject", "rejects"},
		{redGate, "red gate", "red gates"},
		{conflict, "conflict", "conflicts"},
		{other, "other", "other"},
	} {
		if n := counts[cause.key]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, txt.Plural(n, cause.one, cause.many)))
		}
	}

	n := len(d.RepeatReviews)

	return fmt.Sprintf("%d repeat %s (%s)", n, txt.Plural(n, "review", "reviews"), strings.Join(parts, ", "))
}
