// Package limits reads how full the subscription plans are: Claude's 5-hour and 7-day windows, as Claude Code's
// status line reports them (a tap in the role's status line writes them to a file, see Tap), and Codex's weekly
// window, as the newest rollout of a Codex home records it. Nothing here guesses: a value whose window has reset,
// or that was seen too long ago, is marked stale and printed as unknown with the figure it last had.
//
// The package is pure in the sense that it knows no crew and no state: callers hand it directories and a clock.
package limits

import (
	"fmt"
	"time"
)

const (
	// StaleAfter is how old a reading may be before it stands for nothing: no session has drawn a status line or
	// run a turn since, so the plan may have been used elsewhere.
	StaleAfter = 6 * time.Hour
	// Heartbeat is how often the tap refreshes a reading whose values did not change: the file then says when a
	// status line was last drawn, not when the figures last moved, and an idle crew is not mistaken for a silent one.
	Heartbeat = 5 * time.Minute
	// replaceAfter is how long a stored window may go undrawn before any newer reading replaces it, an earlier reset included: a
	// reading that old is no evidence against a newer one (another account, a reset the stored one had wrong).
	replaceAfter = 10 * time.Minute
	// sameResetWithin is how far two reset times of one window may be apart and still be the same period.
	sameResetWithin = 2 * time.Minute
)

// The longest a window can have left, as it is spoken of by its length and a little slack: the 5-hour window, and the week.
const (
	fiveHourMax = 5*time.Hour + 15*time.Minute
	weekMax     = 7*24*time.Hour + time.Hour
)

// MaxReset is how far off a reset time can be from the moment its window was read: the window's length and slack. A reset
// beyond it cannot be this window's (a status line that sent milliseconds for seconds, a garbled figure) and is no reset.
func MaxReset(window string) time.Duration {
	if window == WindowFiveHour {
		return fiveHourMax
	}

	return weekMax
}

// sameReset reports whether two reset times are the same period's: a reset that moves by less than two minutes is a rounding,
// one that moves further is another window.
func sameReset(a, b time.Time) bool {
	d := a.Sub(b)

	return d > -sameResetWithin && d < sameResetWithin
}

// bound drops a reset further off than the window can have left at the moment it was read (MaxReset); the figure stays.
func (w *Window) bound(window string, at time.Time) {
	if w != nil && w.Resets != nil && w.Resets.Sub(at) > MaxReset(window) {
		w.Resets = nil
	}
}

// Window is one rate-limit window as a source last saw it.
type Window struct {
	// Used is the percent of the window spent.
	Used float64 `json:"used"`
	// Resets is when the window ends and its percent starts over; nil when the source did not say.
	Resets *time.Time `json:"resets,omitempty"`
	// Stale is set when reading: the window has reset since, or the reading is too old. Used is then the figure it
	// last had, not the plan's present state.
	Stale bool `json:"stale,omitempty"`
}

// judge marks the window stale when it ended since the reading at, or the reading is older than StaleAfter.
func (w *Window) judge(at, now time.Time) {
	w.Stale = (w.Resets != nil && !now.Before(*w.Resets)) || now.Sub(at) > StaleAfter
}

// same reports whether two windows hold the same figures (what the tap compares before it writes).
func (w *Window) same(o *Window) bool {
	if w == nil || o == nil {
		return w == o
	}

	if w.Used != o.Used || (w.Resets == nil) != (o.Resets == nil) {
		return false
	}

	return w.Resets == nil || w.Resets.Equal(*o.Resets)
}

// latest is the window that stands when w, a reading drawn at at, meets o, the one stored, drawn at oldAt: o when w is older by its own
// evidence, else w. Usage inside one period only grows, so at the same reset the higher figure stands, and a lower one is an older one (a
// session redrawing the last figure it saw): it replaces the stored only when the stored reading is itself older than replaceAfter. A window
// whose reset is earlier than the stored one's is an old input redrawn, and stays out unless the stored reading is that old; one drawn before the
// stored was is out. A window that says nothing of its reset has no evidence of age, and w stands.
func (w *Window) latest(o *Window, at, oldAt time.Time) *Window {
	if w == nil || o == nil || w.Resets == nil || o.Resets == nil {
		return w
	}

	age := at.Sub(oldAt)

	switch {
	case at.Before(oldAt):
		return o
	case sameReset(*w.Resets, *o.Resets):
		if w.Used < o.Used && age <= replaceAfter {
			return o
		}

		return w
	case age > replaceAfter:
		return w
	case w.Resets.Before(*o.Resets):
		return o
	}

	return w
}

// Claude is what Claude Code's status line last said about the plan. It is also the file the tap writes.
type Claude struct {
	FiveHour *Window `json:"five_hour,omitempty"`
	SevenDay *Window `json:"seven_day,omitempty"`
	// At is when a status line last drew these figures.
	At     time.Time `json:"at"`
	Source string    `json:"source"`
}

// SourceStatusline is Claude's source: the status line's JSON.
const SourceStatusline = "statusline"

// Judge marks each window stale or not as of now.
func (c *Claude) Judge(now time.Time) {
	c.FiveHour.bound(WindowFiveHour, c.At)
	c.SevenDay.bound(WindowSevenDay, c.At)

	for _, w := range []*Window{c.FiveHour, c.SevenDay} {
		if w != nil {
			w.judge(c.At, now)
		}
	}
}

// sameFigures reports whether o holds the figures c does.
func (c *Claude) sameFigures(o *Claude) bool {
	return c.FiveHour.same(o.FiveHour) && c.SevenDay.same(o.SevenDay)
}

// Codex is what the newest rollout of a Codex home last recorded about the plan.
type Codex struct {
	// Week is the 10080-minute window: the weekly limit.
	Week *Window `json:"week,omitempty"`
	// Plan is the plan name Codex records (plan_type).
	Plan string `json:"plan,omitempty"`
	// At is when the rollout recorded it.
	At time.Time `json:"at"`
	// Source names the rollout's home: "rollout <seat>".
	Source string `json:"source"`
	// Home is the directory of the Codex home the reading came from. Seats of another home bill another account: a hold made
	// by this reading keeps only the seats of this one. Not printed.
	Home string `json:"-"`
}

// Judge marks the window stale or not as of now.
func (c *Codex) Judge(now time.Time) {
	c.Week.bound(WindowWeek, c.At)

	if c.Week != nil {
		c.Week.judge(c.At, now)
	}
}

// Report is everything `zmina limits` shows.
type Report struct {
	// Claude and Codex are nil when no reading was ever found.
	Claude *Claude `json:"claude"`
	Codex  *Codex  `json:"codex"`
	// AntigravityGemini and Antigravity3P are agy's two pools (AddAntigravity); nil when agy was not asked or named neither of
	// the pool's windows.
	AntigravityGemini *Antigravity `json:"antigravity_gemini,omitempty"`
	Antigravity3P     *Antigravity `json:"antigravity_3p,omitempty"`
	Policy            Policy       `json:"policy"`
	// Pace is each plan's long window against the share of it gone (Paces), Claude's first; a plan with no reset has none.
	Pace []Pace `json:"pace,omitempty"`
	// Thresholds and Holds are what the commands add after Collect: the shares the crew acts on as a window fills, and the
	// holds that are on (Collect itself reads neither, so routing never waits on them).
	Thresholds *Thresholds `json:"thresholds,omitempty"`
	Holds      []HoldInfo  `json:"holds,omitempty"`
}

// HoldInfo is a hold that is on, with what it keeps: the roles of its plan and the lines waiting for them.
type HoldInfo struct {
	Hold
	Roles []string `json:"roles,omitempty"`
	// Lines is how many queued lines (and, for the dispatcher's plan, signals and notes) wait for the hold to end.
	Lines int `json:"lines"`
}

// Collect reads both plans as of now: Claude's from the tap's file in dir, Codex's from the rollouts under homes.
// A reading that cannot be read leaves its plan unknown; the error says why, and the rest is still returned.
func Collect(dir string, homes []Home, policy Policy, now time.Time) (Report, error) {
	r := Report{Policy: policy}

	var err error

	if r.Claude, err = ReadClaude(dir); r.Claude != nil {
		r.Claude.Judge(now)
	}

	if r.Codex = ReadCodex(homes); r.Codex != nil {
		r.Codex.Judge(now)
	}

	r.Pace = r.Paces(now)

	return r, err
}

// CollectCached is Collect for the beat, which asks every minute: the Codex homes are not walked each time (ReadCodexCached). The commands that show
// the limits (zmina limits) and route work by them read afresh.
func CollectCached(dir string, homes []Home, policy Policy, now time.Time) (Report, error) {
	r := Report{Policy: policy}

	var err error

	if r.Claude, err = ReadClaude(dir); r.Claude != nil {
		r.Claude.Judge(now)
	}

	if r.Codex = ReadCodexCached(dir, homes, now); r.Codex != nil {
		r.Codex.Judge(now)
	}

	r.Pace = r.Paces(now)

	return r, err
}

// In is the report with every time on loc's clock.
func (r Report) In(loc *time.Location) Report {
	window := func(w *Window) *Window {
		if w == nil {
			return nil
		}

		cp := *w
		if cp.Resets != nil {
			t := cp.Resets.In(loc)
			cp.Resets = &t
		}

		return &cp
	}

	if r.Claude != nil {
		c := *r.Claude
		c.FiveHour, c.SevenDay, c.At = window(c.FiveHour), window(c.SevenDay), c.At.In(loc)
		r.Claude = &c
	}

	if r.Codex != nil {
		c := *r.Codex
		c.Week, c.At = window(c.Week), c.At.In(loc)
		r.Codex = &c
	}

	pool := func(a *Antigravity) *Antigravity {
		if a == nil {
			return nil
		}

		cp := *a
		cp.FiveHour, cp.Week, cp.At = window(a.FiveHour), window(a.Week), a.At.In(loc)

		return &cp
	}

	r.AntigravityGemini, r.Antigravity3P = pool(r.AntigravityGemini), pool(r.Antigravity3P)

	if len(r.Pace) > 0 {
		paces := make([]Pace, len(r.Pace))
		for i, p := range r.Pace {
			p.Resets = p.Resets.In(loc)
			paces[i] = p
		}

		r.Pace = paces
	}

	if len(r.Holds) > 0 {
		holds := make([]HoldInfo, len(r.Holds))
		for i, h := range r.Holds {
			h.Reset, h.Since = h.Reset.In(loc), h.Since.In(loc)
			holds[i] = h
		}

		r.Holds = holds
	}

	return r
}

// Policy is how the crew spends its plans: the shares of the 7-day (Claude) and weekly (Codex) window at which
// work narrows. The defaults are the rules the dispatcher has always followed.
type Policy struct {
	Claude ClaudePolicy `json:"claude"`
	Codex  CodexPolicy  `json:"codex"`
}

// ClaudePolicy: from Pinned percent only work that needs Claude goes there, from Stop percent nothing does. With Pace, scheduled and
// loop work waits while the 7-day window is spent ahead of pace (Pace).
type ClaudePolicy struct {
	Pinned int  `json:"pinned"`
	Stop   int  `json:"stop"`
	Pace   bool `json:"pace"`
	// PaceNormal is how many points ahead of the pace line normal work waits too (PaceWaits); 0, the default: it never does.
	PaceNormal int `json:"pace_normal,omitempty"`
}

// CodexPolicy: from Pinned percent only work that needs Codex goes there. With Pace, scheduled and loop work waits while the weekly
// window is spent ahead of pace.
type CodexPolicy struct {
	Pinned int  `json:"pinned"`
	Pace   bool `json:"pace"`
	// PaceNormal is as Claude's.
	PaceNormal int `json:"pace_normal,omitempty"`
}

// The default thresholds.
const (
	DefaultClaudePinned = 80
	DefaultClaudeStop   = 99
	DefaultCodexPinned  = 80
	// SuggestedPaceNormal is the pace_normal the reference suggests to a crew that turns it on: by default it is off.
	SuggestedPaceNormal = 10
)

// DefaultPolicy is the policy of a crew file with no limits: key.
func DefaultPolicy() Policy {
	return Policy{
		Claude: ClaudePolicy{Pinned: DefaultClaudePinned, Stop: DefaultClaudeStop, Pace: true},
		Codex:  CodexPolicy{Pinned: DefaultCodexPinned, Pace: true},
	}
}

// Band is what a plan takes at a given share used.
type Band string

const (
	// Open: any work may go to the plan.
	Open Band = "open"
	// PinnedOnly: only work that needs this plan.
	PinnedOnly Band = "pinned"
	// Stopped: nothing.
	Stopped Band = "stopped"
)

// Band is what Claude takes at used percent of its 7-day window.
func (p ClaudePolicy) Band(used float64) Band {
	switch {
	case used >= float64(p.Stop):
		return Stopped
	case used >= float64(p.Pinned):
		return PinnedOnly
	}

	return Open
}

// Band is what Codex takes at used percent of its weekly window.
func (p CodexPolicy) Band(used float64) Band {
	if used >= float64(p.Pinned) {
		return PinnedOnly
	}

	return Open
}

// String is the policy in one line, as `zmina limits` prints it.
func (p Policy) String() string {
	return fmt.Sprintf("claude: pinned work only from %d%%, nothing from %d%% · codex: pinned work only from %d%%",
		p.Claude.Pinned, p.Claude.Stop, p.Codex.Pinned)
}
