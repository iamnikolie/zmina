package shift

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
)

// WasLines are the queued lines an old name's entry held, for the shift to queue for the role (Shift.FoldWas): a line
// goes into a queue with its card, and a card is made for one role's name.
type WasLines struct {
	Old, Role string
	Lines     []string
}

// FoldWas reads what the state keeps under a role's old name (was:, old name to role) as the role's: the entry of an
// old name, or of an instance of one (old#2), becomes the role's (role#2), and an ack that waits on an old name waits on
// the role. When the role has an entry of its own it stays, the old name's failed lines and unstarted tasks join it, and
// the last conversation is the one of the entry started last (the old name's on a tie: the one the role was known by on
// this node), so up resumes it. The old name's queued lines leave its entry and come back as WasLines, oldest first, for
// the caller to queue; a look that only reads leaves them out. With no old names nothing changes.
func (s *State) FoldWas(was map[string]string) []WasLines {
	if len(was) == 0 {
		return nil
	}

	olds := make([]string, 0, len(s.Roles))
	for name := range s.Roles {
		if crew.Rename(was, name) != name {
			olds = append(olds, name)
		}
	}

	slices.Sort(olds)

	var lines []WasLines

	for _, old := range olds {
		to := crew.Rename(was, old)
		from := s.Roles[old]
		delete(s.Roles, old)

		if len(from.Inbox) > 0 {
			lines = append(lines, WasLines{Old: old, Role: to, Lines: from.Inbox})
			from.Inbox = nil
		}

		into := s.Roles[to]
		if into == nil {
			s.Roles[to] = from

			continue
		}

		into.Failed = slices.Concat(into.Failed, from.Failed)

		for _, id := range from.Unstarted {
			if !slices.Contains(into.Unstarted, id) {
				into.Unstarted = append(into.Unstarted, id)
			}
		}

		if from.LastSession != "" && !from.Started.Before(into.Started) {
			into.LastRuntime, into.LastHome, into.LastDir, into.LastSession = from.LastRuntime, from.LastHome, from.LastDir, from.LastSession
		}
	}

	for _, a := range s.Acks {
		if a != nil {
			a.Role = crew.Rename(was, a.Role)
		}
	}

	return lines
}

// FoldWas reads the state under the crew's old names as the roles' (State.FoldWas) and moves their rotation records
// (FoldWasFiles), under the state lock: the old names' queued lines are queued for the role, behind its own, each with
// the writer and task its old card had. The old name's other delivery files are left to the retention pass, as a role's
// gone from the crew are. A crew without old names reads nothing.
func (s *Shift) FoldWas() {
	was := s.Crew.Was()
	if len(was) == 0 {
		return
	}

	for _, w := range s.State.FoldWas(was) {
		cards := ReadCards(s.Crew.Layout(), w.Old)
		seen := map[string]int{}

		for _, line := range w.Lines {
			f := Facts{From: "zmina"}
			if of := CardsOf(cards, w.Old, line); seen[line] < len(of) {
				f = Facts{From: of[seen[line]].From, Task: of[seen[line]].Task}
			}

			seen[line]++

			s.enqueue(w.Role, line, f)
		}

		s.log(w.Role, "was", "", fmt.Sprintf("%d queued lines of old name %s queued for it", len(w.Lines), w.Old))
	}

	s.FoldWasFiles()
}

// wasFiles are the per-role files moved to the role, by directory and the suffix after the role's name: the rotation
// records. The delivery's files are not: a card is made for one role's name (CardID).
func wasFiles(l crew.Layout) map[string][]string {
	return map[string][]string{l.RotationsDir(): {".jsonl"}}
}

// FoldWasFiles moves the rotation records of a role's old name (or an instance of one) to the role's name, under the
// state lock: renamed when the role has none, else its lines go after the role's own. What it did is in the events.
func (s *Shift) FoldWasFiles() {
	was := s.Crew.Was()
	if len(was) == 0 {
		return
	}

	for dir, suffixes := range wasFiles(s.Crew.Layout()) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}

		for _, e := range entries {
			if e.IsDir() {
				continue
			}

			for _, suffix := range suffixes {
				role, ok := strings.CutSuffix(e.Name(), suffix)
				if !ok || role == "" {
					continue
				}

				if to := crew.Rename(was, role); to != role {
					s.foldWasFile(filepath.Join(dir, e.Name()), filepath.Join(dir, to+suffix), role, to)
				}

				break
			}
		}
	}
}

func (s *Shift) foldWasFile(from, to, old, role string) {
	err := os.Link(from, to)
	if err == nil {
		err = os.Remove(from)
	}

	if errors.Is(err, os.ErrExist) && strings.HasSuffix(to, ".jsonl") {
		err = appendFile(to, from)
		if err == nil {
			err = os.Remove(from)
		}
	}

	switch {
	case err == nil:
		s.log(role, "was", "", filepath.Base(from)+" of old name "+old+" is now "+filepath.Base(to))
	case errors.Is(err, os.ErrExist):
		s.log(role, "was", "", filepath.Base(from)+" of old name "+old+" left as it is: "+filepath.Base(to)+" is the role's own")
	default:
		s.log(role, "was", "", filepath.Base(from)+" of old name "+old+" not moved: "+err.Error())
	}
}

// appendFile appends the whole of src to dst, on a line of its own.
func appendFile(dst, src string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	out, err := os.OpenFile(dst, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return err
	}

	if st, err := out.Stat(); err == nil && st.Size() > 0 {
		last := make([]byte, 1)
		if _, err := out.ReadAt(last, st.Size()-1); err == nil && last[0] != '\n' {
			if _, err := out.Write([]byte{'\n'}); err != nil {
				_ = out.Close()

				return err
			}
		}
	}

	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()

		return err
	}

	return out.Close()
}
