package cmd

import (
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/reference"
	"github.com/stretchr/testify/require"
)

func TestSkillPrimaryTaskWorkflowUsesPacketsAcceptanceAndCheckpoints(t *testing.T) {
	for _, prefix := range []string{"| `zmina up <role> [--as N] --task", "| `zmina later take <id> <role> --resume`"} {
		var row string
		for _, line := range strings.Split(reference.Skill, "\n") {
			if strings.HasPrefix(line, prefix) {
				row = line
				break
			}
		}
		require.NotEmpty(t, row)
		require.Contains(t, row, "handoff packet", "primary command reference must describe the file handoff")
		require.Contains(t, row, "task accept", "primary command reference must require explicit acceptance")
	}
	start := strings.Index(reference.Skill, "   **Release**:")
	require.NotEqual(t, -1, start)
	end := strings.Index(reference.Skill[start:], "5. Watches")
	require.Positive(t, end)
	release := reference.Skill[start : start+end]
	require.Contains(t, release, "task checkpoint")
	require.Contains(t, release, "task park")
	require.Contains(t, release, "incomplete")
	require.NotContains(t, release, "write what remains in one or two lines")
	require.NotContains(t, reference.Skill, "[zmina T-14] <asked>")
	require.NotContains(t, reference.Skill, "[zmina T-61] back from L-15: <text>")
}
