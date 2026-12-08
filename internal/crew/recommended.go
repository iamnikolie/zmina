package crew

import (
	"fmt"
	"strconv"
	"strings"
)

// The recommended context thresholds, in tokens. They are advice, not defaults: nothing reads them to decide what a
// running crew does. `zmina doctor` measures a crew file against them and `zmina init` writes them into the starter
// file; the defaults (no context_max, DefaultRestartAt, DefaultRestartDone) stay as they are. Measured on a live
// Claude crew, the mean context of a turn was most of the bill.
const (
	// RecommendedContextMax is the context_max past which an idle role is compacted.
	RecommendedContextMax = 250_000
	// RecommendedRestartAt is the restart_at past which a role holding a task restarts fresh from its note.
	RecommendedRestartAt = 180_000
	// RecommendedRestartDone is the restart_done past which a role restarts fresh once its task closed: with a low
	// value, in effect a session per task.
	RecommendedRestartDone = 60_000
)

// ContextLimits are the context thresholds of the crew in tokens; 0 is off (context_max: none).
type ContextLimits struct {
	ContextMax, RestartAt, RestartDone int
}

// CrewContext is what a role that sets none of its own gets: the crew file's context_max, restart_at and
// restart_done, else the defaults.
func (c *Crew) CrewContext() ContextLimits {
	// The file was checked on load, so a value that does not parse cannot be here; it reads as off.
	contextMax, _ := ParseTokens(c.ContextMax)
	restartAt, _ := parseRestartAt(c.RestartAt, DefaultRestartAt)
	restartDone, _ := parseRestartTokens("restart_done", c.RestartDone, DefaultRestartDone)

	return ContextLimits{ContextMax: contextMax, RestartAt: restartAt, RestartDone: restartDone}
}

// DefaultStartMax is start_max's default: how many tokens a fresh Claude session's first request may hold. A setup
// with few skills and plugins starts at 20k to 30k; past 40k something loads into every session that most turns
// never use, and every turn reads it again.
const DefaultStartMax = 40_000

// startFloor is the least start_max: Claude Code's own system prompt and tools take some 15k before anything of the
// crew's.
const startFloor = 10_000

// StartLimit is start_max in tokens: the default when it is not set, 0 when it is off.
func (c *Crew) StartLimit() int {
	// The file was checked on load, so a value that does not parse cannot be here; it reads as the default.
	n, err := parseStartMax(c.StartMax)
	if err != nil {
		return DefaultStartMax
	}

	return n
}

// parseStartMax reads start_max: empty is the default, off is 0, else a token count of at least startFloor.
func parseStartMax(v string) (int, error) {
	switch strings.TrimSpace(v) {
	case "":
		return DefaultStartMax, nil
	case RestartOff:
		return 0, nil
	}

	s := strings.ToLower(strings.TrimSpace(v))
	mult := 1.0

	if num, ok := strings.CutSuffix(s, "k"); ok {
		s, mult = num, 1e3
	}

	f, err := strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64)
	if err != nil || !(f*mult >= startFloor && f*mult <= 1e6) { // NaN fails both
		return 0, fmt.Errorf("start_max %q: a token count from %dk to 1000k, such as 40k, or %s", v, startFloor/1000,
			RestartOff)
	}

	return int(f * mult), nil
}
