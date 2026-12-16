package cockpit

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/chat"
	"github.com/iamnikolie/zmina/internal/cli/ops/itemview"
	"github.com/iamnikolie/zmina/internal/cockpitstate"
	"github.com/iamnikolie/zmina/internal/shift"
)

// noteCockpitSkew tells a zmina ui that found the cockpit running when that one is of another version.
func (a *area) noteCockpitSkew() {
	if r, ok := cockpitstate.Recorded(); ok && r.Version != a.Version {
		fmt.Fprintln(a.Err, "zmina:", cockpitstate.Skew(r, a.Version))
	}
}

// within is true when path is root or under it.
func within(path, root string) bool {
	if root == string(filepath.Separator) {
		return true
	}

	return path == root || strings.HasPrefix(path, root+string(filepath.Separator))
}

// optionLabels are an item's option OptionLabels as the dialog draws them.
func optionLabels(item chat.QuestionItem) []string {
	out := make([]string, 0, len(item.Options))
	for _, o := range item.Options {
		out = append(out, o.Label)
	}
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// plainCard is the card of an id of the families that have no chain: a line (S-), a reminder or alarm (R-), a lesson
// (LS-), the same lines zmina show prints. The cockpit's /api/items serves it.
func plainCard(s *shift.Shift, id string) board.ItemCard {
	c := board.ItemCard{ID: id}

	var (
		card board.TextCard
		ok   bool
	)

	switch {
	case strings.HasPrefix(id, "LS-"):
		c.Kind = "lesson"
		card, ok = itemview.LessonCard(s, id)
	case strings.HasPrefix(id, "S-"):
		c.Kind = "line"
		card, ok = itemview.LineCard(s, id)
	default:
		c.Kind = "alarm"
		card, ok = itemview.AlarmCard(s, id)
	}

	if !ok {
		return board.ItemCard{ID: id}
	}

	c.Found, c.Plain = true, &card

	return c
}
