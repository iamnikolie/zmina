package shift

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
)

const (
	// longTalkBy is who filed the checks about a long conversation that earlier builds put on the owner's todo.
	longTalkBy = "context"
	// longTalkAt is how full a conversation is long at the least, whatever the role's restart_at: past 200k a Claude
	// turn is priced higher, and the whole of it is read again with every turn after.
	longTalkAt = 200_000
	// longTalkMoved ends the answer of such a check zmina closed because long conversations are the dispatcher's now.
	// It is not the "; zmina closed it" an earlier build reads as a conversation that shrank, so one of those still
	// running on the crew's files files it no second time.
	longTalkMoved = "long conversations go to the dispatcher now, not to the owner; zmina moved it"
)

// longTalk tells the dispatcher once a conversation of a Claude role whose conversation has grown long and that
// nothing of zmina's is about to shorten: it holds no task a restart_at would restart it for (a role the owner talks
// to), that restart was given up for this conversation (no note came, a fresh start failed), and its context_max is
// off or its trim left it over the limit (a context_max that is on compacts it when it gets there). Every turn of such
// a conversation reads the whole of it again. It is hygiene, not a question for the owner: nothing goes on his todo
// or to the plugins; the dispatcher restarts from its note a role nobody talks to, by its own standing order. A
// conversation that shrank below what is long and grows long again is told again. The dispatcher is left out: its
// recovery pack and context_max keep it. It returns a line for the log.
func (s *Shift) longTalk(name string, r *crew.Role, now time.Time, tasks []string) string {
	if name == s.Crew.Dispatcher || r.IsBridge() {
		return ""
	}

	rs := s.State.Role(name)
	if !rs.Up || !rs.Downing.IsZero() || !rs.Releasing.IsZero() || !rs.RestartAsked.IsZero() {
		return ""
	}

	sess := s.session(name)
	if sess == nil || sess.SessionID == "" {
		return ""
	}

	// A restart that is still to come shortens it: nothing to tell.
	if r.RestartContext() > 0 && len(tasks) > 0 && rs.RestartGaveUp != sess.SessionID {
		return ""
	}

	turn, err := s.registryFor(name).Last(sess.SessionID)
	if err != nil {
		return ""
	}

	at := max(r.RestartContext(), longTalkAt)

	if turn.Context < at {
		// It shrank (a /compact the role ran itself): long again, it is told again.
		if rs.LongTalk == sess.SessionID {
			rs.LongTalk = ""
		}

		return ""
	}

	// A context_max compacts it when it gets there, or at the next idle moment once it is; a trim that left it over
	// the limit will not come again.
	limit := r.ContextLimit()
	stuck := rs.TrimSession == sess.SessionID && rs.TrimBase > limit

	if limit > 0 && !stuck || rs.LongTalk == sess.SessionID {
		return ""
	}

	rs.LongTalk = sess.SessionID
	mark := "conversation " + name + " " + shortSession(sess.SessionID)
	s.addNotes([]string{LongTalkNote(name, Tokens(turn.Context), shortSession(sess.SessionID))})
	s.log(name, "long-talk", strings.Join(tasks, ","), fmt.Sprintf("%s at %s, told the dispatcher", mark, Tokens(turn.Context)))

	return fmt.Sprintf("%s: a long conversation (%s): told the dispatcher", name, Tokens(turn.Context))
}

// LongTalkNote is the dispatcher's note about a long conversation: the role, its size and the head of its id, and what
// to do. Its start, "<role>: long conversation, ", is what the dispatcher's standing order keys on.
func LongTalkNote(name, size, head string) string {
	return fmt.Sprintf("%s: long conversation, %s, nothing of zmina's will shorten it (conversation %s). If nobody "+
		"talks to it: have it save zmina task checkpoint for what it holds, then zmina restart %s --fresh. If the "+
		"owner talks to it, leave it to him.", name, size, head, name)
}

// staleLongTalks closes each long-conversation check an earlier build put on the owner's todo: long conversations
// are the dispatcher's now. Closed as done, by zmina, with why in the answer; the plugins told of it hear it closed.
// It returns a line for the log for each.
func (s *Shift) staleLongTalks(now time.Time) []string {
	if s.Asks == nil {
		return nil
	}

	all, _, err := s.Asks.Scan()
	if err != nil {
		return nil
	}

	var did []string

	for _, a := range all {
		if !a.Open() || a.By != longTalkBy || a.Kind != asks.Check {
			continue
		}

		role := "ticker"
		if m := longTalkMark.FindStringSubmatch(a.Text); m != nil {
			role = m[1]
		}

		if _, err := s.Asks.Close(a.ID, asks.Done, longTalkMoved, now); err != nil {
			continue
		}

		s.log(role, "long-talk-closed", "", a.ID+": "+longTalkMoved)
		did = append(did, fmt.Sprintf("%s: the long conversation check %s closed: the dispatcher's now", role, a.ID))
	}

	return did
}

// longTalkMark reads the conversation a long-conversation check is about from the end of its text: the role and the
// head of its session id.
var longTalkMark = regexp.MustCompile(`\(conversation (\S+) (\S+)\)$`)

// shortSession is the head of a conversation's id, enough to tell one from another in a text.
func shortSession(id string) string {
	if len(id) > 8 {
		return id[:8]
	}

	return id
}
