package learn

import (
	"cmp"
	"math"
	"slices"
)

// The rule of a rise, a control chart for small counts: the last seven days against the mean of the four weeks
// before them. A simulation of it gave 1 to 4 false alarms a series a week; a tripled signal is caught 38% of the
// time at once a week, 79% at four, 96% at eight. A doubled rare one cannot be seen in a week, and is not claimed.
const (
	// Floor is the fewest a series must count in a week to be a rise: small counts rise by chance.
	Floor = 3
	// Sigmas is how many square roots of the base above it a rise starts.
	Sigmas = 2.5
	// BaseFloor is the lowest base: a series that never fired still has one, so two events are not a rise.
	BaseFloor = 0.5
	// BaseWeeks is how many weeks before the last one make the base.
	BaseWeeks = 4
	// YoungDays is the history below which a series is young: only YoungFloor in a week is a rise.
	YoungDays  = 21
	YoungFloor = 5
	// BurningDays is how recent the last event must be for a rise to be one still.
	BurningDays = 3
	// DenSwing is how far the work must move (either way) for a signal to be judged per unit of it.
	DenSwing = 2.0
	// DenFloor is the least work the base weeks must hold for a rate to be read from them.
	DenFloor = 5
)

// Rise is one signal judged on the day last: its weeks, its base and whether it rose.
type Rise struct {
	Signal string `json:"signal"`
	// Weeks are the counts of the last weeks, oldest first, the last one the seven days up to the day judged; -1 is a
	// week of which no day was counted.
	Weeks []int `json:"weeks"`
	// X is the last seven days' count, M the base (the mean week before them), Need the count that is a rise.
	X    int     `json:"x"`
	M    float64 `json:"m"`
	Need int     `json:"need"`
	// Hard is a signal with no base: one is a rise.
	Hard bool `json:"hard,omitempty"`
	// Young is a series with less than three weeks of history; PerUnit one whose base was scaled by the work done.
	Young   bool `json:"young,omitempty"`
	PerUnit bool `json:"per_unit,omitempty"`
	// Burning is an event in the last three days.
	Burning bool `json:"burning,omitempty"`
	// Risen is the rule met; Snoozed one already reported at a count this one does not pass.
	Risen   bool `json:"risen,omitempty"`
	Snoozed bool `json:"snoozed,omitempty"`
	// Crews and Roles are where the last seven days' count came from: node/crew (crew alone on this node) and role.
	Crews map[string]int `json:"crews,omitempty"`
	Roles map[string]int `json:"roles,omitempty"`
}

// Fresh is a rise not reported yet.
func (r Rise) Fresh() bool { return r.Risen && !r.Snoozed }

// Judge judges every signal on the day last over the rows of all crews together: zmina is one, and a change to it
// is one for all of them, so crews and roles are where the evidence is, not alarms of their own. weeks is how many
// weeks the result shows (at least one); snoozed holds the count each signal was last reported at.
func Judge(rows []Row, last string, weeks int, snoozed map[string]int) []Rise {
	weeks = max(weeks, 1)

	byDay := map[string][]Row{}
	history := 0

	for _, r := range rows {
		if r.Day > last {
			continue
		}

		if len(byDay[r.Day]) == 0 {
			history++
		}

		byDay[r.Day] = append(byDay[r.Day], r)
	}

	out := make([]Rise, 0, len(Signals))

	for _, s := range Signals {
		out = append(out, judge(s, byDay, history, last, weeks, snoozed[s.Name]))
	}

	return out
}

func judge(s Signal, byDay map[string][]Row, history int, last string, weeks int, snoozedAt int) Rise {
	r := Rise{Signal: s.Name, Hard: s.Hard, Crews: map[string]int{}, Roles: map[string]int{}}

	// sum is the signal and its denominator over the days from..to before last (0 is last), and how many of them
	// were counted.
	sum := func(from, to int) (n, den, counted int) {
		for back := from; back <= to; back++ {
			day := AddDays(last, -back)
			if len(byDay[day]) > 0 {
				counted++
			}

			for _, row := range byDay[day] {
				n += row.Total(s.Name)
				den += row.Den[s.Per]
			}
		}

		return n, den, counted
	}

	for w := weeks - 1; w >= 0; w-- {
		n, _, counted := sum(w*7, w*7+6)
		if counted == 0 {
			n = -1
		}

		r.Weeks = append(r.Weeks, n)
	}

	x, denX, _ := sum(0, 6)
	base, denBase, baseDays := sum(7, 7*(BaseWeeks+1)-1)
	recent, _, _ := sum(0, BurningDays-1)

	r.X, r.Burning = x, recent > 0
	r.M = BaseFloor

	if baseDays > 0 {
		perWeek := 7 / float64(baseDays)
		mean := float64(base) * perWeek

		// The work moved more than twofold: the base is what the old rate would give at this week's work. A base of
		// too little work says no rate, and is left as it is.
		if s.Per != "" && denBase >= DenFloor && denX > 0 {
			ratio := float64(denX) / (float64(denBase) * perWeek)
			if ratio > DenSwing || ratio < 1/DenSwing {
				mean *= ratio
				r.PerUnit = true
			}
		}

		r.M = math.Max(BaseFloor, mean)
	}

	r.Young = history < YoungDays

	switch {
	case s.Hard:
		r.Need = 1
		r.Risen = x >= 1
	case r.Young:
		r.Need = YoungFloor
		r.Risen = x >= YoungFloor && r.Burning
	default:
		r.Need = max(Floor, int(math.Ceil(r.M+Sigmas*math.Sqrt(r.M))))
		r.Risen = x >= r.Need && r.Burning
	}

	r.Snoozed = r.Risen && snoozedAt > 0 && x <= snoozedAt

	for back := range 7 {
		for _, row := range byDay[AddDays(last, -back)] {
			where := row.Crew
			if row.Node != "" {
				where = row.Node + "/" + row.Crew
			}

			for role, n := range row.Counts[s.Name] {
				r.Crews[where] += n
				r.Roles[role] += n
			}
		}
	}

	return r
}

// Risen are the rises not reported yet, hard ones first, then by how far over the need they are.
func Risen(all []Rise) []Rise {
	var out []Rise

	for _, r := range all {
		if r.Fresh() {
			out = append(out, r)
		}
	}

	over := func(r Rise) float64 { return float64(r.X) / float64(max(r.Need, 1)) }

	slices.SortStableFunc(out, func(a, b Rise) int {
		if a.Hard != b.Hard {
			if a.Hard {
				return -1
			}

			return 1
		}

		return cmp.Compare(over(b), over(a))
	})

	return out
}
