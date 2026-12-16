package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
)

func (a *app) todoLiftCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "lift <id>",
		Short: "Put a question addressed to you (a worker's, asked of its lead) on the owner's list",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// A worker's question kept on another node is lifted there, to the owner's list of that node (lead_across.go).
			ref, far, err := a.farID(args[0], "A-")

			switch {
			case err != nil:
				return err
			case far && !ref.here:
				return a.replyAcross(ref, "lift", "")
			case far:
				args[0] = ref.id
			}

			return a.WithState(func(s *shift.Shift) error {
				out, err := a.liftAsk(s, args[0])
				if err != nil {
					return err
				}

				fmt.Fprintln(a.Out, out)

				return nil
			})
		},
	}
}

// liftAsk puts an open ask addressed to a role on the owner's list: its addressee lifts it, or the owner's own hand. The ask keeps
// its id, class and words; a look's shelf counts from the lift (Looked), so it waits its whole shelf on him. The asker is told when
// it is up.
func (a *app) liftAsk(s *shift.Shift, id string) (string, error) {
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
