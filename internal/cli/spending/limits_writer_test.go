package spending

import (
	"strings"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/limits"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLimitsTextShowsTheMarksAndTheHolds(t *testing.T) {
	marks := limits.DefaultThresholds()
	marks.Codex.Hold[limits.WindowWeek] = 97

	r := limits.Report{
		Policy:     limits.DefaultPolicy(),
		Thresholds: &marks,
		Holds: []limits.HoldInfo{{
			Hold:  limits.Hold{Plan: limits.PlanClaude, Window: limits.WindowFiveHour, Reset: limitsNow.Add(42 * time.Minute), Used: 97},
			Roles: []string{"dispatcher", "dev"}, Lines: 14,
		}},
	}

	var out strings.Builder
	require.NoError(t, writeLimits(&out, r, limitsNow))

	assert.Equal(t, `claude   unknown (no status line has drawn the limits yet)
codex    unknown (no Codex rollout with the limits found)
policy   claude: pinned work only from 80%, nothing from 99% · codex: pinned work only from 80%
pace     claude unknown, all work runs · codex unknown, all work runs
marks    claude: warn 75%, checkpoint 90%, hold 5h 97%, 7d off · codex: warn 75%, checkpoint 90%, hold week 97%
hold     claude 5h window at 97%, until 21:40 (2 roles, 14 lines waiting); the owner's own line passes
`, out.String())

	out.Reset()

	off := limits.Thresholds{}
	r.Thresholds, r.Holds = &off, nil
	require.NoError(t, writeLimits(&out, r, limitsNow))
	assert.Contains(t, out.String(), "marks    off\n")
}
