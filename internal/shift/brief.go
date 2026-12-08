package shift

import (
	"fmt"
	"os"

	"github.com/iamnikolie/zmina/internal/task"
)

// BriefCap is the size a task's working brief is kept under, in characters: what a fresh session reads besides its note.
const BriefCap = 20000

// BriefPath is where the role that holds a task writes its working brief (crew.Layout.Brief).
func (s *Shift) BriefPath(id string) string { return s.Crew.Layout().Brief(id) }

// briefAsk is what a restart's request for its note asks of a task besides the checkpoint, when the crew keeps briefs (task_brief):
// write the task's working brief, or bring the one there up to date, before the checkpoint, which stays the turn's last write.
func (s *Shift) briefAsk(t task.Task) string {
	if !s.Crew.TaskBriefOn() {
		return ""
	}

	path := s.BriefPath(t.ID)

	verb := "Write the task's working brief to %q (make its directory)"
	if _, err := os.Stat(path); err == nil {
		verb = "Update the task's working brief at %q to what holds now"
	}

	return fmt.Sprintf(verb, path) + fmt.Sprintf(", before the checkpoint, in at most %d characters: the rules this task needs; "+
		"what is left of the design or the issue, as short excerpts with file:line pointers; the decisions taken; the commands; "+
		"the traps. Volatile state (a commit, a status, a deploy) only as a pointer and the command that shows it. Your fresh self "+
		"reads only the checkpoint and this brief, never the big documents whole.\n", BriefCap)
}

// briefRule is the part of a packet's instructions that names the task's working brief, first, when the task recorded one and
// the file is there: read it with the latest note instead of the big documents. One over BriefCap is said to be cut.
func (s *Shift) briefRule(t task.Task) (path, rule string) {
	if !s.Crew.TaskBriefOn() || t.Brief == "" {
		return "", ""
	}

	info, err := os.Stat(t.Brief)
	if err != nil || info.IsDir() {
		return "", ""
	}

	rule = fmt.Sprintf("Working brief: read %q first, with the latest note; read them instead of the design documents, the issue "+
		"or earlier notes whole, and open those only at the file:line the brief points to.\n", t.Brief)
	if n, over := briefOver(t.Brief); over {
		rule += fmt.Sprintf("The brief is %d characters, over its cap of %d: cut it when you next save a checkpoint.\n", n, BriefCap)
	}

	return t.Brief, rule
}

// briefReady reports whether a restart may go on from a note it finds already saved as far as the task's working brief goes: the crew
// keeps none (task_brief: off), or the task recorded one and its file is there. Else the restart asks for its note, and the brief.
func (s *Shift) briefReady(t task.Task) bool {
	if !s.Crew.TaskBriefOn() {
		return true
	}

	if t.Brief == "" {
		return false
	}

	info, err := os.Stat(t.Brief)

	return err == nil && !info.IsDir()
}

// RecordBrief records on the task the working brief its role wrote (BriefPath) when the file is there, and says so when it is over
// BriefCap. changed: the task's Brief is new.
func (s *Shift) RecordBrief(t *task.Task) (changed bool, warning string) {
	if !s.Crew.TaskBriefOn() {
		return false, ""
	}

	path := s.BriefPath(t.ID)

	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false, ""
	}

	if n, over := briefOver(path); over {
		warning = fmt.Sprintf("%s brief %s is %d characters, over its cap of %d: cut it to what a fresh session needs",
			t.ID, path, n, BriefCap)
	}

	if t.Brief == path {
		return false, warning
	}

	t.Brief = path

	return true, warning
}

// briefOver is the size of a brief in characters and whether it is over BriefCap; a file it cannot read is not.
func briefOver(path string) (int, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}

	n := len([]rune(string(raw)))

	return n, n > BriefCap
}
