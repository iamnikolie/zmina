package ledger

import "strings"

// Setter is who set a task's criteria, its check or its check after merge, as task show names it: the owner, the dispatcher,
// the task's own role (its author, whose work the check judges), zmina itself, the crew file (a scout's criteria), another
// role, a source (a plugin that brings work in from outside the crew), or nobody known (a task written before zmina kept it).
type Setter string

// The setters a task's checks are told apart by.
const (
	SetByOwner      Setter = "owner"
	SetByDispatcher Setter = "dispatcher"
	SetByAuthor     Setter = "author"
	SetByZmina      Setter = "zmina"
	SetByCrewFile   Setter = "crew file"
	SetBySource     Setter = "source"
	SetByRole       Setter = "another role"
	SetByUnknown    Setter = "not kept"
)

// zminaActors are the names zmina's own runs act under (Change.By, a task's By): the ticker, a schedule, a review it makes, a
// move it takes.
var zminaActors = map[string]bool{"zmina": true, "ticker": true, "schedule": true, "zmina move": true}

// sourceBy starts the name a source's tasks are filed under. No role has it: a role's name holds no space.
const sourceBy = "source "

// acceptBy starts the name the criteria of a source's task are set under: the crew file's accept wrote them, not the source.
const acceptBy = "accept "

// SourceBy is who files the tasks of the source plugin of that name (Task.By): never the owner, whose word they are not.
func SourceBy(plugin string) string { return sourceBy + plugin }

// SetterOf is who by is to a task that role does, in a crew whose dispatcher is dispatcher. The task's own role comes first:
// the dispatcher setting the check of a task it does itself is its author, not a judge from outside. A copy of the role
// (dev#2 for dev, dev for dev#2) is the author too: the same seat, judging the same seat's work.
func SetterOf(by, role, dispatcher string) Setter {
	switch {
	case by == "":
		return SetByUnknown
	case by == Hand || by == "owner" || by == "ui":
		return SetByOwner
	case role != "" && seatOf(by) == seatOf(role):
		return SetByAuthor
	case by == dispatcher:
		return SetByDispatcher
	case zminaActors[by]:
		return SetByZmina
	case strings.HasPrefix(by, "scout "), strings.HasPrefix(by, acceptBy):
		return SetByCrewFile
	case strings.HasPrefix(by, sourceBy):
		return SetBySource
	default:
		return SetByRole
	}
}

// SelfSet says whether by, setting something on a task role does, is that role itself: the author writing its own exam.
func SelfSet(by, role, dispatcher string) bool {
	return SetterOf(by, role, dispatcher) == SetByAuthor
}

// SetterWords is who set something, in task show's words: `the owner`, `the dispatcher (lead)`, `the author (dev#2): self-set`,
// `another role (qa)`, `zmina`, `the crew file (scout errs)`, `nobody known (not kept)`.
func SetterWords(by, role, dispatcher string) string {
	switch SetterOf(by, role, dispatcher) {
	case SetByOwner:
		return "the owner"
	case SetByAuthor:
		return "the author (" + by + "): self-set"
	case SetByDispatcher:
		return "the dispatcher (" + by + ")"
	case SetByRole:
		return "another role (" + by + ")"
	case SetByCrewFile:
		return "the crew file (" + by + ")"
	case SetBySource:
		return "a " + by + ", from outside the crew"
	case SetByZmina:
		if by != "zmina" {
			return "zmina (" + by + ")"
		}

		return "zmina"
	default:
		return "nobody known (not kept)"
	}
}

// seatOf is the role a copy belongs to: dev for dev#2.
func seatOf(name string) string {
	b, _, _ := strings.Cut(name, "#")

	return b
}
