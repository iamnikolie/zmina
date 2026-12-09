package donecheck

import (
	"bytes"
	"fmt"
	"strings"
)

// What a Result keeps of the lines that say what failed (Failing): about FailBytes of them, each cut at LineRunes, at most
// failBlock lines under one failure; a heading line (--- FAIL, a package's FAIL, panic:) still finds room past FailBytes,
// up to failHeads more. With none of them, the last failTail lines of the output stand in.
const (
	FailBytes = 4 << 10
	failHeads = 1 << 10
	failBlock = 12
	failTail  = 10
	// failLineMax is as much of one line as is held while it is written: the rest of a longer one is dropped.
	failLineMax = 4 << 10
)

// failing picks, from the output as it is written, the lines that say what failed, the first ones in their order: a test's
// --- FAIL and the lines it printed under it, a panic and what follows it (a test timeout's running tests, the trace), a
// package's FAIL line, a package that did not build (# pkg) and its errors. Without -v go test prints a test's lines under its
// --- FAIL, up to the next heading; with -v (and as testshard prints a failing shard) between its === RUN and its --- FAIL.
type failing struct {
	part    []byte   // the line being written
	ran     []string // with -v, the first lines printed since the last === line, while no --- ended them
	running bool
	lines   []string
	size    int
	block   int // lines still taken as the current failure's
	dropped int
}

func (f *failing) write(p []byte) {
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			f.hold(p)

			return
		}

		f.hold(p[:i])
		f.end()
		p = p[i+1:]
	}
}

func (f *failing) hold(p []byte) {
	if room := failLineMax - len(f.part); len(p) > room {
		p = p[:max(room, 0)]
	}

	f.part = append(f.part, p...)
}

// end takes the line held, now that it ended.
func (f *failing) end() {
	line := strings.TrimRight(string(f.part), "\r")
	if j := strings.LastIndex(line, "\r"); j >= 0 {
		line = line[j+1:] // a progress line: what it ended as
	}

	f.part = f.part[:0]

	trimmed := strings.TrimLeft(line, " \t")
	if strings.HasPrefix(trimmed, "--- FAIL") {
		for _, l := range f.ran { // with -v, what the test printed before it failed
			f.keep(l, false)
		}
	}

	if isHeading(line, trimmed) {
		f.ran, f.running = f.ran[:0], false
	}

	switch {
	case strings.HasPrefix(trimmed, "--- FAIL"):
		f.keep(line, true)
		f.block = failBlock
	case strings.HasPrefix(line, "panic:"), strings.HasPrefix(line, "# "):
		f.keep(line, true)
		f.block = 2 * failBlock
	case strings.HasPrefix(line, "FAIL\t"), strings.HasPrefix(line, "FAIL "):
		f.keep(line, true)
		f.block = 0
	case strings.HasPrefix(trimmed, "=== "):
		f.block, f.running = 0, true
	case isHeading(line, trimmed):
		f.block = 0
	case strings.TrimSpace(line) == "":
	case f.block > 0:
		f.keep(line, false)
		f.block--
	case f.running && len(f.ran) < failBlock:
		f.ran = append(f.ran, line)
	}
}

// isHeading reports whether a line of go test's or make's output ends what a test printed: a result, a package's line, make's or
// testshard's own.
func isHeading(line, trimmed string) bool {
	return line == "FAIL" || line == "PASS" || strings.HasPrefix(line, "ok ") || strings.HasPrefix(line, "?   ") ||
		strings.HasPrefix(line, "FAIL\t") || strings.HasPrefix(line, "FAIL ") || strings.HasPrefix(line, "panic:") ||
		strings.HasPrefix(line, "# ") || strings.HasPrefix(trimmed, "--- ") || strings.HasPrefix(trimmed, "=== ") ||
		strings.HasPrefix(line, "make: ") || strings.HasPrefix(line, "testshard: ")
}

func (f *failing) keep(line string, heading bool) {
	limit := FailBytes
	if heading {
		limit += failHeads
	}

	if f.size+len(line)+1 > limit {
		f.dropped++

		return
	}

	f.lines = append(f.lines, line)
	f.size += len(line) + 1
}

// summary is the lines kept, as Clean text with none of the secrets' values, each cut to LineRunes; and how many more there
// were. Empty when nothing failed that it knows.
func (f *failing) summary(secrets []string) string {
	if len(f.part) > 0 {
		f.end() // the output ended in the middle of a line
	}

	if len(f.lines) == 0 {
		return ""
	}

	text := strings.Join(f.lines, "\n")
	for _, s := range secrets {
		text = strings.ReplaceAll(text, s, "[redacted]")
	}

	lines := strings.Split(Clean(text), "\n")
	for i, l := range lines {
		lines[i] = clipRunes(l, LineRunes)
	}

	if f.dropped > 0 {
		lines = append(lines, fmt.Sprintf("… %d more lines", f.dropped))
	}

	return strings.Join(lines, "\n")
}

// Failing is what a Result says failed, for a message to the author of the work: the test failures, panics and failing
// packages it printed (Failures), or with none of them the last lines of its output. Empty for a run that printed nothing.
func (r Result) Failing() string {
	if r.Failures != "" {
		return r.Failures
	}

	if r.Output == "" {
		return ""
	}

	lines := strings.Split(r.Output, "\n")

	return strings.Join(lines[max(len(lines)-failTail, 0):], "\n")
}
