package work

import (
	"strings"
	"unicode"
)

// The answers a question about stuck works offers (asks.Ask.Stuck): each work it lists kept, or each dropped. Keep all is its
// recommendation, which a lapse takes.
const (
	StuckKeepAll = "Keep all"
	StuckDropAll = "Drop all"
)

// StuckDrops is what an answer to a question about stuck works drops of the works it lists (W-n ids, as listed): "drop all";
// "drop all except W-2 W-4"; "drop W-3 W-5" (the rest kept); "keep W-2, drop W-3"; "keep all but W-3". Ids it does not list
// are left alone, and any other answer (keep all, words it cannot read) drops none: the dispatcher reads it and acts.
func StuckDrops(listed []string, answer string) []string {
	verb, flip, all := "", false, false
	drop, keep := map[string]bool{}, map[string]bool{}

	for _, tok := range strings.FieldsFunc(strings.ToLower(answer), func(r rune) bool {
		return r != '-' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		switch tok {
		case "drop", "keep":
			verb, flip = tok, false
		case "all", "rest":
			all = all || verb == "drop" && !flip
		case "except", "but":
			flip = true
		default:
			id, ok := stuckID(tok)
			if !ok || verb == "" {
				continue
			}

			if (verb == "drop") != flip {
				drop[id] = true
			} else {
				keep[id] = true
			}
		}
	}

	var out []string

	for _, id := range listed {
		if !keep[id] && (all || drop[id]) {
			out = append(out, id)
		}
	}

	return out
}

// stuckID reads a lowered token as a work's id (w-12 -> W-12).
func stuckID(tok string) (string, bool) {
	n, ok := strings.CutPrefix(tok, "w-")
	if !ok || n == "" || strings.ContainsFunc(n, func(r rune) bool { return r < '0' || r > '9' }) {
		return "", false
	}

	return "W-" + n, true
}
