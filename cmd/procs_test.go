package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/shift"
)

func TestParseProcs(t *testing.T) {
	out := "    1     0 /sbin/launchd\n" +
		" 5002  5001 /bin/bash /home/alex/.zmina/bin/remote-verify  verify-changed BASE=abc\n" +
		"  bad  line here\n" +
		"  77\n"

	assert.Equal(t, []shift.Proc{
		{PID: 1, PPID: 0, Args: "/sbin/launchd"},
		{PID: 5002, PPID: 5001, Args: "/bin/bash /home/alex/.zmina/bin/remote-verify verify-changed BASE=abc"},
	}, parseProcs(out))
}

func TestLsofName(t *testing.T) {
	name, err := lsofName("p5002\nfcwd\nn/home/alex/work/T-1\n")
	require.NoError(t, err)
	assert.Equal(t, "/home/alex/work/T-1", name)

	_, err = lsofName("p5002\n")
	assert.Error(t, err)
}
