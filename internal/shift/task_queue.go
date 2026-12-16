package shift

import (
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/task"
)

// staleTaskPacket only discards recognizable locators whose current ledger record proves them obsolete.
// Missing/unreadable tasks and ordinary messages remain queued; never guess from an ID mentioned in prose.
func (s *Shift) staleTaskPacket(name, line string) bool {
	if s.Tasks == nil || !strings.HasPrefix(line, "[zmina T-") {
		return false
	}
	rest := strings.TrimPrefix(line, "[zmina ")
	// A scheduled task may already be dropped on disk while state still has its prompt.
	if id, _, ok := strings.Cut(rest, ", scheduled] "); ok && task.ValidID(id) {
		t, err := s.Tasks.Get(id)
		return err == nil && s.scheduledTask(t) && (!t.State.Active() || t.Role != name || s.Crew.TakesNoTask(name) != "")
	}
	id, _, ok := strings.Cut(rest, "] Read handoff packet ")
	if !ok {
		return false
	}
	t, err := s.Tasks.Get(id)
	if err != nil {
		return false
	}
	return !t.State.Active() || t.Role != name || s.Crew.TakesNoTask(name) != "" ||
		(t.Delivery != nil && t.Delivery.Line != "" && t.Delivery.Line != line)
}

// A failed dispatcher post can start with an obsolete packet and still
// contain live messages, signals or notes. Preserve its receipt and parts
// until giveBack can check and restore each part separately.
func (f Failed) onlyPackets(drop func(string) bool) bool {
	if len(f.Parts) == 0 {
		return drop(f.Line)
	}
	for _, p := range f.Parts {
		if p.Line == "" || !drop(p.Line) {
			return false
		}
	}
	return true
}

func (s *Shift) pruneTaskInbox(name string) {
	s.pruneGoOn(name)

	rs := s.State.Role(name)
	before := len(rs.Inbox) + len(rs.Failed)
	head := ""
	if len(rs.Inbox) > 0 {
		head = rs.Inbox[0]
	}
	const why = "the task no longer needs this packet"
	stale := func(line string) bool { return s.staleTaskPacket(name, line) }
	s.trimInbox(name, stale, ClosedDropped, why)
	if len(rs.Inbox) == 0 || rs.Inbox[0] != head {
		rs.clearTries()
	}
	s.trimFailed(name, func(f Failed) bool { return f.onlyPackets(stale) }, ClosedDropped, why)
	removed := before - len(rs.Inbox) - len(rs.Failed)
	if rs.Sent != nil && s.staleTaskPacket(name, rs.Sent.Line) {
		// Prompt exposes only a visible line, not the complete editable input. Even an exact match may
		// hide an owner edit on a wrapped/continuation line, so pruning never authorizes terminal keys.
		if draft, ok, err := s.Tmux.Prompt(name); err != nil || !ok || draft != "" {
			text := fmt.Sprintf("%s: obsolete task packet retired; input left untouched; inspect with zmina --crew %s peek %s, then send or clear the draft manually", name, shellWord(s.Crew.Path), shellWord(name))
			s.addNotes([]string{text})
			meta := s.State.NoticeMeta[text]
			meta.Kind, meta.Role = "task-input", name
			s.State.NoticeMeta[text] = meta
		}
		s.cardsClosed(name, rs.Sent.Line, rs.Sent.Parts, ClosedDropped, why)
		rs.Sent = nil
		removed++
	}
	if removed > 0 {
		s.log(name, "task-packet-pruned", "", fmt.Sprintf("%d obsolete locators", removed))
	}
}
