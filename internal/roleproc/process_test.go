package roleproc

import (
	"testing"

	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/stretchr/testify/assert"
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

func TestLsofCwds(t *testing.T) {
	raw := "p5002\nfcwd\nn/home/alex/work/T-1\np5003\nfcwd\nn/home/alex/work/T-2\np5004\n"
	assert.Equal(t, map[int]string{5002: "/home/alex/work/T-1", 5003: "/home/alex/work/T-2"}, lsofCwds(raw))
	assert.Empty(t, lsofCwds(""))
}
