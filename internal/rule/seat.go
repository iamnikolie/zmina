package rule

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SeatVersion is the version of the seat rule.
const SeatVersion = 1

// The seat rule's thresholds.
const (
	// SeatWait is how long a task must have queued at a busy instance before one more instance is worth it.
	SeatWait = 30 * time.Minute
	// SeatMaxInstances is the most instances a role may have (the crew file's own bound).
	SeatMaxInstances = 9
	// SeatFloor is the least MemAvailable, in KiB, the host must keep after the new seat starts: 2 GiB.
	SeatFloor = 2 << 20
	// SeatShare is how many times the median seat's memory the host must keep after the new seat starts.
	SeatShare = 3
	// SeatPressure is the full memory pressure (avg10, percent) the host must stay under.
	SeatPressure = 1.0
	// SeatHeldWindow is how far back a held seat start (macOS: the start guard held one for memory) counts.
	SeatHeldWindow = 24 * time.Hour
)

// The hosts the seat rule reads memory of.
const (
	HostLinux  = "linux"
	HostDarwin = "darwin"
)

// SeatFacts is what the seat rule (one more instance of a role with instances:) is given. The caller gathers each from the
// crew file, the ledger, the host and the plan limits; a fact it could not gather stays at its zero value, which never holds.
type SeatFacts struct {
	// Decide and Security are the role's own marks on the ask (--decide, --security): such an ask is always the owner's.
	Decide   bool
	Security bool

	// Role is the role one more instance is asked of; Instances its instances: key now (0: the role has none), Max the crew
	// file's rules.seat.max (0: not set).
	Role      string
	Instances int
	Max       int

	// Queued is every task queued at a busy instance of the role, with how long it has waited.
	Queued []SeatQueued

	// Host is the system the crew runs on ("linux", "darwin", another), as the build says it.
	Host string
	// Avail is the host's MemAvailable in KiB (Linux; 0: not read). Seats is the resident memory, in KiB, of every live seat of
	// the crew zmina could measure (Linux); their median is what one more seat is taken to need.
	Avail int64
	Seats []int64
	// Full is the full memory pressure's avg10 in percent (Linux, /proc/pressure/memory); nil when not read.
	Full *float64
	// Level is macOS's memory pressure level (1 normal, 2 warning, 4 critical; 0: not read).
	Level uint32
	// Held is how many seat starts the start guard held in the last SeatHeldWindow (macOS); nil when the log was not read.
	Held *int

	// Plan is the plan the role spends ("claude", "codex"); Pace its long window against the line; Windows every window the
	// plan reports, and Checkpoint the crew's checkpoint share for it (percent; 0: off).
	Plan       string
	Pace       *SeatPace
	Windows    []SeatWindow
	Checkpoint int
}

// SeatQueued is one task queued at a busy instance: its id, the instance and how long it has waited there.
type SeatQueued struct {
	Task     string
	Instance string
	Waited   time.Duration
}

// SeatPace is the plan's long window as the pace reads it: the share used, the line (the share of the window's time gone),
// and whether the reading was stale and the pace only estimated.
type SeatPace struct {
	Used      float64
	Line      float64
	Estimated bool
}

// SeatWindow is one window of the plan: its name, the share used, and whether it was read fresh.
type SeatWindow struct {
	Name  string
	Used  float64
	Fresh bool
}

// Seat decides whether one more instance of a role may start without the owner. Yes only when every fact holds: the ask is not
// marked --decide or --security; the role has instances:; a task has queued at a busy instance for SeatWait or longer; one more
// stays within rules.seat.max and SeatMaxInstances; the host has the memory (Linux: MemAvailable after the start, taken as
// the median live seat, at least SeatFloor and SeatShare times that median, full pressure under SeatPressure; macOS: pressure
// level normal and no held start in SeatHeldWindow; any other host: never); and the role's plan is under its pace line and
// every window under the checkpoint share.
func Seat(f SeatFacts) Verdict {
	facts := []Fact{
		{
			Name: "ask marks", Want: "neither --decide nor --security", Got: askMarks(f.Decide, f.Security),
			Held: !f.Decide && !f.Security,
		},
		{
			Name: "instances", Want: "a role with instances:", Got: instancesGot(f.Role, f.Instances),
			Held: f.Role != "" && f.Instances > 0,
		},
		queueFact(f.Queued),
		capFact(f.Instances, f.Max),
	}

	facts = append(facts, memoryFacts(f)...)
	facts = append(facts, paceFact(f.Plan, f.Pace), checkpointFact(f.Plan, f.Windows, f.Checkpoint))

	return verdict(KindSeat, SeatVersion, facts)
}

func instancesGot(role string, n int) string {
	switch {
	case role == "":
		return "no role"
	case n == 0:
		return role + " has none"
	}

	return role + " has " + strconv.Itoa(n)
}

// queueFact holds when the longest wait at a busy instance is SeatWait or more.
func queueFact(q []SeatQueued) Fact {
	f := Fact{Name: "queue", Want: "a task queued " + dur(SeatWait) + "+ at a busy instance", Got: "none"}

	if len(q) > 0 {
		longest := slices.MaxFunc(q, func(a, b SeatQueued) int { return cmp.Compare(a.Waited, b.Waited) })
		f.Got = fmt.Sprintf("%s %s at %s", longest.Task, dur(longest.Waited), longest.Instance)

		if len(q) > 1 {
			f.Got += fmt.Sprintf(" (%d queued)", len(q))
		}

		f.Held = longest.Waited >= SeatWait
	}

	return f
}

// capFact holds when one more instance stays within rules.seat.max and SeatMaxInstances; an unset max never holds.
func capFact(n, maxN int) Fact {
	f := Fact{Name: "cap", Want: "one more within rules.seat.max (at most " + strconv.Itoa(SeatMaxInstances) + ")"}

	switch {
	case maxN <= 0:
		f.Got = "rules.seat.max not set"
	case n <= 0:
		f.Got = "no instances"
	default:
		f.Got = fmt.Sprintf("%d to %d of %d", n, n+1, maxN)
		f.Held = n+1 <= maxN && n+1 <= SeatMaxInstances
	}

	return f
}

// memoryFacts are the host's facts: Linux by figures, macOS by the pressure level and held starts, any other host one fact that
// never holds.
func memoryFacts(f SeatFacts) []Fact {
	switch f.Host {
	case HostLinux:
		return linuxMemory(f)
	case HostDarwin:
		return darwinMemory(f)
	}

	return []Fact{{Name: "host", Want: "a host zmina reads memory of (linux, darwin)", Got: orNone(f.Host)}}
}

func linuxMemory(f SeatFacts) []Fact {
	med, ok := median(f.Seats)

	after := Fact{Name: "memory after start", Want: "MemAvailable less the median seat >= " + kib(SeatFloor)}
	share := Fact{Name: "memory per seat", Want: "MemAvailable less the median seat >= " + strconv.Itoa(SeatShare) + "x the median seat"}

	switch {
	case f.Avail <= 0:
		after.Got, share.Got = "MemAvailable not read", "MemAvailable not read"
	case !ok:
		after.Got, share.Got = "no live seat measured", "no live seat measured"
	default:
		left := f.Avail - med
		after.Got = fmt.Sprintf("%s less %s = %s", kib(f.Avail), kib(med), kib(left))
		share.Got = fmt.Sprintf("%s left, median seat %s of %d", kib(left), kib(med), len(f.Seats))
		after.Held = left >= SeatFloor
		share.Held = left >= SeatShare*med
	}

	pressure := Fact{Name: "memory pressure", Want: fmt.Sprintf("full avg10 < %.0f%%", SeatPressure), Got: "not read"}
	if f.Full != nil {
		pressure.Got = fmt.Sprintf("full avg10 %.2f%%", *f.Full)
		pressure.Held = *f.Full < SeatPressure
	}

	return []Fact{after, share, pressure}
}

func darwinMemory(f SeatFacts) []Fact {
	level := Fact{Name: "memory pressure", Want: "level normal (1)", Got: "not read"}
	if f.Level > 0 {
		level.Got = "level " + strconv.FormatUint(uint64(f.Level), 10)
		level.Held = f.Level == 1
	}

	held := Fact{Name: "held starts", Want: "none in " + dur(SeatHeldWindow), Got: "log not read"}
	if f.Held != nil {
		held.Got = strconv.Itoa(*f.Held)
		held.Held = *f.Held == 0
	}

	return []Fact{level, held}
}

// paceFact holds when the plan's long window is under its pace line, read fresh: an estimated pace is not known.
func paceFact(plan string, p *SeatPace) Fact {
	f := Fact{Name: "pace", Want: "the plan under its pace line", Got: orNone(plan) + ": no pace"}

	switch {
	case p == nil:
	case p.Estimated:
		f.Got = fmt.Sprintf("%s: unknown (stale reading), %.0f%% of the week gone", plan, math.Floor(p.Line))
	default:
		f.Got = fmt.Sprintf("%s %.0f%% with %.0f%% of the week gone", plan, math.Round(p.Used), math.Floor(p.Line))
		f.Held = p.Used < p.Line
	}

	return f
}

// checkpointFact holds when every window of the plan was read fresh and is under the checkpoint share; with no share (off) or no
// window read, it does not hold.
func checkpointFact(plan string, ws []SeatWindow, share int) Fact {
	f := Fact{Name: "checkpoint", Want: "every window of the plan under the checkpoint share"}

	switch {
	case share <= 0:
		f.Got = orNone(plan) + ": no checkpoint share"

		return f
	case len(ws) == 0:
		f.Got = orNone(plan) + ": no window read"

		return f
	}

	held := true
	got := make([]string, 0, len(ws))

	for _, w := range ws {
		if !w.Fresh {
			got = append(got, w.Name+" stale")
			held = false

			continue
		}

		got = append(got, fmt.Sprintf("%s %.0f%%", w.Name, math.Round(w.Used)))
		held = held && w.Used < float64(share)
	}

	f.Got = fmt.Sprintf("%s: %s of %d%%", plan, strings.Join(got, ", "), share)
	f.Held = held

	return f
}

// median is the median of the figures, false when there are none or any is not above zero (a seat measured at nothing was not
// measured).
func median(xs []int64) (int64, bool) {
	if len(xs) == 0 || slices.ContainsFunc(xs, func(x int64) bool { return x <= 0 }) {
		return 0, false
	}

	s := slices.Sorted(slices.Values(xs))

	n := len(s)
	if n%2 == 1 {
		return s[n/2], true
	}

	return (s[n/2-1] + s[n/2]) / 2, true
}

// kib is a figure in KiB as MiB or GiB.
func kib(k int64) string {
	if k >= 1<<20 || k <= -1<<20 {
		return fmt.Sprintf("%.1f GiB", float64(k)/(1<<20))
	}

	return fmt.Sprintf("%d MiB", k>>10)
}

// dur is a duration in whole minutes or hours.
func dur(d time.Duration) string {
	if d >= time.Hour && d%time.Hour == 0 {
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}

	if d >= 2*time.Hour {
		return fmt.Sprintf("%dh%02dm", int(d/time.Hour), int(d%time.Hour/time.Minute))
	}

	return strconv.Itoa(int(d/time.Minute)) + "m"
}
