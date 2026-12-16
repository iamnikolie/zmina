package cmd

import (
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
)

// The accept rule's batch form (see Typed asks in shadow, A batch, in the skill reference): one typed decided item about an integration branch
// rather than a task, filed by its lander before the merge. zmina reads the branch's head and main at filing and gathers every fact
// on those two commits later, whatever the repository's checkout or main say by then.

// rulesWaitTimeout is how long zmina rules wait waits by default: a pass runs one done_check (30m) after its turn on the machine.
const rulesWaitTimeout = 2 * time.Hour

// rulesWaitTimedOut is zmina rules wait's exit code when the pass did not come in time, apart from 1 (an error).
const rulesWaitTimedOut = 124

// rulesWaitEvery is how often zmina rules wait reads the item again.
var rulesWaitEvery = 5 * time.Second

func (a *app) rulesWaitCommand() *cobra.Command {
	var timeout time.Duration

	c := &cobra.Command{
		Use:   "wait <A-n>",
		Short: "Wait until the rule's pass on a typed item is done; it never says the verdict (exit 124: timed out)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := asks.Normalize(args[0])
			deadline := time.Now().Add(timeout)

			for {
				done, err := a.rulePassDone(id)
				if err != nil {
					return err
				}

				if done {
					fmt.Fprintln(a.Out, id+": the rule's pass is done")

					return nil
				}

				if !time.Now().Before(deadline) {
					return &cli.ExitError{Code: rulesWaitTimedOut, Msg: fmt.Sprintf("zmina rules wait: %s: no pass in %s", id, timeout)}
				}

				select {
				case <-cmd.Context().Done():
					return cmd.Context().Err()
				case <-time.After(rulesWaitEvery):
				}
			}
		},
	}

	c.Flags().DurationVar(&timeout, "timeout", rulesWaitTimeout, "how long to wait")

	return c
}

// rulePassDone reports whether the rule's pass on typed item id is done (its verdict kept, never said here). An item with no rule,
// or of a kind the crew file sets off (no pass runs for it), is an error: nothing would come.
func (a *app) rulePassDone(id string) (bool, error) {
	c, err := a.LoadCrew()
	if err != nil {
		return false, err
	}

	it, err := cli.AskStore(c).Get(id)
	if err != nil {
		return false, err
	}

	switch r := it.Rule; {
	case r == nil:
		return false, fmt.Errorf("%s is no typed item: no rule runs on it", id)
	case r.Gathered():
		return true, nil
	case c.Rules.Mode(r.Kind) == crew.RuleOff:
		return false, fmt.Errorf("%s: rules: %s is off in the crew file: no pass runs on it", id, r.Kind)
	}

	return false, nil
}

var errBranchForm = errors.New("--branch is the batch form of --rule accept: zmina todo decided --rule accept --branch <branch>")
