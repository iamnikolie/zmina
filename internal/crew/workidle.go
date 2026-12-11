package crew

import (
	"fmt"
	"strings"
	"time"
)

// The work_idle_after key: how long an open work may sit idle — no step at work or waiting, no part open, nothing waited on —
// before the dispatcher hears of it, once for each idle stretch. A span (2h, 1d), or off. Absent: DefaultWorkIdleAfter.
const (
	WorkIdleOff          = "off"
	DefaultWorkIdleAfter = 2 * time.Hour
)

// WorkIdleSpan is how long a work may sit idle before the dispatcher hears of it; 0 when the key is off.
func (c *Crew) WorkIdleSpan() time.Duration {
	v := strings.TrimSpace(c.WorkIdleAfter)
	if v == WorkIdleOff {
		return 0
	}

	return spanOr(v, DefaultWorkIdleAfter)
}

func checkWorkIdle(v string) error {
	v = strings.TrimSpace(v)
	if v == "" || v == WorkIdleOff {
		return nil
	}

	if d, err := ParseSpan(v); err != nil || d <= 0 {
		return fmt.Errorf("work_idle_after %q: a span such as 2h or 1d, or %s", v, WorkIdleOff)
	}

	return nil
}
