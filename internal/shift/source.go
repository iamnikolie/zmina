package shift

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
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

// sourceBeat tells the dispatcher, once for each change, how the crew file stands against git: why nothing starts, a clone
// behind or ahead of its remote, a folder of settings not committed. Each is told by a key that stays while the same thing lasts
// (crew.DriftItem), so files changing in a folder make no new note. A git that could not be asked is told only on the second beat
// in a row: one slow call is no news. What is no longer so is forgotten, and told again if it comes back.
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

	for _, d := range src.Drifts() {
		want[sourcePrefix+d.Key] = d.Line
	}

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
