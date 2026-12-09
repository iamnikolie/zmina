package route

import "fmt"

// Verifier is the seat that verifies the findings of a review (auto_review's verify): a seat the table's review rule names
// (first, then again, in order), never the reviewer, the author or a copy of either, nor a seat placed on another node or one
// that cannot take work. A seat of a third model family, neither the reviewer's nor the author's, comes first (claude's work
// reviewed by codex is verified by gemini); then one of another family than the reviewer's; only when there is none is one of
// the reviewer's family taken (a fresh conversation, still), same says so, and why too. Among each, an idle seat before a down one
// before a busy one. ok is false when no seat may verify; why says why then too.
func Verifier(t Table, env Env, author, reviewer string) (seat Seat, same bool, why string, ok bool) {
	var rule *Rule

	for i := range t.Rules {
		if t.Rules[i].Kind == Review {
			rule = &t.Rules[i]

			break
		}
	}

	if rule == nil {
		return Seat{}, false, "the routes have no review rule", false
	}

	e := &engine{table: t, env: env}

	fam, known := e.familyOf(reviewer)
	if !known {
		return Seat{}, false, "the reviewer " + reviewer + " is not a seat of this crew", false
	}

	// authorFam is the author's family. Unknown, or the reviewer's own (same_family), there is no third family: the order is
	// the reviewer's family's and the others'.
	authorFam, authorKnown := e.familyOf(author)
	triangle := authorKnown && authorFam != fam

	var third, other, mine []Seat

	seen := map[string]bool{}

	for _, name := range append([]string{rule.First}, rule.Again...) {
		if name == "" || seen[name] || Base(name) == Base(reviewer) || Base(name) == Base(author) {
			continue
		}

		seen[name] = true

		s, bad := e.usable(name)
		if bad != "" || s.Away != "" {
			continue
		}

		switch f := s.family(); {
		case f == fam:
			mine = append(mine, s)
		case triangle && f != authorFam:
			third = append(third, s)
		default:
			other = append(other, s)
		}
	}

	if s, found := firstFree(third); found {
		return s, false, fmt.Sprintf("%s (%s) %s, neither the reviewer's model family (%s) nor the author's (%s)", s.Name, s.family(),
			s.State, fam, authorFam), true
	}

	if s, found := firstFree(other); found {
		return s, false, fmt.Sprintf("%s (%s) %s, not the reviewer's model family (%s)", s.Name, s.family(), s.State, fam), true
	}

	if s, found := firstFree(mine); found {
		return s, true, fmt.Sprintf("%s (%s) %s, the reviewer's model family: no seat of another family can verify",
			s.Name, s.family(), s.State), true
	}

	return Seat{}, false, "the review rule names no seat but the reviewer and the author that can take it", false
}

// firstFree is the first idle seat, else the first down one, else the first busy one.
func firstFree(seats []Seat) (Seat, bool) {
	for _, want := range []State{StateIdle, StateDown, StateBusy} {
		for _, s := range seats {
			if s.State == want {
				return s, true
			}
		}
	}

	return Seat{}, false
}
