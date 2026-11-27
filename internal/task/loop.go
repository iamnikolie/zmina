package task

import "time"

// The gate's outcomes: the merge built and make verify passed, make verify failed, or the merge did not build.
const (
	GateGreen    = "green"
	GateRed      = "red"
	GateConflict = "conflict"
)

// Loop is what the crew's merge loop (the crew file's loop:) did with the task: the head it gated, how the gate went, and,
// once merged, the merge on local main. Nil: the loop never took it.
type Loop struct {
	// Head is the commit of the task's worktree the loop took, the one its review accepted.
	Head string `json:"head"`
	// Gate is green, red or conflict; GateAt when it ended; Why what failed, the end of what make verify printed or the files
	// that conflict.
	Gate   string    `json:"gate"`
	GateAt time.Time `json:"gate_at"`
	Why    string    `json:"why,omitempty"`
	// Fails is how many gates of this task failed in a row; a green one sets it back to 0. The second sends no task back:
	// the owner is asked (Ask).
	Fails int    `json:"fails,omitempty"`
	Ask   string `json:"ask,omitempty"`

	// Merge is the merge commit local main moved to, at Merged.
	Merge  string    `json:"merge,omitempty"`
	Merged time.Time `json:"merged,omitzero"`
}

// Took reports whether the loop has dealt with the task at head: gated it there, whatever came of it. Such a head is not
// taken again; a new commit is.
func (l *Loop) Took(head string) bool { return l != nil && l.Head == head }
