// Package todoanswer is the owner's answer to an item on his todo, taken or recorded by a role: an ask closed (yes, done, answer, park,
// ignore), a waiting task answered or set aside, a parked item brought back, dropped or parked again; the dispatcher's note of it, the
// role that asked told, and what the rules make of it (a shadow rule's verdict compared, an item a rule took demoted). A lead's answer to
// its worker's question is here too, on this node or on another. It works through the shift the caller holds the state lock on; it knows
// no command and prints nothing. It is not internal/todoflow, which internal/rulework imports: this package imports both.
package todoanswer
