// Package todolist is the owner's todo as a list: what waits on him (the asks addressed to him, the tasks waiting on him, the parked items
// an alarm brought back, and last the decided items he reads), in the order it is shown, as the items the command, its JSON, the page and
// the plugins read. It reads the stores, and says which files it could not read; it knows no command and prints nothing. It imports
// internal/rulework, which hides the decided items a shadow rule keeps off the list, and so is not part of internal/todoflow.
package todolist
