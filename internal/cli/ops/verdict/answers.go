// Package verdict applies owner and plugin decisions to pending questions and rule checks.
package verdict

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/todolist"
	"github.com/iamnikolie/zmina/internal/txt"
)

// PluginVoice is the plugin an answer is given through (--by): empty when none is named. The name must be a plugin of the
// crew file and ZMINA_PLUGIN must say it too, which the plugin's own run does: so an answer is never taken for a plugin's by
// a mistake. ZMINA_PLUGIN is no proof of who is speaking: any process can set it. So the run must also be one ownerHand
// passes: no role, and no Codex session a crew of the node could own (a seat's tool that sets ZMINA_PLUGIN itself is refused,
// over whichever crew it works); a plugin's own run, from the ticker or a plain terminal, carries neither. A plugin is trusted
// with the owner's voice and must itself check who is talking to it.
func PluginVoice(a *cli.App, s *shift.Shift, by string) (string, error) {
	by = strings.TrimSpace(by)
	if by == "" {
		return "", nil
	}

	if _, ok := s.Crew.PluginNamed(by); !ok {
		return "", fmt.Errorf("--by %s: the crew file has no plugin of that name", by)
	}

	if os.Getenv("ZMINA_PLUGIN") != by {
		return "", fmt.Errorf("--by %s: only a plugin's own run answers in its voice; ZMINA_PLUGIN=%s is not set", by, by)
	}

	// A role is never a plugin: whatever a role's environment says, it does not speak with the owner's voice.
	if role := os.Getenv("ZMINA_ROLE"); role != "" {
		return "", fmt.Errorf("--by %s: a role (%s) does not answer in a plugin's voice", by, role)
	}

	if err := a.OwnerHandIn(s, "an answer in plugin "+by+"'s voice"); err != nil {
		return "", fmt.Errorf("--by %s: %w", by, err)
	}

	return by, nil
}

// LiftAsk puts an open ask addressed to a role on the owner's list: its addressee lifts it, or the owner's own hand. The ask keeps
// its id, class and words; a look's shelf counts from the lift (Looked), so it waits its whole shelf on him. The asker is told when
// it is up.
func LiftAsk(a *cli.App, s *shift.Shift, id string) (string, error) {
	store := cli.AskStore(s.Crew)

	ask, err := store.Get(id)
	if err != nil {
		return "", err
	}

	to := ask.Addressee()

	switch {
	case !ask.Open():
		return "", fmt.Errorf("%s is %s already", ask.ID, ask.State)
	case to == "":
		return "", fmt.Errorf("%s is on the owner's list already", ask.ID)
	case todoflow.BaseRole(s.Crew.Canonical(s.By)) != to:
		if err := a.OwnerHandIn(s, "todo lift of a question addressed to "+to); err != nil {
			return "", errors.Join(fmt.Errorf("%s is addressed to %s: %s lifts it, or the owner", ask.ID, to, to), err)
		}
	}

	ask.To = ""

	if ask.Looks() {
		ask.Looked = s.Now()
	}

	ask.Updated = s.Now()
	if err := store.Put(ask); err != nil {
		return "", err
	}

	s.Log(s.By, "lifted", ask.Task, ask.ID+": from "+to+"'s list to the owner's — "+txt.Clip(ask.Text, 120))

	out := ask.ID + " · lifted to the owner"

	if asker := todoflow.AskerOf(s, ask, s.By); asker != "" && todoflow.AskerUp(s, asker) {
		line := "[zmina] Your lead " + to + " lifted your " + ask.ID + " («" + todoflow.Quoted(ask.Text, todoflow.TurnHeadMax) +
			"») to the owner: his answer comes to you when he gives it."
		if todoflow.QueueAsker(s, asker, ask, line) {
			out += " · told " + asker

			s.Deliver()
		}
	}

	return out, nil
}

// OpenAsks are the asks that wait on the owner: decisions and checks, not what a role decided or a task waiting.
func OpenAsks(items []todolist.Item) []todolist.Item {
	var out []todolist.Item

	for _, it := range items {
		if it.Waits() && (it.Kind == string(asks.Decision) || it.Kind == string(asks.Check)) {
			out = append(out, it)
		}
	}

	return out
}
