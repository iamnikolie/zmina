package task

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
)

// RefMax is the longest ref a task keeps, in runes.
const RefMax = 300

// CleanRefs is refs as a task keeps them: each trimmed, one word (no space or control character), at most RefMax runes,
// each once, in the order first given. A ref is the key of a thing the work is about (an MR, an issue, a question, a chat
// thread), spelled as whoever looks it up spells it: zmina never reads it.
func CleanRefs(values []string) ([]string, error) {
	var out []string

	for _, v := range values {
		v = strings.TrimSpace(v)

		switch {
		case v == "":
			return nil, errors.New("a ref is not empty")
		case strings.IndexFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0:
			return nil, fmt.Errorf("ref %q: one word, no spaces", clipRunes(v, 40))
		case len([]rune(v)) > RefMax:
			return nil, fmt.Errorf("ref %q: at most %d characters", clipRunes(v, 40), RefMax)
		}

		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}

	return out, nil
}

// Holds reports whether t is about ref: one of its refs, or its URL. The match is exact.
func (t Task) Holds(ref string) bool {
	return ref != "" && (t.URL == ref || slices.Contains(t.Refs, ref))
}

// Holder is the task of tasks that holds ref (Holds): the active one changed last, else the closed one changed last; a tie
// goes to the higher task number. ok is false when none holds it.
func Holder(tasks []Task, ref string) (holder Task, ok bool) {
	for _, t := range tasks {
		if !t.Holds(ref) {
			continue
		}

		if !ok || holdsBefore(holder, t) {
			holder, ok = t, true
		}
	}

	return holder, ok
}

// holdsBefore reports whether b is the better holder than a: active over closed, then the later change, then the higher
// number.
func holdsBefore(a, b Task) bool {
	if a.State.Active() != b.State.Active() {
		return b.State.Active()
	}

	if !a.Updated.Equal(b.Updated) {
		return b.Updated.After(a.Updated)
	}

	return num(b.ID) > num(a.ID)
}
