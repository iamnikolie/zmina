package asking

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
)

// saysTheAsk reports whether an edit (as todo edit names it) changed what the ask says, and not only how it is filed.
func saysTheAsk(change string) bool {
	field, _, _ := strings.Cut(change, " ")

	return slices.Contains([]string{"text", "title", "rec", "options", "reason"}, field)
}

// todoCheckedCommand records that somebody other than the asker compared an open ask with its source. It answers nothing: the ask
// stays the owner's, its class and its lapse as they were.
func (a *area) todoCheckedCommand() *cobra.Command {
	var verdict, evidence string

	c := &cobra.Command{
		Use:   "checked <id> --verdict holds|wrong|unknown --evidence <text>",
		Short: "Say what you found when you compared an open ask with its source (not your own ask); it stays the owner's",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !slices.Contains([]string{asks.FactsHold, asks.FactsWrong, asks.FactsUnknown}, verdict) {
				return errors.New("--verdict is holds (the facts in the ask are so), wrong (they are not) or unknown (the source could not be read)")
			}

			evidence = cli.OneLine(evidence)
			if evidence == "" {
				return errors.New(`a check needs what you read: --evidence "<source: what it says>"`)
			}

			return a.WithState(func(s *shift.Shift) error {
				store := cli.AskStore(s.Crew)

				ask, err := store.Get(args[0])
				if err != nil {
					return err
				}

				if !ask.Open() {
					return fmt.Errorf("%s is already %s", ask.ID, ask.State)
				}

				if ask.Kind == asks.Decided {
					return fmt.Errorf("%s is a decision already taken, not a question: nothing to check before the owner answers", ask.ID)
				}

				if s.By == ask.By || s.By == ask.Role {
					return fmt.Errorf("%s is %s's own ask: another role checks it", ask.ID, s.By)
				}

				ask.Checked = &asks.Checked{Verdict: verdict, Evidence: evidence, By: s.By, At: s.Now()}
				if err := store.Put(ask); err != nil {
					return err
				}

				s.Log(s.By, "checked", ask.Task, ask.ID+" "+verdict+": "+evidence)
				fmt.Fprintf(a.Out, "%s · checked: %s\n", ask.ID, verdict)

				return nil
			})
		},
	}

	c.Flags().StringVar(&verdict, "verdict", "", "holds, wrong or unknown")
	c.Flags().StringVar(&evidence, "evidence", "", "the source you read and what it says, in one line")

	return c
}
