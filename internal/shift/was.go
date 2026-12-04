package shift

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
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
// this node), so up resumes it; what the old name had in flight joins it too (its posts; a typed line as failed). The
// old name's queued lines leave its entry and come back as WasLines, oldest first, for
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

		// What the old name had in flight and nothing settled (Shift.FoldWas settles it while its session is gone) is
		// kept: a post carries its own session and is followed as the role's; a typed line cannot be judged against the
		// role's conversation, so it is kept as failed and needing attention, never typed again by itself.
		into.Posted = slices.Concat(into.Posted, from.Posted)
		if sent := from.Sent; sent != nil {
			into.Failed = append(into.Failed, Failed{Line: sent.Line, Error: UnclearEnded, At: sent.At, IDs: sent.IDs, Parts: sent.Parts})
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

	s.settleWas(was)

	last := map[string]string{}
	for name, rs := range s.State.Roles {
		if rs != nil {
			last[name] = rs.LastSession
		}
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

	// A conversation the fold carried to a role is the one its next start resumes, whatever its resume policy.
	for _, name := range slices.Sorted(maps.Keys(s.State.Roles)) {
		if rs := s.State.Roles[name]; rs != nil && rs.LastSession != "" && rs.LastSession != last[name] {
			s.carry(name, rs.LastSession)
		}
	}

	s.FoldWasFiles()
}

// settleWas settles what an old name's entry has in flight (a typed line, posts) as a session's that ended
// (settleEnded), under the old name and while its session is gone: judged against the old name's own conversation, its
// posts given back to its queue, which the fold queues for the role; a line that may have landed kept as failed. A
// session that still runs under the old name is left to the fold.
func (s *Shift) settleWas(was map[string]string) {
	settled := false

	for _, old := range slices.Sorted(maps.Keys(s.State.Roles)) {
		rs := s.State.Roles[old]
		if rs == nil || crew.Rename(was, old) == old || rs.Sent == nil && len(rs.Posted) == 0 || s.has(old) {
			continue
		}

		// No bridge runs under the old name's session again, so a post whose file still waits in its inbox would never
		// run there, and a role that later gets that session would run it a second time: the file is taken out and the
		// line given back (settleEnded), for the fold to queue for the role. One the bridge took stays taken.
		if ch, dir := s.peerFor(old); ch != nil {
			for _, p := range rs.Posted {
				if withdraw(ch, dir, p) {
					s.log(old, "was", "", "withdrawn from the old name's bridge inbox, to be queued for "+crew.Rename(was, old)+": "+p.Line)
				}
			}
		}

		s.settleEnded(old, s.Now())
		settled = true
	}

	// The cards the settling wrote are the ones the fold reads its lines' writers from.
	if settled {
		s.FlushCards()
	}
}

// wasRole is role r as its old name old (or an instance of one) ran before the merge: under the session name its last
// start recorded (RoleState.Title), else the default one (the crew's prefix and the old name, old#2's with -2), and on
// the runtime its last conversation ran on when the state says (LastRuntime). The delivery of what the old name had in
// flight is looked up there: a Codex bridge's inbox is keyed by the session name. A Claude post is looked up by its own
// conversation under the crew's namespace, which the merge does not change.
func (s *Shift) wasRole(old string, r *crew.Role) *crew.Role {
	cp := *r
	cp.Name = old

	rs := s.State.Roles[old]

	if rs != nil && rs.Title != "" {
		cp.Session = rs.Title
	} else {
		base, n, ok := SplitInstance(old)

		cp.Session = s.Crew.Prefix + base
		if ok {
			cp.Session += "-" + strconv.Itoa(n)
		}
	}

	if rs != nil && rs.LastRuntime != "" {
		cp.Runtime = rs.LastRuntime
	}

	return &cp
}

// carry marks session as the conversation the role's next start resumes (Layout.DeliveryCarried).
func (s *Shift) carry(name, session string) {
	l := s.Crew.Layout()

	err := fsx.MkdirAll(l.Delivery(), 0o700)
	if err == nil {
		err = fsx.WriteFile(l.DeliveryCarried(name), []byte(session+"\n"), 0o600)
	}

	if err != nil {
		s.log(name, "was", "", "the conversation carried to it ("+session+") not marked for its next start: "+err.Error())

		return
	}

	s.log(name, "was", "", "its next start resumes the conversation carried to it: "+session)
}

// carried is the conversation a fold carried to the role for its next start, empty when none.
func (s *Shift) carried(name string) string {
	raw, err := os.ReadFile(s.Crew.Layout().DeliveryCarried(name))
	if err != nil {
		return ""
	}

	return strings.TrimSpace(string(raw))
}

// dropCarried removes the mark of a carried conversation: a start took it, or another start went in its place.
func (s *Shift) dropCarried(name string) {
	if err := os.Remove(s.Crew.Layout().DeliveryCarried(name)); err != nil && !errors.Is(err, os.ErrNotExist) && s.Warn != nil {
		s.Warn(err)
	}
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
