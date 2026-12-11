package shift

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iamnikolie/zmina/internal/execution"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/task"
)

// ExecutionReview is read-only. Check guarded inputs before a later take or
// a reopen, and expose any drift on a role's fresh start as well.
func (s *Shift) ExecutionReview(t task.Task) (execution.State, error) {
	st, err := execution.Load(s.Crew.StateDir(), t)
	if err != nil {
		return st, err
	}
	if st.Seq > 0 {
		if err := s.ExecutionHolder(t); err != nil {
			return st, err
		}
	}
	in := execution.Inputs{Crew: s.Crew, Task: s.Tasks.Get}
	return st, in.Check(t, st)
}

func (s *Shift) ExecutionHint(t task.Task) string {
	st, err := s.ExecutionReview(t)
	if err != nil {
		return fmt.Sprintf("hold %s, review its execution before continuing: %v", t.ID, err)
	}
	if st.Seq == 0 {
		return ""
	}
	return fmt.Sprintf("%s has %d execution events. Read zmina execution resume %s --json before the next step. Reuse recorded operation IDs.", t.ID, st.Seq, t.ID)
}

// Boot only names task IDs and commands. Do not copy saved observations or
// command output into a process argument or use them as instructions.
func (s *Shift) executionBoot(role string) string {
	if s.Tasks == nil || s.Crew == nil {
		return ""
	}
	if _, err := os.Stat(filepath.Join(s.Crew.StateDir(), "executions")); os.IsNotExist(err) {
		return ""
	}
	var hints []string
	for _, t := range s.Tasks.Active() {
		if t.Role != role {
			continue
		}
		if hint := s.ExecutionHint(t); hint != "" {
			if len(hints) == 6 {
				hints = append(hints, "Check execution status on all other active tasks with task show.")
				break
			}
			hints = append(hints, hint)
		}
	}
	return strings.Join(hints, "\n")
}

// A seat move builds a new local task on a different node. Its bundle
// cannot name local pins or move the provider lock with it.
func (s *Shift) CheckMoveExecution(t task.Task) error {
	st, err := execution.Load(s.Crew.StateDir(), t)
	if err != nil {
		return err
	}
	if st.Seq != 0 {
		return fmt.Errorf("%s has a local execution journal, finish or park it here before moving the role", t.ID)
	}
	return nil
}

// ExecutionClaim is called under the crew lock only during a take or
// a write on a parked source. A partial task scan cannot prove uniqueness.
func (s *Shift) ExecutionClaim(item string) (task.Task, error) {
	all, bad, err := (&task.Store{Dir: s.Crew.Layout().Tasks(), Rename: s.Crew.Canonical}).ScanFiles()
	if err != nil {
		return task.Task{}, err
	}
	if len(bad) != 0 {
		return task.Task{}, fmt.Errorf("cannot verify %s against unreadable tasks", item)
	}
	var claim task.Task
	for _, t := range all {
		if t.TakenFrom != item {
			continue
		}
		if claim.ID != "" {
			return task.Task{}, fmt.Errorf("multiple claims on %s", item)
		}
		claim = t
	}
	return claim, nil
}

// ExecutionHolder fences both writers while an interrupted take is being
// repaired. After commit only the successor can advance the stream.
func (s *Shift) ExecutionHolder(t task.Task) error {
	if t.TakenFrom != "" {
		it, err := s.Later.Get(t.TakenFrom)
		if err != nil {
			return err
		}
		if it.State != later.Taken || it.Task != t.ID {
			return fmt.Errorf("finish taking %s before changing %s", it.ID, t.ID)
		}
	}
	if t.Later != "" {
		it, err := s.Later.Get(t.Later)
		if err != nil {
			return err
		}
		if it.State == later.Taken {
			return fmt.Errorf("%s superseded by %s", t.ID, it.Task)
		}
		if it.Open() {
			successor, err := s.ExecutionClaim(it.ID)
			if err != nil {
				return err
			}
			if successor.ID != "" {
				return fmt.Errorf("%s already claimed by %s, finish taking %s", t.ID, successor.ID, it.ID)
			}
		}
	}
	return nil
}
