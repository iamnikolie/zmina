package rule

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// PriorityVersion is the version of the priority rule.
const PriorityVersion = 1

// PriorityWaitMax is the longest a crew lets the starts of others go first in a row: past it, it starts as without the rule, so a
// crew that holds a start and never takes it (its ticker stood still, its start keeps failing) cannot hold another back for long.
const PriorityWaitMax = 10 * time.Minute

// PriorityCrew is one crew of this machine that wants the next seat start while memory is short: its name, the owner's rank:
// in its file (0: none), and its oldest waiting task with when that task began to wait (its creation or last state change; ""
// and zero: none).
type PriorityCrew struct {
	Crew  string
	Rank  int
	Task  string
	Since time.Time
}

// PriorityFacts is what the priority rule is given: this crew (Self), every other crew of this machine holding a seat start
// (Others), the crews whose files could not be read (Unread, each "name: why"), and how long this crew has already let the others
// go first in a row (Waited; 0: it has not). Now is when the waits are measured, for the facts' words.
type PriorityFacts struct {
	Self   PriorityCrew
	Others []PriorityCrew
	Unread []string
	Waited time.Duration
	Now    time.Time
}

// ComparePriority is the owner's order of his crews for the next seat start while memory is short: a crew with a rank before one
// without; the lower rank first; on a tie, and among crews without a rank, the older waiting task first (a crew with none waiting
// after one with); then the name, so that two crews reading the same files order them the same way.
func ComparePriority(a, b PriorityCrew) int {
	return cmp.Or(
		cmp.Compare(unranked(a), unranked(b)),
		cmp.Compare(a.Rank, b.Rank),
		compareSince(a.Since, b.Since),
		cmp.Compare(a.Crew, b.Crew),
	)
}

func unranked(c PriorityCrew) int {
	if c.Rank > 0 {
		return 0
	}

	return 1
}

// compareSince puts the earlier wait first and no wait last.
func compareSince(a, b time.Time) int {
	switch {
	case a.IsZero() && b.IsZero():
		return 0
	case a.IsZero():
		return 1
	case b.IsZero():
		return -1
	}

	return a.Compare(b)
}

// PriorityFirst is the crew of f that goes first: Self, or the other that sorts before every crew.
func PriorityFirst(f PriorityFacts) PriorityCrew {
	return slices.MinFunc(append([]PriorityCrew{f.Self}, f.Others...), ComparePriority)
}

// Priority decides whether this crew lets another crew's held seat start go first. Yes, the rule takes it in the owner's place
// and the crew waits, only when every fact holds: every crew of this machine holding a start was read; a rank: is written in
// this crew or one holding a start (with no rank anywhere, starts go as without the rule); another crew holding a start sorts
// before this one (ComparePriority); and this crew has let others go first for less than PriorityWaitMax in a row. Owner is
// what happens without the rule: the crew starts when memory lets it.
func Priority(f PriorityFacts) Verdict {
	read := Fact{Name: "crews read", Want: "every crew of this machine holding a start read", Got: "every one"}
	if len(f.Unread) > 0 {
		read.Got = "not read: " + strings.Join(f.Unread, "; ")
	} else {
		read.Held = true
	}

	ranked := Fact{Name: "ranked", Want: "a rank: in " + orNone(f.Self.Crew) + " or a crew holding a start", Got: "none"}

	var with []string

	for _, c := range append([]PriorityCrew{f.Self}, f.Others...) {
		if c.Rank > 0 {
			with = append(with, c.Crew+" "+strconv.Itoa(c.Rank))
		}
	}

	if len(with) > 0 {
		ranked.Got, ranked.Held = "rank "+strings.Join(with, ", "), true
	}

	ahead := Fact{Name: "ahead", Want: "a crew holding a start that goes before " + orNone(f.Self.Crew)}

	switch first := PriorityFirst(f); {
	case len(f.Others) == 0:
		ahead.Got = "no other crew holds a start"
	case first.Crew == f.Self.Crew:
		ahead.Got = fmt.Sprintf("none: %s goes first of %d (%s)", priorityWords(f.Self, f.Now), len(f.Others)+1,
			priorityWords(slices.MinFunc(f.Others, ComparePriority), f.Now)+" next")
	default:
		ahead.Got = fmt.Sprintf("%s before %s", priorityWords(first, f.Now), priorityWords(f.Self, f.Now))
		ahead.Held = true
	}

	wait := Fact{Name: "wait", Want: "let others go first under " + dur(PriorityWaitMax) + " in a row", Got: dur(f.Waited)}
	wait.Held = f.Waited < PriorityWaitMax

	return verdict(KindPriority, PriorityVersion, []Fact{read, ranked, ahead, wait})
}

// priorityWords is a crew as the facts say it: its name, its rank and its oldest waiting task with how long it has waited.
func priorityWords(c PriorityCrew, now time.Time) string {
	rank := "none"
	if c.Rank > 0 {
		rank = strconv.Itoa(c.Rank)
	}

	s := c.Crew + " (rank " + rank

	if c.Task == "" || c.Since.IsZero() {
		return s + ", no task waiting)"
	}

	return fmt.Sprintf("%s, %s waiting %s)", s, c.Task, dur(max(0, now.Sub(c.Since)).Truncate(time.Minute)))
}
