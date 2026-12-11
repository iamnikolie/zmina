package shift

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/txt"
)

// sourcePrefix keys the notes of the crew file's git source in RecordNotified: one note for each distinct line, told once
// while it lasts and again once it came back after the source was in order.
const sourcePrefix = "source/"

// sourceUnreadSeen marks a beat that could not ask git: the next one that cannot either tells it.
const sourceUnreadSeen = sourcePrefix + "unread-seen"

// source reads the crew file's git source once for this shift (a command or a beat); ok is false when the shift reads
// none (SourceOf is nil: tests, and the looks that never start anything).
func (s *Shift) source() (crew.Source, bool) {
	if s.SourceOf == nil {
		return crew.Source{}, false
	}

	if s.sourceRead == nil {
		src := s.SourceOf()
		s.sourceRead = &src
	}

	return *s.sourceRead, true
}

// sourceErr is why no role of the crew may start: the crew file is not committed in git as it is (crew.Source.StartErr).
// Every start of every kind passes it, with the placement.
func (s *Shift) sourceErr() error {
	src, ok := s.source()
	if !ok {
		return nil
	}

	return src.StartErr()
}

// sourceBeat keeps what the crew file's git source says where it belongs, once for each change:
//
//   - a clone behind its remote with a clean tree and nothing of its own is fast-forwarded by zmina itself and logged (selfFix);
//   - every other drift (a clone behind that zmina cannot move, on no branch, on a branch following none, a folder of settings
//     not committed) is one item on the owner's todo with the command that fixes it (Raise), closed once it no longer holds
//     (Settle), so the dispatcher's model never decides it;
//   - what stays the dispatcher's: why nothing starts, and commits not pushed (a crew's standing order may name that line).
//     Each is told by a key that stays while the same thing lasts (crew.DriftItem). A git that could not be asked is told only on
//     the second beat in a row: one slow call is no news. What is no longer so is forgotten, and told again if it comes back.
//
// Without a todo (a shift with no asks: tests) every drift is the dispatcher's line, as it was.
func (s *Shift) sourceBeat() (did []string) {
	src, ok := s.source()
	if !ok {
		return nil
	}

	want := map[string]string{}

	if err := src.StartErr(); err != nil {
		key := sourcePrefix + "start/" + src.State

		switch {
		case src.State != crew.SourceUnread:
			want[key] = "no role starts: " + err.Error()
		case s.State.RecordNotified[sourceUnreadSeen]:
			want[key] = "no role starts: " + err.Error()
			want[sourceUnreadSeen] = ""
		default:
			s.MarkNoted(sourceUnreadSeen)
			want[sourceUnreadSeen] = ""
		}
	}

	src, verdict, line := s.selfFix(src)
	if line != "" {
		did = append(did, line)
	}

	did = append(did, s.driftBeat(src, verdict, want)...)

	for _, k := range slices.Sorted(maps.Keys(s.State.RecordNotified)) {
		if strings.HasPrefix(k, sourcePrefix) {
			if _, still := want[k]; !still {
				delete(s.State.RecordNotified, k)
			}
		}
	}

	for _, k := range slices.Sorted(maps.Keys(want)) {
		if want[k] == "" {
			continue
		}

		text := "crew file: " + want[k]

		if told, _ := s.NoteOnce(k, "zmina", text, false); told {
			s.log("", "source", "", text)
			did = append(did, text)
		}
	}

	return did
}

// pulled is what selfFix learned of a clone that is behind its remote branch.
type pulled struct {
	// refused is why zmina did not move it, for a reason that holds until a hand acts (a change in its tree, commits of its own):
	// only then does it go on the owner's todo.
	refused string
	// unsure: nothing is known (git did not answer, was busy, or the clone moved meanwhile): the beat raises nothing and
	// closes nothing about it, and asks again.
	unsure bool
}

// selfFix fast-forwards the clone of the crew file when it is behind its remote branch and that loses nothing (crew.FastForward:
// a clean tree, nothing of its own, git at rest, no ignored file of its own overwritten). It never pushes, resets or touches a
// tree with a change in it. A clone moved, or found level meanwhile, is read again, and the rest of the beat sees it as it is;
// did says what was done, for the log.
func (s *Shift) selfFix(src crew.Source) (now crew.Source, p pulled, did string) {
	if src.Behind == 0 {
		return src, pulled{}, ""
	}

	ff := s.FastForward
	if ff == nil {
		ff = crew.FastForward
	}

	m := ff(src)

	switch {
	case m.Refused != "":
		return src, pulled{refused: m.Refused}, ""
	case !m.Done && !m.Level:
		return src, pulled{unsure: true}, ""
	}

	if m.Done {
		did = fmt.Sprintf("crew file: the clone %s was %d commit%s behind %s with nothing changed in it: zmina fast-forwarded it "+
			"(git merge --ff-only)", crew.Tilde(src.Repo), src.Behind, txt.Plural(src.Behind, "", "s"), src.Upstream)
		if m.Now != "" {
			did += ", now at " + m.Now
		}

		s.log("", "source-ff", "", did)
	}

	// What the clone holds now is what the rest of the beat reads, and what a role started from it runs.
	s.sourceRead = nil

	fresh, ok := s.source()
	if !ok || fresh.Behind > 0 {
		// Moved, and still behind, or not read again: what stands is not known.
		return src, pulled{unsure: true}, did
	}

	return fresh, pulled{}, did
}

// AheadQuiet is how long commits of the clone may stand unpushed before the dispatcher hears of them: the ticker pushes them itself
// meanwhile, and says in its own lines why it could not.
const AheadQuiet = 10 * time.Minute

// driftBeat gives each drift of the source to where it goes: the owner's todo (conditions raised, those that cleared closed), or
// want, the dispatcher's lines (commits not pushed after AheadQuiet; every drift when there is no todo). A clone behind goes to the todo
// only when zmina could not move it for a reason that lasts (p.refused); when that is not known (p.unsure) its item stays as it is.
func (s *Shift) driftBeat(src crew.Source, p pulled, want map[string]string) (did []string) {
	todo := s.HasTodo()
	still := map[string]bool{}

	var held []string

	for _, d := range src.Drifts() {
		switch {
		case d.Kind == crew.DriftAhead && !src.AheadSince.IsZero() && s.Now().Sub(src.AheadSince) < AheadQuiet:
			// zmina pushes them itself, every 2 minutes: news only once they stay.
		case !todo || d.Kind == crew.DriftAhead:
			want[sourcePrefix+d.Key] = d.Line
		case d.Unread:
			// A folder git could not be asked about: its item stays as it is, and none is made for a read that may not come again.
			held = append(held, sourcePrefix+strings.TrimSuffix(d.Cond, "unread"))
		case d.Kind == crew.DriftBehind && p.refused == "":
			// Not told why it stayed behind: a git that failed once is no reason for an item that the next beat closes.
			held = append(held, sourcePrefix+path.Join("clone", src.Repo, "behind")+"/")
		default:
			c := Condition{Key: sourcePrefix + d.Cond, Title: d.Title, Text: d.Text, Fix: d.Fix, Claim: d.Duty}

			if d.Kind == crew.DriftBehind {
				c.Text += " zmina did not pull it itself: " + p.refused + "."
			}

			still[c.Key] = true

			if made, _ := s.Raise(c); made {
				did = append(did, "crew file: "+c.Title+": on the owner's todo")
			}
		}
	}

	// Only a read that worked closes an item: a git that could not be asked says nothing of the clone.
	if todo && src.State != crew.SourceUnread {
		s.Settle(sourcePrefix, func(key string) bool {
			return still[key] || slices.ContainsFunc(held, func(p string) bool { return strings.HasPrefix(key, p) })
		}, "the clone no longer drifts")
	}

	return did
}

// SourceTrouble is what zmina ls says of the crew file's source: why no role starts ("" when they do) and each drift. Empty when the
// shift reads none.
func (s *Shift) SourceTrouble() (startErr string, drift []string) {
	src, ok := s.source()
	if !ok {
		return "", nil
	}

	if err := src.StartErr(); err != nil {
		startErr = err.Error()
	}

	return startErr, src.Drift()
}

// errSource is sourceErr as a start's refusal.
func (s *Shift) errSource(name string) error {
	if err := s.sourceErr(); err != nil {
		return fmt.Errorf("%s: not started: %w", name, err)
	}

	return nil
}
