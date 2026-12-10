// Package todoflow is what happens to an ask on the owner's todo once it is made: the beat's passes over the open asks (the decided
// items that outlived the list, the checks whose parked items are closed, a lessons run's old questions, the looks that lapse
// unanswered, the decisions past their --until) and what each of them owes (the waiting task settled, the dispatcher's note, the
// role that asked told), who an answer is recorded as coming from, the lead's side of a worker's question (told of it, and the ask
// budget a role's questions are counted against), and the pieces of a crew push asked of the owner. It reads and writes the stores
// through the shift the caller holds the state lock on; it knows no command and prints nothing. It is not internal/asks, which
// internal/shift imports.
package todoflow
