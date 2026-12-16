package messaging

import (
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/stretchr/testify/assert"
)

func TestHookSource(t *testing.T) {
	assert.Equal(t, "compact", cli.ReadHook(strings.NewReader(`{"session_id":"x","source":"compact"}`)).Source)
	assert.True(t, trimmed(cli.ReadHook(strings.NewReader(`{"source":"clear"}`)).Source))
	assert.False(t, trimmed(cli.ReadHook(strings.NewReader(`{"source":"startup"}`)).Source), "a start's boot line is there")
	assert.False(t, trimmed(cli.ReadHook(strings.NewReader(`{"source":"resume"}`)).Source))
	assert.Empty(t, cli.ReadHook(strings.NewReader("")).Source, "run by hand")
	assert.Empty(t, cli.ReadHook(strings.NewReader("not json")).Source)
}
