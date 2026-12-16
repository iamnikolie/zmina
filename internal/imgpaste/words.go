package imgpaste

import (
	"bytes"
	"path/filepath"
	"strings"
)

// imageExts are the file name endings of the images a role's Claude Code reads.
var imageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

// ImageExt is the lower-case extension (with its dot) of an image file name this package carries, else "".
func ImageExt(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if imageExts[ext] {
		return ext
	}

	return ""
}

// word is one blank-separated word of a text as a shell would read it: where it lies in the text, and what it says
// once its quotes and backslashes are taken out.
type word struct {
	start, end int
	value      string
}

// isBlank is what separates the words of a paste.
func isBlank(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// scanPaths returns the words of b that read as the path of an image: absolute (or under ~/), ending in an image
// extension, quoted or backslash-escaped as a terminal writes a dropped file's path. Nothing else is read as a path.
func scanPaths(b []byte) []word {
	var ws []word

	for i := 0; i < len(b); {
		if isBlank(b[i]) {
			i++

			continue
		}

		// A word that cannot start a path is skipped to its end, quotes and all: only a word's first byte tells.
		if c := b[i]; c != '/' && c != '~' && c != '\'' && c != '"' {
			i = blankAfter(b, i)

			continue
		}

		w, ok := readWord(b, i)
		i = w.end

		if ok && (strings.HasPrefix(w.value, "/") || strings.HasPrefix(w.value, "~/")) && ImageExt(w.value) != "" {
			ws = append(ws, w)
		}
	}

	return ws
}

// readWord reads the word that starts at b[i]: a backslash makes the next byte literal, single quotes keep everything
// up to the next one, double quotes keep everything but \" \\ \$ and \`. ok is false for a quote that never closes:
// the word is then what runs to the next blank, and is none to read.
func readWord(b []byte, i int) (word, bool) {
	var val []byte

	j := i

loop:
	for j < len(b) {
		switch c := b[j]; {
		case isBlank(c):
			break loop
		case c == '\\' && j+1 < len(b):
			val = append(val, b[j+1])
			j += 2
		case c == '\'':
			k := bytes.IndexByte(b[j+1:], '\'')
			if k < 0 {
				return word{start: i, end: blankAfter(b, i)}, false
			}

			val = append(val, b[j+1:j+1+k]...)
			j += k + 2
		case c == '"':
			j++

			closed := false

			for j < len(b) && !closed {
				switch {
				case b[j] == '"':
					closed = true
					j++
				case b[j] == '\\' && j+1 < len(b) && strings.IndexByte("\"\\$`", b[j+1]) >= 0:
					val = append(val, b[j+1])
					j += 2
				default:
					val = append(val, b[j])
					j++
				}
			}

			if !closed {
				return word{start: i, end: blankAfter(b, i)}, false
			}
		default:
			val = append(val, c)
			j++
		}
	}

	return word{start: i, end: j, value: string(val)}, true
}

// blankAfter is the index of the first blank of b from i on, or its length.
func blankAfter(b []byte, i int) int {
	for i < len(b) && !isBlank(b[i]) {
		i++
	}

	return i
}

// shellSpecial is what a terminal escapes with a backslash when it types a file's path: the set cmux uses.
const shellSpecial = "\\ ()[]{}<>\"'`!#$&;|*?~\t"

// Quote is path as it goes into the input line: each shell-special byte behind a backslash, the way a terminal types
// the path of a dropped file, so a path with a blank stays one word. A path with a line break is single-quoted.
func Quote(path string) string {
	if strings.ContainsAny(path, "\r\n") {
		return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
	}

	var b strings.Builder

	for i := 0; i < len(path); i++ {
		if strings.IndexByte(shellSpecial, path[i]) >= 0 {
			b.WriteByte('\\')
		}

		b.WriteByte(path[i])
	}

	return b.String()
}
