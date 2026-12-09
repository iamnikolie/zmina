package shift

import (
	"fmt"
	"slices"
)

// RemoteLive is what a role's running session does when its Remote Control key turns on or off (zmina seat remote):
// the crew file's key is what each later start carries; this says what happens to the session running now.
//
// On: a session already open to Remote Control (its registry entry names a bridge session) is left as it is; one that
// is not gets `/remote-control <session>` queued, typed as any queued slash command is, when the session is idle with
// an empty input line, never into a turn or a draft. Claude Code opens the bridge from inside the session that way,
// with no restart. One activation waits at a time: a second on while it waits queues nothing, and the delivery drops it
// when the session opened in the meantime (pruneRemoteInbox), since the command again on an open session shows a
// status panel instead. Off: an activation still waiting is withdrawn; Claude Code has no way to close a running
// session's bridge from outside without a dialog in its pane, so an open session stays open until its next start.
func (s *Shift) RemoteLive(name string, on bool) (string, error) {
	r, err := s.Role(name)
	if err != nil {
		return "", err
	}

	if r.IsBridge() {
		return "", fmt.Errorf("%s runs %s: Remote Control is Claude-only", name, r.Runtime)
	}

	line := remoteLine(r.Session)
	queued := slices.Contains(s.State.Role(name).Inbox, line)

	withdrew := ""
	if !on && queued {
		s.dropRemote(name, line, "Remote Control turned off before it was typed")
		withdrew = "; the /remote-control that waited is withdrawn"
	}

	sess := s.session(name)

	switch {
	case sess == nil:
		return name + " is down: its next start carries it" + withdrew, nil
	case on && sess.BridgeSessionID != "":
		return name + " is open to Remote Control already", nil
	case on && queued:
		return fmt.Sprintf("%s: %s waits already, typed when it is idle with an empty input line", name, line), nil
	case on:
		if err := s.QueueFrom(name, line, Facts{From: "zmina"}); err != nil {
			return "", err
		}

		return fmt.Sprintf("%s: %s queued, typed when it is idle with an empty input line (no restart)", name, line), nil
	case sess.BridgeSessionID == "":
		return name + " is not open to Remote Control now" + withdrew, nil
	default:
		return fmt.Sprintf("%s stays open to Remote Control: a running session's bridge is not closed from outside; its "+
			"next start goes without --remote-control (zmina restart %s --continue when it holds no conversation of yours)",
			name, name), nil
	}
}

// remoteLine is the slash command that opens a running Claude session to Remote Control under its name.
func remoteLine(session string) string { return "/remote-control " + session }

// dropRemote takes a waiting activation out of a role's queue, its card closed as dropped.
func (s *Shift) dropRemote(name, line, why string) {
	rs := s.State.Role(name)
	head := ""

	if len(rs.Inbox) > 0 {
		head = rs.Inbox[0]
	}

	s.trimInbox(name, func(l string) bool { return l == line }, ClosedDropped, why)

	if len(rs.Inbox) == 0 || rs.Inbox[0] != head {
		rs.Attempts = 0
	}

	s.log(name, "remote-dropped", "", why+": "+line)
}

// pruneRemoteInbox drops, before a role's queue is delivered, an activation its session no longer needs: the session
// running now is open to Remote Control already (opened by hand, or started open after the line was queued).
func (s *Shift) pruneRemoteInbox(name string) {
	r, err := s.Role(name)
	if err != nil || r.IsBridge() {
		return
	}

	line := remoteLine(r.Session)
	if !slices.Contains(s.State.Role(name).Inbox, line) {
		return
	}

	if sess := s.session(name); sess != nil && sess.BridgeSessionID != "" {
		s.dropRemote(name, line, "its session is open to Remote Control already")
	}
}
