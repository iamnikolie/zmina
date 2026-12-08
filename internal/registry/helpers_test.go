package registry

import "time"

// Fills reads what the tools of a session and of its subagents put into their context from since until until (zero:
// up to now), by tool kind (ToolKind).
func Fills(t Transcript, since, until time.Time) (map[string]Fill, error) {
	return FillsOnce(t, since, until, map[string]bool{})
}

// Messages reads the replies since a time of a session and of its subagents, each reply once. A subagent's reply
// carries the trigger of the parent's turn it ran in.
func Messages(t Transcript, since time.Time) ([]Message, error) {
	return MessagesOnce(t, since, map[string]bool{})
}
