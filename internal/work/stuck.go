package work

import (
	"slices"
	"strings"
	"unicode"
)

// The answers a question about stuck works offers (asks.Ask.Stuck): each work it lists kept, or each dropped. Keep all is its
// recommendation, which a lapse takes.
const (
	StuckKeepAll = "Keep all"
	StuckDropAll = "Drop all"
)

// StuckDrops is what an answer to a question about stuck works drops of the works it lists (W-n ids, as listed). It reads only
// these forms, case, commas and a closing stop aside: "keep all"; "drop all"; "drop all except W-2 W-4" (or "but"); "drop W-3
// W-5" (the rest kept); "keep W-2 drop the rest"; "keep all except W-3" (or "but"); "keep W-2 drop W-3". Any other word ("not",
// "no", "please"), any other order, or an id the question does not list makes the answer one it cannot read, and it drops
// none: the dispatcher reads it and acts. Dropping is not taken back by itself, so a doubtful answer keeps.
func StuckDrops(listed []string, answer string) []string {
	var (
		shape []string
		ids   [][]string
	)

	for _, tok := range strings.FieldsFunc(strings.ToLower(answer), func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == '.' || r == ';'
	}) {
		id, isID := stuckID(tok)

		switch {
		case isID && !slices.Contains(listed, id):
			return nil
		case isID && len(shape) > 0 && shape[len(shape)-1] == "ids":
			ids[len(ids)-1] = append(ids[len(ids)-1], id)
		case isID:
			shape, ids = append(shape, "ids"), append(ids, []string{id})
		case tok == "and" && len(shape) > 0 && shape[len(shape)-1] == "ids":
			// "drop W-1 and W-3": the list goes on.
		default:
			shape = append(shape, tok)
		}
	}

	but := func(named []string) []string {
		var out []string

		for _, id := range listed {
			if !slices.Contains(named, id) {
				out = append(out, id)
			}
		}

		return out
	}

	switch strings.Join(shape, " ") {
	case "drop all":
		return slices.Clone(listed)
	case "drop all except ids", "drop all but ids", "keep ids drop the rest", "keep ids drop rest":
		return but(ids[0])
	case "drop ids", "keep all except ids", "keep all but ids":
		return ids[0]
	case "keep ids drop ids":
		if slices.ContainsFunc(ids[1], func(id string) bool { return slices.Contains(ids[0], id) }) {
			return nil
		}

		return ids[1]
	}

	return nil
}

// stuckID reads a lowered token as a work's id (w-12 -> W-12).
func stuckID(tok string) (string, bool) {
	n, ok := strings.CutPrefix(tok, "w-")
	if !ok || n == "" || strings.ContainsFunc(n, func(r rune) bool { return r < '0' || r > '9' }) {
		return "", false
	}

	return "W-" + n, true
}
