package checkup

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/retention"
)

// retentionBeat is the ticker's daily pass: finished work older than the crew's retention span (30 days, or the key's
// days) is moved to archive/retention/<yyyy-mm>/, tick.log and courier.log are cut to their tails and old meter
// lines are archived. It runs after the beat's locked phases and holds no state lock; the lock it takes is its own
// file's. It fails nothing: a problem is a line in the beat's output, and the next pass is tomorrow's.
func (a *area) retentionBeat(now time.Time) {
	path := a.CrewPath()
	if !retention.ReadStamp(filepath.Dir(path)).Due(now) {
		return
	}

	c, err := crew.Load(path)
	if err != nil || !c.RetentionOn() {
		return
	}

	lines, err := retention.Run(c, now, "ticker", false, false)
	if err != nil && !errors.Is(err, retention.ErrBusy) {
		lines = append(lines, "retention: "+err.Error())
	}

	a.PrintTick(lines)
}

func (a *area) retentionCommand() *cobra.Command {
	var dry bool

	c := &cobra.Command{
		Use:   "retention",
		Short: "Move finished work older than the retention span to archive/, as the ticker does once a day (--dry-run lists it)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			lines, err := retention.Run(c, time.Now(), a.Actor(), true, dry)
			for _, l := range lines {
				fmt.Fprintln(a.Out, l)
			}

			return err
		},
	}

	c.Flags().BoolVar(&dry, "dry-run", false, "list what would be moved and move nothing")

	return c
}
