// Package peernote reads a note one crew sends another: whether its text says it may carry a crew's data. It reads the text only,
// runs nothing, and has no crew and no clock.
package peernote

import (
	"fmt"
	"regexp"
	"unicode/utf8"
)

// LongAfter is the length, in characters, past which a note counts as one that may carry data: the length past which the receiving
// node stores it in the inbox and types only its head.
const LongAfter = 900

// pathRe is a path on a machine: absolute with two parts at least, or under a home (~/…), standing as a word of its own (a URL's path
// follows a host, not a space, and is not one).
var pathRe = regexp.MustCompile(`(^|[\s"'(\[=:])(~/[^\s"')\]]+|/[A-Za-z0-9._-]+/[^\s"')\]]+)`)

// Content says why a note may carry a crew's data, or "" when nothing in it says so: longer than LongAfter characters, or naming
// a path. It reads the text only; it is the owner's rule made small, not a filter of what the data is.
func Content(body string) string {
	if n := utf8.RuneCountInString(body); n > LongAfter {
		return fmt.Sprintf("%d characters (over %d)", n, LongAfter)
	}

	if m := pathRe.FindStringSubmatch(body); m != nil {
		return "names a path (" + cut(m[2], 60) + ")"
	}

	return ""
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}

	return s
}
