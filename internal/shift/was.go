package shift

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
)

// FoldWas reads what the state keeps under a role's old name (was:, old name to role) as the role's: the entry of an
// old name, or of an instance of one (old#2), becomes the role's (role#2), and an ack that waits on an old name waits on
// the role. When the role has an entry of its own, the old name's queued and failed lines join it after the role's own,
// and the last conversation is the one of the entry started last (the old name's on a tie, the one the role was known by
// on this node), so up resumes it. It reports whether anything changed; with no old names nothing does.
func (s *State) FoldWas(was map[string]string) bool {
	if len(was) == 0 {
		return false
	}

	changed := false

	olds := make([]string, 0, len(s.Roles))
	for name := range s.Roles {
		if crew.Rename(was, name) != name {
			olds = append(olds, name)
		}
	}

	slices.Sort(olds)

	for _, old := range olds {
		to := crew.Rename(was, old)
		from := s.Roles[old]
		delete(s.Roles, old)

		changed = true

		into := s.Roles[to]
		if into == nil {
			s.Roles[to] = from

			continue
		}

		into.Inbox = append(into.Inbox, from.Inbox...)
		into.Failed = append(into.Failed, from.Failed...)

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
			if to := crew.Rename(was, a.Role); to != a.Role {
				a.Role, changed = to, true
			}
		}
	}

	return changed
}

// wasFiles are the per-role files of the delivery and the rotations, by directory and the suffix after the role's name.
func wasFiles(l crew.Layout) map[string][]string {
	return map[string][]string{
		l.Delivery():     {".fetched.jsonl", ".owner-tries", ".bell", ".json"},
		l.RotationsDir(): {".jsonl"},
	}
}

// FoldWasFiles moves the delivery and rotation files of a role's old name (or an instance of one) to the role's name,
// under the state lock: a file the role has none of is renamed; an append-only record (the rotations, the fetches) the
// role has too gets the old one's lines after its own; any other file the role has stays its own, and the old one is
// left where it is, named in the events. With no old names nothing is read.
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
