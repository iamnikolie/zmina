package rule

import (
	"strconv"
	"strings"
)

// Side is which side of a diff a file's text is asked of: Old (before the change) or New (after it).
type Side int

const (
	Old Side = iota
	New
)

// Changes reads a unified diff (git diff --unified=0, renames found, paths unquoted) into the changes the accept rule judges:
// each file's path and old path, the text of every line added or removed, and for a Markdown file the heading chain of every
// section a changed line falls under. text gives a file's whole text on one side of the diff; a Markdown file whose text it
// cannot give keeps no headings, which the rule takes as sections not known.
func Changes(unified string, text func(side Side, path string) (string, bool)) []Change {
	var (
		out []Change
		cur *fileDiff
	)

	flush := func() {
		if cur != nil {
			out = append(out, cur.change(text))
		}
	}

	var oldLine, newLine int

	for _, l := range strings.Split(unified, "\n") {
		switch {
		case strings.HasPrefix(l, "diff --git "):
			flush()

			cur = &fileDiff{}
			cur.oldPath, cur.newPath = gitPaths(strings.TrimPrefix(l, "diff --git "))
		case cur == nil:
			continue
		case strings.HasPrefix(l, "@@"):
			oldLine, newLine = hunkStarts(l)
			cur.inHunk = true
		case !cur.inHunk:
			cur.header(l)
		case strings.HasPrefix(l, "-"):
			cur.lines = append(cur.lines, l[1:])
			cur.oldAt = append(cur.oldAt, oldLine)
			oldLine++
		case strings.HasPrefix(l, "+"):
			cur.lines = append(cur.lines, l[1:])
			cur.newAt = append(cur.newAt, newLine)
			newLine++
		}
	}

	flush()

	return out
}

// fileDiff is one file's part of a diff while it is read.
type fileDiff struct {
	oldPath, newPath string
	inHunk           bool
	lines            []string
	// oldAt and newAt are the line numbers (from 1) of every removed and added line, on their side.
	oldAt, newAt []int
}

// header reads a line of the file's header: the --- and +++ paths (/dev/null for a file made or deleted) and a rename's.
func (f *fileDiff) header(l string) {
	switch {
	case strings.HasPrefix(l, "rename from "):
		f.oldPath = strings.TrimPrefix(l, "rename from ")
	case strings.HasPrefix(l, "rename to "):
		f.newPath = strings.TrimPrefix(l, "rename to ")
	case strings.HasPrefix(l, "--- "):
		f.oldPath = diffPath(strings.TrimPrefix(l, "--- "), "a/")
	case strings.HasPrefix(l, "+++ "):
		f.newPath = diffPath(strings.TrimPrefix(l, "+++ "), "b/")
	}
}

// change is the file as the rule takes it: the new path (the old one for a deleted file), the old path when it differs.
func (f *fileDiff) change(text func(Side, string) (string, bool)) Change {
	c := Change{Path: f.newPath, Lines: f.lines}
	if c.Path == "" {
		c.Path = f.oldPath
	} else if f.oldPath != "" && f.oldPath != f.newPath {
		c.OldPath = f.oldPath
	}

	if text == nil || (!markdown(c.Path) && !markdown(c.OldPath)) {
		return c
	}

	seen := map[string]bool{}
	add := func(side Side, path string, at []int) bool {
		if len(at) == 0 {
			return true
		}

		body, ok := text(side, path)
		if !ok {
			return false
		}

		chains := headingChains(body)

		for _, n := range at {
			// A line removed at the end of a hunk, or added past the last line read, falls under the last heading.
			i := min(max(n-1, 0), len(chains)-1)
			if i < 0 {
				continue
			}

			for _, h := range chains[i] {
				if !seen[h] {
					seen[h] = true
					c.Headings = append(c.Headings, h)
				}
			}
		}

		return true
	}

	oldPath := f.oldPath
	if oldPath == "" {
		oldPath = f.newPath
	}

	if !add(Old, oldPath, f.oldAt) || !add(New, f.newPath, f.newAt) {
		c.Headings = nil
	}

	return c
}

// headingChains is, for every line of a Markdown text, the headings it falls under, outer first, each without its #s. A line in
// a fenced code block is no heading.
func headingChains(body string) [][]string {
	lines := strings.Split(body, "\n")
	out := make([][]string, len(lines))

	var (
		chain []string
		// levels is the level of each heading in chain.
		levels []int
		fence  string
	)

	for i, l := range lines {
		t := strings.TrimLeft(l, " ")

		switch {
		case fence != "":
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
		case strings.HasPrefix(t, "```"):
			fence = "```"
		case strings.HasPrefix(t, "~~~"):
			fence = "~~~"
		case len(l)-len(t) < 4:
			if level, text := atxHeading(t); level > 0 {
				for len(levels) > 0 && levels[len(levels)-1] >= level {
					chain, levels = chain[:len(chain)-1], levels[:len(levels)-1]
				}

				chain = append(append([]string(nil), chain...), text)
				levels = append(levels, level)
			}
		}

		out[i] = chain
	}

	return out
}

// atxHeading is a line's heading level (1 to 6) and text when it is a # heading; 0 when it is not.
func atxHeading(l string) (int, string) {
	n := 0
	for n < len(l) && l[n] == '#' {
		n++
	}

	if n == 0 || n > 6 || n < len(l) && l[n] != ' ' && l[n] != '\t' {
		return 0, ""
	}

	text := strings.TrimSpace(l[n:])
	text = strings.TrimSpace(strings.TrimRight(text, "#"))

	return n, text
}

// hunkStarts reads a hunk's header, @@ -a[,b] +c[,d] @@: the line the old side starts at and the new one. A side of zero lines
// (a pure addition or removal) names the line before it, so the next is one past.
func hunkStarts(h string) (oldLine, newLine int) {
	f := strings.Fields(h)
	if len(f) < 3 {
		return 1, 1
	}

	start := func(s string) int {
		s = s[1:]
		count := 1

		if a, b, ok := strings.Cut(s, ","); ok {
			s = a
			count, _ = strconv.Atoi(b)
		}

		n, _ := strconv.Atoi(s)
		if count == 0 {
			n++
		}

		return n
	}

	return start(f[1]), start(f[2])
}

// gitPaths reads the paths of a diff --git line: a/<old> b/<new>. A path with a space in it makes the split a guess; the ---,
// +++ and rename lines that follow say it for certain.
func gitPaths(s string) (string, string) {
	if i := strings.Index(s, " b/"); strings.HasPrefix(s, "a/") && i > 0 {
		return s[2:i], s[i+3:]
	}

	return "", ""
}

// diffPath is a --- or +++ line's path without its a/ or b/; empty for /dev/null.
func diffPath(s, prefix string) string {
	s, _, _ = strings.Cut(s, "\t")
	if s == "/dev/null" {
		return ""
	}

	return strings.TrimPrefix(s, prefix)
}

func markdown(p string) bool {
	return strings.HasSuffix(p, ".md") || strings.HasSuffix(p, ".markdown")
}
