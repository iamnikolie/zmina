package sim

import (
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
)

// Dist is a quantity as history saw it, kept as its 21 quantiles (the least, every 5%, the most) and drawn from by
// interpolating between them. Empty: nothing was seen.
type Dist []float64

// DistOf is the quantiles of what was seen.
func DistOf(xs []float64) Dist {
	if len(xs) == 0 {
		return nil
	}

	s := slices.Clone(xs)
	slices.Sort(s)

	d := make(Dist, 21)
	for i := range d {
		pos := float64(i) / 20 * float64(len(s)-1)
		lo := int(math.Floor(pos))
		hi := min(lo+1, len(s)-1)
		d[i] = s[lo] + (s[hi]-s[lo])*(pos-float64(lo))
	}

	return d
}

// Draw is one value as history would give it.
func (d Dist) Draw(rng *rand.Rand) float64 {
	switch len(d) {
	case 0:
		return 0
	case 1:
		return d[0]
	}

	pos := rng.Float64() * float64(len(d)-1)
	i := int(pos)

	if i >= len(d)-1 {
		return d[len(d)-1]
	}

	return d[i] + (d[i+1]-d[i])*(pos-float64(i))
}

// Mean is the mean of the distribution the quantiles stand for.
func (d Dist) Mean() float64 {
	if len(d) == 0 {
		return 0
	}

	sum := 0.0
	for i := range len(d) - 1 {
		sum += (d[i] + d[i+1]) / 2
	}

	return sum / float64(max(1, len(d)-1))
}

// Profile is what a crew's history says of its roles' work: what a what-if run's seats do and what work comes.
type Profile struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
	// Roles are by role (a copy counts with its role); Crew is all of them together, what a role with too little history
	// works by.
	Roles map[string]*RoleProfile `json:"roles"`
	Crew  RoleProfile             `json:"crew"`
	// Arrivals are the tasks made in the span, in order: their rate is what a what-if draws, and a replay makes them again.
	Arrivals []Arrival `json:"arrivals"`
	// FivePerDollar and WeekPerDollar are the percent of the Claude plan's five-hour and seven-day windows one API dollar
	// spent, as the last reading of each window has it; 0: not known, and the plan is not spent.
	FivePerDollar float64 `json:"five_per_dollar,omitempty"`
	WeekPerDollar float64 `json:"week_per_dollar,omitempty"`
	// Notes say what could not be read.
	Notes []string `json:"notes,omitempty"`
}

// RoleProfile is one role's work: its replies (an API reply each), its turns (replies two minutes or less apart), how its
// conversation grows, what a reply costs, how its work fared in review and how often it asked the owner.
type RoleProfile struct {
	Tasks int `json:"tasks"`
	// Replies is the replies a task took; TurnReplies the replies of a turn, TurnSeconds a turn's length and GapSeconds the
	// time between two turns (up to two hours: longer is no work waited on).
	Replies     Dist `json:"replies,omitempty"`
	TurnReplies Dist `json:"turn_replies,omitempty"`
	TurnSeconds Dist `json:"turn_seconds,omitempty"`
	GapSeconds  Dist `json:"gap_seconds,omitempty"`
	// Growth is the tokens a reply added to its conversation.
	Growth Dist `json:"growth,omitempty"`
	// Dollars is what a reply cost on average, priced as zmina usage prices it.
	Dollars float64 `json:"dollars,omitempty"`
	// Accepted and Rejected count the review verdicts on its work.
	Accepted int `json:"accepted,omitempty"`
	Rejected int `json:"rejected,omitempty"`
	// Asks is how many owner asks named a task of it; AskSeconds how long one waited for its answer.
	Asks       int  `json:"asks,omitempty"`
	AskSeconds Dist `json:"ask_seconds,omitempty"`
}

// Arrival is a task made in the span: when, for which role (a copy's role), whether the routes' pool placed it, whether
// it had a worktree, and its project.
type Arrival struct {
	At       time.Time `json:"at"`
	Role     string    `json:"role"`
	Pool     bool      `json:"pool,omitempty"`
	Worktree bool      `json:"worktree,omitempty"`
	Project  string    `json:"project,omitempty"`
}

// minTasks is how many tasks a role's own history needs to stand for it; with fewer the crew's is used.
const minTasks = 5

// Of is the profile a role works by: its own, or the crew's when its history is too short.
func (p *Profile) Of(role string) *RoleProfile {
	base, _, _ := strings.Cut(role, "#")
	if r := p.Roles[base]; r != nil && r.Tasks >= minTasks && len(r.TurnReplies) > 0 {
		return r
	}

	return &p.Crew
}

// RejectRate is the share of its work's reviews that rejected it (0 with none).
func (r *RoleProfile) RejectRate() float64 {
	if n := r.Accepted + r.Rejected; n > 0 {
		return float64(r.Rejected) / float64(n)
	}

	return 0
}

// AskRate is the asks a task of it made, on average.
func (r *RoleProfile) AskRate() float64 {
	if r.Tasks == 0 {
		return 0
	}

	return float64(r.Asks) / float64(r.Tasks)
}

// Span is how long the profile's history is.
func (p *Profile) Span() time.Duration { return p.To.Sub(p.From) }
