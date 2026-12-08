// Package learn is zmina's count of its own shifts: the hard signals the crews' event logs show, a day at a time
// and per role, kept a few months so a rise is seen against the signal's own past. It reads events and nothing
// else: no model, no network, no transcript. No crew file, no state, no clock: the caller gives the events, the time
// zone and the day.
package learn

import (
	"strconv"
	"strings"

	"github.com/iamnikolie/zmina/internal/events"
)

// Signal is one thing that goes wrong in a shift, as the event log shows it.
type Signal struct {
	// Name is how the counts and the reports call it.
	Name string
	// About says it in a few words, for the table.
	About string
	// Hard is a signal with no base: one is already too many (a panic, a state not saved).
	Hard bool
	// Per names the denominator it is judged against when that moves a lot (DenTasks, DenReviews); "" for none.
	Per string
	// match says whether an event is one of it.
	match func(e events.Event) bool
}

// The denominators: how much work the shifts did, so a signal that rose only because the work did is not a rise.
const (
	// DenTasks is tasks closed as done.
	DenTasks = "tasks-done"
	// DenReviews is review verdicts given.
	DenReviews = "reviews"
)

// Dens are the denominators in the order the table shows them.
var Dens = []string{DenTasks, DenReviews}

// Signals are the ones counted, in the order the table shows them. One added later counts from the day its events
// are first written; until three weeks of it are counted it is judged as a young series.
var Signals = []Signal{
	{Name: "panic", About: "a command or the ticker panicked", Hard: true, match: is("panic")},
	{Name: "state-unsaved", About: "state.json not saved", Hard: true, match: is("state-unsaved")},
	{Name: "review-reject-again", About: "a review rejected in round 2 or later", Per: DenReviews, match: rejectAgain},
	{Name: "task-reopened", About: "a task done made active again", Per: DenTasks, match: reopenedAfterDone},
	{Name: "after-merge-failed", About: "the check after a merge failed", Per: DenTasks, match: is("after-merge-failed")},
	{Name: "stuck", About: "a role busy too long", match: is("stuck")},
	{Name: "renoted", About: "a line said again, not acked", match: is("renoted")},
	{Name: "crossed", About: "a line crossed a newer one", match: is("crossed")},
	{Name: "requeued", About: "a line given back after it was taken", match: is("requeued")},
	{Name: "asked", About: "a question put to the owner", match: askedNew},
	{Name: "lapsed", About: "a question to the owner lapsed", match: is("lapsed")},
	{Name: "ask-over-budget", About: "a question to the owner refused past its role's ask_budget", match: is("ask-over-budget")},
	{Name: "watch-paused", About: "a scout paused", match: is("watch-paused")},
	{Name: "loop-gate", About: "a gate of the merge loop failed", match: is("loop-gate")},
}

// SignalNamed is the signal of that name, if there is one.
func SignalNamed(name string) (Signal, bool) {
	for _, s := range Signals {
		if s.Name == name {
			return s, true
		}
	}

	return Signal{}, false
}

// Classify says which signal an event is, if any, and which denominator it adds to, if any.
func Classify(e events.Event) (signal, den string) {
	for _, s := range Signals {
		if s.match(e) {
			signal = s.Name

			break
		}
	}

	switch {
	case e.Event == "task" && (e.Detail == "done" || strings.HasPrefix(e.Detail, "done,")):
		den = DenTasks
	case e.Event == "review-verdict":
		den = DenReviews
	}

	return signal, den
}

func is(name string) func(events.Event) bool {
	return func(e events.Event) bool { return e.Event == name }
}

// rejectAgain is a review verdict "reject, round N: …" with N of 2 or more: the first round's reject is the review
// doing its work, a second means the fix did not hold.
func rejectAgain(e events.Event) bool {
	if e.Event != "review-verdict" {
		return false
	}

	rest, ok := strings.CutPrefix(e.Detail, "reject, round ")
	if !ok {
		return false
	}

	digits, _, _ := strings.Cut(rest, ":")
	n, err := strconv.Atoi(strings.TrimSpace(digits))

	return err == nil && n >= 2
}

// reopenedAfterDone is a task made active again from done ("done -> active"); one taken back from dropped is a
// change of mind, not rework.
func reopenedAfterDone(e events.Event) bool {
	return e.Event == "task-reopened" && strings.HasPrefix(e.Detail, "done ")
}

// askedNew is a question put to the owner, not one edited ("A-3 edited: …").
func askedNew(e events.Event) bool {
	if e.Event != "asked" {
		return false
	}

	_, rest, _ := strings.Cut(e.Detail, " ")

	return !strings.HasPrefix(rest, "edited:")
}
