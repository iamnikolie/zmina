package route

import "fmt"

// Verifier is the seat that verifies the findings of a review (auto_review's verify): a seat the table's review rule names
// (first, then again, in order), never the reviewer, the author or a copy of either, nor a seat placed on another node or one
// that cannot take work. A seat of another model family than the reviewer's comes first; only when there is none is one of the
// reviewer's family taken (a fresh conversation, still), same says so, and why too. Among each, an idle seat before a down one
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

	var other, mine []Seat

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

		if s.family() == fam {
			mine = append(mine, s)
		} else {
			other = append(other, s)
		}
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
