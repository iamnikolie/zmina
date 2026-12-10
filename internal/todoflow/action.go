package todoflow

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/shift"
)

// ActionDiff is the difference an action ask shows: the file on the node against this node's, made plain as crew push prints it.
// Its names are the ask's own, so the same files always give the same diff. whole says it is the whole difference as the files
// hold it, and fits a plugin's event: diffed line by line (not the note that the two are too different), both files valid UTF-8
// with no character that making it plain drops or a terminal would act on, no session tag in it, at most plugin.DiffMax
// characters. Only a whole diff is offered a plugin's yes.
func ActionDiff(node, key string, there, here []byte) (diff string, whole bool) {
	raw, lineByLine := crew.UnifiedDiffWhole(there, here, node+"/"+key+" crew.yaml", "this node's crew.yaml")
	diff = mesh.PlainText(raw)

	whole = lineByLine && diff != "" && faithful(there) && faithful(here) && diff == raw && shift.MaskTags(diff) == diff &&
		utf8.RuneCountInString(diff) <= plugin.DiffMax

	return diff, whole
}

// faithful reports whether a file shows as it is: valid UTF-8, and nothing in it that making it plain would drop or change.
func faithful(raw []byte) bool {
	return utf8.Valid(raw) && mesh.PlainText(string(raw)) == string(raw)
}

// CloseAction closes an action ask as yes, with what came of it.
func CloseAction(store *asks.Store, ask asks.Ask, answer, by string, s *shift.Shift) (asks.Ask, error) {
	act := ask.Action

	closed, err := store.CloseBy(ask.ID, asks.Yes, answer, by, s.Now())
	if err != nil {
		return closed, err
	}

	closed.Action = act

	return closed, store.Put(closed)
}

// ActionDone is the trail of a yes to an action: the event, the dispatcher's note (a refusal says how to ask again, with the
// diff as it is now), the task it is about marked answered.
func ActionDone(s *shift.Shift, id string, act asks.Action, via, taskID, result string) error {
	s.Log("hand", "crew-push", taskID, fmt.Sprintf("%s %s", id, result))

	note := fmt.Sprintf("%s · yes: crew push %s: %s", id, act.Node, result)
	if !strings.HasPrefix(result, "pushed") {
		note += "; a new ask shows the diff as it is now: zmina todo add --action crew-push " + act.Node
	}

	note += " (answered through plugin " + via + ")"

	if _, err := s.Note("hand", note, false); err != nil {
		return err
	}

	if err := MarkTaskAnswered(s, id, "hand", via); err != nil {
		return err
	}

	s.Deliver()

	return nil
}
