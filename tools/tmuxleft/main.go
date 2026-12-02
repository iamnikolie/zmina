// Command tmuxleft lists the tmux servers zmina's tests left running: make tmux-left. It finds every tmux process by
// the unix socket it holds open (lsof, on macOS and Linux alike), never by its command line, and keeps those whose
// socket is a test's: a label (the socket's name) a test gives its server — zmina-t<n> and zmina-mv<n> (package
// cmd's crews), zmina-test-*, zmina-term-test-*, testturn-* — or a socket in a /tmp/zt* dir (testtmux's sandboxes,
// and the per-test dirs of older runs).
//
// Each is a line of label, pid, age (ps's etime) and socket dir. Nothing found: no output, exit 0. Servers found: exit
// 1. The servers could not be listed: exit 2.
package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// testLabel is a socket name a test gives its tmux server.
var testLabel = regexp.MustCompile(`^(zmina-t[0-9]|zmina-mv[0-9]|zmina-test-|zmina-term-test-|testturn-)`)

// sandboxDir is a socket dir under a test's /tmp/zt* dir; macOS names /tmp by its real path, /private/tmp.
var sandboxDir = regexp.MustCompile(`^(/private)?/tmp/zt[^/]*/`)

// server is a tmux process holding a test's socket.
type server struct {
	label, dir string
	pid        int
}

func main() {
	os.Exit(run(os.Stdout, os.Stderr))
}

func run(stdout, stderr io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// -a: a tmux process (-c tmux, a prefix: Linux's server is "tmux: server") and a unix socket (-U), both.
	out, err := exec.CommandContext(ctx, "lsof", "-w", "-a", "-c", "tmux", "-U", "-F", "pn").Output()
	if err != nil {
		// lsof exits 1 when it lists nothing.
		var exit *exec.ExitError
		if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != 1 {
			fmt.Fprintln(stderr, "tmuxleft: lsof:", err)

			return 2
		}
	}

	left := parse(out)
	if len(left) == 0 {
		return 0
	}

	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "LABEL\tPID\tAGE\tSOCKET DIR")

	for _, s := range left {
		fmt.Fprintf(w, "%s\t%d\t%s\t%s\n", s.label, s.pid, age(ctx, s.pid), s.dir)
	}

	_ = w.Flush()

	return 1
}

// parse reads lsof's -F pn output and returns the test servers in it, each pid once, in lsof's order.
func parse(out []byte) []server {
	var (
		found []server
		seen  = map[int]bool{}
		pid   int
	)

	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}

		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
		case 'n':
			// Linux's lsof follows the path with " type=STREAM"; a connected socket without a path is "->0x…".
			name, _, _ := strings.Cut(line[1:], " type=")
			if pid <= 0 || seen[pid] || !strings.HasPrefix(name, "/") {
				continue
			}

			label := filepath.Base(name)
			if !testLabel.MatchString(label) && !sandboxDir.MatchString(name) {
				continue
			}

			seen[pid] = true
			found = append(found, server{label: label, dir: filepath.Dir(name), pid: pid})
		}
	}

	return found
}

// age is how long the process has run, as ps says it ([[dd-]hh:]mm:ss), or ? when ps cannot tell.
func age(ctx context.Context, pid int) string {
	out, err := exec.CommandContext(ctx, "ps", "-o", "etime=", "-p", strconv.Itoa(pid)).Output()
	if s := strings.TrimSpace(string(out)); err == nil && s != "" {
		return s
	}

	return "?"
}
