package cmd

import (
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestModuleVersion(t *testing.T) {
	installed := &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3", Sum: "h1:x"}}
	checkout := &debug.BuildInfo{Main: debug.Module{Version: "v1.2.4-0.20310112-abc+dirty"}}

	assert.Equal(t, "1.2.3", moduleVersion("dev", installed))
	assert.Equal(t, "9.9.9", moduleVersion("9.9.9", installed), "a stamped release keeps its stamp")
	assert.Equal(t, "dev", moduleVersion("dev", checkout))
}
