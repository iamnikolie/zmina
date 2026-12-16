package spending

import (
	"fmt"
	"sort"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewline"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

func init() { commands.Add(cli.GroupSetup, build((*area).reportCommand)) }

func (a *area) reportCommand() *cobra.Command {
	var key string
	// An old name: zmina send dispatcher --key records the report. Its ls and drop have no new name yet.
	c := &cobra.Command{Use: "report <text...> --key <stable-key>", Short: "Old name of zmina send dispatcher --key; ls and drop the keyed reports", Hidden: true, Args: cobra.MinimumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		err := a.WithState(func(s *shift.Shift) error { return crewline.ReportLine(a.Out, s, key, strings.Join(args, " ")) })
		a.OldNameNotice(cmd, "send dispatcher --key")
		return err
	}}
	c.Flags().StringVar(&key, "key", "", "logical report identity, scoped to the reporting source")
	var asJSON bool
	ls := &cobra.Command{Use: "ls", Short: "The latest keyed reports and repeat counts", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		return a.ReadState(func(s *shift.Shift) error {
			if asJSON {
				return a.PrintJSON(s.State.Reports)
			}
			keys := make([]string, 0, len(s.State.Reports))
			for k := range s.State.Reports {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				r := s.State.Reports[k]
				fmt.Fprintf(a.Out, "%s · %d observations · %s\n", k, r.Count, r.Text)
			}
			return nil
		})
	}}
	ls.Flags().BoolVar(&asJSON, "json", false, "JSON records including counts")
	var source string
	drop := &cobra.Command{Use: "drop <key>", Short: "Remove one old keyed report, allowing a future report to notify again", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		return a.WithState(func(s *shift.Shift) error {
			from := source
			if from == "" {
				from = s.By
			}
			delete(s.State.Reports, from+"/"+args[0])
			return nil
		})
	}}
	drop.Flags().StringVar(&source, "source", "", "reporting source (default: current actor)")
	c.AddCommand(ls, drop)
	return c
}
