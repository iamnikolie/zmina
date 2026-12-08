package shift

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
)

// sourcePrefix keys the notes of the crew file's git source in RecordNotified: one note for each distinct line, told once
// while it lasts and again once it came back after the source was in order.
const sourcePrefix = "source/"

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
// behind or ahead of its remote. A source back in order clears the record, so the same trouble later is told again.
func (s *Shift) sourceBeat() (did []string) {
	src, ok := s.source()
	if !ok {
		return nil
	}

	var lines []string
	if err := src.StartErr(); err != nil {
		lines = append(lines, "no role starts: "+err.Error())
	}

	lines = append(lines, src.Drift()...)

	want := map[string]string{}
	for _, l := range lines {
		sum := sha256.Sum256([]byte(l))
		want[sourcePrefix+hex.EncodeToString(sum[:8])] = l
	}

	// What is no longer so is forgotten: it is told again if it comes back.
	for _, k := range slices.Sorted(maps.Keys(s.State.RecordNotified)) {
		if strings.HasPrefix(k, sourcePrefix) {
			if _, still := want[k]; !still {
				delete(s.State.RecordNotified, k)
			}
		}
	}

	for _, k := range slices.Sorted(maps.Keys(want)) {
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
