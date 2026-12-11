package shift

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
)

// hooksNone is RoleState.Hooks of a role started with no hooks of zmina's.
const hooksNone = "-"

// startHooks is what a role's start records of its hooks: the zmina they run, hooksNone for none, "" for a role
// whose lines are not on its own channel (a Codex bridge, a typed role), which has no such hooks to miss.
func (s *Shift) startHooks(r *crew.Role) string {
	if r.IsBridge() || !s.inbound(r) {
		return ""
	}

	if s.Self == "" {
		return hooksNone
	}

	return s.Self
}

// hooksFinding is what is wrong with the hooks a role's session runs.
type hooksFinding struct {
	// problem names it; what says what it costs the role.
	problem, what string
	// stale: the session runs the hooks of an older zmina (none, or of one that is gone), which a restart on its conversation
	// brings up to date. Not stale: its session-start hook did not tell it its start's tag, a delivery trouble of the moment.
	stale bool
}

// note is the finding as one line for the dispatcher.
func (f hooksFinding) note(name string) string {
	return name + ": " + f.problem + ": " + f.what + "; restart it on its conversation to start it with this zmina's " +
		"hooks: zmina restart " + name + " --continue (from its own session too: the restart then waits for that " +
		"turn to end)"
}

// hooksNote is the one note for the dispatcher about a role whose session runs without working hooks of zmina's (hooksCheck).
func (s *Shift) hooksNote(name string, r *crew.Role, now time.Time) string {
	f, ok := s.hooksCheck(name, r, now)
	if !ok {
		return ""
	}

	return f.note(name)
}

// hooksCheck finds a role whose session runs without working hooks of zmina's: none
// at all (started by a zmina without them), of a zmina whose executable is gone, or whose session-start hook did not
// tell the session its start's tag by the end of its boot (missing, failed or not run yet: tagKnown). Without the tag
// its lines are held, posted and typed alike, until the hook tells it (a hook late by a while lets them go then);
// with it, a role without the turn-end hook has its lines wait for the beat after each turn instead of going a second
// after it, and nothing is said again after a compaction. A role started by an earlier zmina that did not record its
// hooks has its process asked (ProcArgs). Once per session.
func (s *Shift) hooksCheck(name string, r *crew.Role, now time.Time) (hooksFinding, bool) {
	rs := s.State.Role(name)
	if !rs.Inbound || r.IsBridge() || s.Self == "" {
		return hooksFinding{}, false
	}

	sess := s.session(name)
	if sess == nil || rs.HooksFlagged == sess.SessionID {
		return hooksFinding{}, false
	}

	if rs.Hooks == "" && s.ProcArgs != nil {
		if args, err := s.ProcArgs(sess.PID); err == nil && args != "" {
			rs.Hooks = hooksIn(args)
		}
	}

	problem := ""

	switch rs.Hooks {
	case hooksNone:
		problem = "runs without zmina's turn-end hook and session-start hook"
	case "": // an earlier start the process could not be asked about
	default:
		if _, err := os.Stat(rs.Hooks); err != nil {
			problem = "runs the hooks of a zmina that is gone (" + rs.Hooks + ")"
		}
	}

	stale := problem != ""
	held := rs.Tag != "" && !s.tagKnown(name, r, sess)

	switch {
	case held && problem == "" && !s.booted(name, now):
		return hooksFinding{}, false // its boot is not over: the hook may still tell it
	case held && problem == "":
		problem = "was not told its start's tag by its session-start hook (zmina pending --brief did not run or failed)"
	case problem == "":
		return hooksFinding{}, false
	}

	rs.HooksFlagged = sess.SessionID
	s.log(name, "hooks-missing", "", problem)

	what := "its lines wait for the next beat after each turn and are not said again after a compaction"
	if held {
		what = "its lines are held, posted and typed alike, as its session cannot tell zmina's from a peer's " +
			"without the tag (" + strconv.Itoa(len(rs.Inbox)) + " waiting)"
	}

	return hooksFinding{problem: problem, what: what, stale: stale}, true
}

// hooksKey is the key of the owner's todo item for a role whose session runs the hooks of an older zmina.
const hooksKey = "hooks/"

// hooksStale says whether the hooks a role's session runs are an older zmina's, as recorded: true, false, or unknown (a start by a
// zmina that did not record them, which the process could not be asked about).
func (s *Shift) hooksStale(name string) (stale, known bool) {
	switch h := s.State.Role(name).Hooks; h {
	case "":
		return false, false
	case hooksNone:
		return true, true
	default:
		_, err := os.Stat(h)

		return err != nil, true
	}
}

// hooksWatch is what the beat does about the hooks of a role it watches (its seat is here and tmux answered). A session running
// the hooks of an older zmina goes once on the owner's todo with the command that restarts it up to date, and the item closes when
// the session does not run them any more (restarted, or down); a todo-less shift tells the dispatcher. Any other finding stays
// the dispatcher's: its lines are held until the hook tells the tag, which is not the owner's to fix.
func (s *Shift) hooksWatch(b *tickBeat, name string, r *crew.Role, up bool) {
	if up {
		if f, ok := s.hooksCheck(name, r, b.now); ok {
			raised := false

			if f.stale && s.HasTodo() {
				_, err := s.Raise(Condition{Key: hooksKey + name + "/stale", Title: name + " runs the hooks of an older zmina",
					Text: name + " " + f.problem + ": " + f.what + ".",
					Fix:  "zmina --crew " + shellWord(s.Crew.Path) + " restart " + shellWord(name) + " --continue"})
				raised = err == nil
			}

			// A todo that could not be written leaves the finding to the dispatcher's note, as it was: said once a session.
			if !raised {
				b.notes = append(b.notes, f.note(name))
			}
		}
	}

	if !s.HasTodo() {
		return
	}

	s.Settle(hooksKey+name+"/", func(string) bool {
		stale, known := s.hooksStale(name)

		return up && (stale || !known)
	}, name+" runs no hooks of an older zmina any more")
}

// hooksIn reads the zmina a claude command line's --settings run as its turn-end hook, hooksNone when there is none.
func hooksIn(args string) string {
	i := strings.Index(args, "--settings ")
	if i < 0 {
		return hooksNone
	}

	var settings struct {
		Hooks struct {
			Stop []struct {
				Hooks []struct {
					Command string `json:"command"`
				} `json:"hooks"`
			} `json:"Stop"`
		} `json:"hooks"`
	}

	dec := json.NewDecoder(strings.NewReader(args[i+len("--settings "):]))
	if dec.Decode(&settings) != nil {
		return hooksNone
	}

	for _, group := range settings.Hooks.Stop {
		for _, h := range group.Hooks {
			if strings.Contains(h.Command, " _turn-end ") {
				return firstWord(h.Command)
			}
		}
	}

	return hooksNone
}

// firstWord is the first word of a shell command zmina wrote (shellWord quotes it with single quotes).
func firstWord(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if rest, ok := strings.CutPrefix(cmd, "'"); ok {
		var b strings.Builder

		for len(rest) > 0 {
			end := strings.IndexByte(rest, '\'')
			if end < 0 {
				return b.String() + rest
			}

			b.WriteString(rest[:end])
			rest = rest[end+1:]

			// shellWord writes a quote inside a word as '"'"'.
			if q, ok := strings.CutPrefix(rest, `"'"'`); ok {
				b.WriteByte('\'')
				rest = q

				continue
			}

			return b.String()
		}

		return b.String()
	}

	word, _, _ := strings.Cut(cmd, " ")

	return word
}
