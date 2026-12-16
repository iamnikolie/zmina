package messaging

import (
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli/ops/hookinput"
	"github.com/stretchr/testify/assert"
)

func TestHookSource(t *testing.T) {
	assert.Equal(t, "compact", hookinput.Decode(strings.NewReader(`{"session_id":"x","source":"compact"}`)).Source)
	assert.True(t, trimmed(hookinput.Decode(strings.NewReader(`{"source":"clear"}`)).Source))
	assert.False(t, trimmed(hookinput.Decode(strings.NewReader(`{"source":"startup"}`)).Source), "a start's boot line is there")
	assert.False(t, trimmed(hookinput.Decode(strings.NewReader(`{"source":"resume"}`)).Source))
	assert.Empty(t, hookinput.Decode(strings.NewReader("")).Source, "run by hand")
	assert.Empty(t, hookinput.Decode(strings.NewReader("not json")).Source)
}
