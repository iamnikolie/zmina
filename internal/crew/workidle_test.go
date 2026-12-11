package crew

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestWorkIdleSpan(t *testing.T) {
	for in, want := range map[string]time.Duration{"": DefaultWorkIdleAfter, "off": 0, " 1d ": 24 * time.Hour, "30m": 30 * time.Minute} {
		assert.Equal(t, want, (&Crew{WorkIdleAfter: in}).WorkIdleSpan(), in)
		assert.NoError(t, checkWorkIdle(in), in)
	}

	for _, bad := range []string{"soon", "0h", "-2h"} {
		assert.ErrorContains(t, checkWorkIdle(bad), "work_idle_after", bad)
	}
}
