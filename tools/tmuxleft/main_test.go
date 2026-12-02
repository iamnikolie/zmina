package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseKeepsTheTestsServersOnly(t *testing.T) {
	// macOS: the path alone, /tmp by its real path; a connected socket without one.
	darwin := "p101\nf6\nn/private/tmp/tmux-501/zmina-acme\n" +
		"p102\nf6\nn/private/tmp/zt123/tmux-501/zmina-t42\nf7\nn->0x1234\n" +
		"p103\nf6\nn/private/tmp/tmux-501/zmina-test-abc\n" +
		"p104\nf6\nn/private/tmp/zt9/d77/tmux-501/zmina-alpha\n" +
		"p105\nf6\nn/private/tmp/tmux-501/zmina-team\n" +
		"p106\nf6\nn->0xabcd\n"
	// Linux: the path followed by the socket's type; a server holding its socket twice.
	linux := "p201\nf6\nn/tmp/tmux-1000/zmina-term-test-17 type=STREAM\nf7\nn/tmp/tmux-1000/zmina-term-test-17 type=STREAM\n" +
		"p202\nf6\nn/tmp/tmux-1000/testturn-x1 type=STREAM\n" +
		"p203\nf6\nn/tmp/tmux-1000/zmina-mv7 type=STREAM\n" +
		"p204\nf6\nn/tmp/tmux-1000/default type=STREAM\n" +
		"p205\nf6\nn/home/alex/zt1/tmux-1000/zmina-acme type=STREAM\n"

	require.Equal(t, []server{
		{label: "zmina-t42", dir: "/private/tmp/zt123/tmux-501", pid: 102},
		{label: "zmina-test-abc", dir: "/private/tmp/tmux-501", pid: 103},
		{label: "zmina-alpha", dir: "/private/tmp/zt9/d77/tmux-501", pid: 104},
	}, parse([]byte(darwin)))

	require.Equal(t, []server{
		{label: "zmina-term-test-17", dir: "/tmp/tmux-1000", pid: 201},
		{label: "testturn-x1", dir: "/tmp/tmux-1000", pid: 202},
		{label: "zmina-mv7", dir: "/tmp/tmux-1000", pid: 203},
	}, parse([]byte(linux)))

	require.Empty(t, parse(nil))
}
