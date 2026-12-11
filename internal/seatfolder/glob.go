package seatfolder

import (
	"path"
	"strings"
)

// Match says whether rel, a path relative to the folder with '/' between its segments, matches glob g: each segment of g is a
// path.Match pattern of one segment, and "**" stands for any number of segments, none included. A folder that matches is left
// out whole.
func Match(g, rel string) bool {
	return match(strings.Split(g, "/"), strings.Split(rel, "/"))
}

func match(pat, segs []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			// "**" takes none, one or more segments.
			for i := 0; i <= len(segs); i++ {
				if match(pat[1:], segs[i:]) {
					return true
				}
			}

			return false
		}

		if len(segs) == 0 {
			return false
		}

		ok, err := path.Match(pat[0], segs[0])
		if err != nil || !ok {
			return false
		}

		pat, segs = pat[1:], segs[1:]
	}

	return len(segs) == 0
}

// skipped is the first of globs rel, or a folder rel is in, matches; "" when none does. A folder a glob names is left out
// whole, on both sides: what is under it is neither published nor brought here, nor removed.
func skipped(globs []string, rel string) string {
	segs := strings.Split(rel, "/")

	for i := 1; i <= len(segs); i++ {
		p := strings.Join(segs[:i], "/")

		for _, g := range globs {
			if Match(g, p) {
				return g
			}
		}
	}

	return ""
}

// hidden reports whether any segment of rel starts with '.': the folder's own dotfiles and dot folders are never carried.
func hidden(rel string) bool {
	for _, s := range strings.Split(rel, "/") {
		if strings.HasPrefix(s, ".") {
			return true
		}
	}

	return false
}

// conflictName reports whether rel's name is a conflict copy's (this sync's name.conflict-<node>-<time>.ext, or home's
// name.conflict-<op_id>): a conflict copy is never published back, nor brought here.
func conflictName(rel string) bool {
	return strings.Contains(path.Base(rel), ".conflict-")
}
