package messaging

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewline"
	"github.com/iamnikolie/zmina/internal/cli/ops/roleops"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/pluginhost"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
)

func init() { commands.Add(cli.GroupOwner, build((*area).remindCommand)) }

func (a *area) remindCommand() *cobra.Command {
	var (
		note, role, to string
	)

	c := &cobra.Command{
		Use: "remind <when> <text...>",
		Short: "Set a reminder: for you (it lands on the todo and goes through the crew's notify command), for a role " +
			"(--role: started if down, told with Enter) or for another crew's dispatcher (--to node/crew)",
		Long: "Set a reminder. <when>: " + alarm.WhenHelp + ". An alarm missed while the machine slept or the ticker was " +
			"down rings once on the first beat after it.",
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			text := strings.Join(strings.Fields(strings.Join(args[1:], " ")), " ")

			body, err := roleops.ReadNote(cmd.InOrStdin(), note)
			if err != nil {
				return err
			}

			if role != "" && to != "" {
				return errors.New("--role or --to, not both")
			}

			if to != "" {
				if _, err := mesh.ParseAddress(to); err != nil {
					return err
				}
			}

			return a.WithState(func(s *shift.Shift) error {
				if role != "" {
					if err := roleops.AlarmRole(s, role); err != nil {
						return err
					}
				}

				// A line to another crew at the time is a tell: the dispatcher's (or the owner's) to set.
				if to != "" {
					addr, _ := mesh.ParseAddress(to)
					me, _ := localnode.Open()

					if me != nil {
						if err := crewline.KnownNode(me, addr, "zmina remind --to"); err != nil {
							return err
						}
					}

					if !crewline.OwnCrew(a.CrewPath(), me, addr) {
						if err := crewline.CrossCrewSender(s.Crew, s.By, "zmina remind --to", addr); err != nil {
							return err
						}
					}
				}

				when, err := alarm.When(args[0], s.Now(), s.Clock())
				if err != nil {
					return err
				}

				al, err := s.Alarms.Add(alarm.Alarm{Kind: alarm.Remind, At: when, When: args[0], Text: text, Note: body,
					Role: role, To: to, By: s.By}, s.Now())
				if err != nil {
					return err
				}

				s.Log(role, "alarm", "", al.ID+" set for "+al.For()+" at "+cli.AlarmTime(s, al.At)+": "+text)
				fmt.Fprintf(a.Out, "%s · %s · %s\n", al.ID, al.For(), cli.AlarmTime(s, al.At))

				return nil
			})
		},
	}

	c.Flags().StringVar(&note, "note", "", "a markdown file with what is told when it rings (- reads stdin)")
	c.Flags().StringVar(&role, "role", "", "the role it is for: started if down (on its parked work's conversation), "+
		"told the text and note with Enter")
	c.Flags().StringVar(&to, "to", "", "another crew, <node>[/<crew>]: its dispatcher is told at the time")
	c.AddCommand(a.remindLsCommand(), a.remindMoveCommand(), a.remindOffCommand())

	return c
}

// remindWords is how many characters of an alarm's words remind ls shows, unless --full.
const remindWords = 72

func (a *area) remindLsCommand() *cobra.Command {
	var all, asJSON, full bool

	c := &cobra.Command{
		Use:   "ls",
		Short: "The alarms still to ring, soonest first (reminders, sleeping roles, parked items to bring back), and any that could not be delivered",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.ReadState(func(s *shift.Shift) error {
				// An alarm that could not be delivered stays on the list, first, until it is taken off: it is not lost.
				list := slices.Concat(cli.AlarmStore(s.Crew).Failed(), cli.AlarmStore(s.Crew).Pending())

				if all {
					var problems []string

					var err error
					if list, problems, err = cli.AlarmStore(s.Crew).Scan(); err != nil {
						return err
					}

					for _, p := range problems {
						fmt.Fprintln(a.Err, "zmina: warning:", p)
					}
				}

				if asJSON {
					if list == nil {
						list = []alarm.Alarm{}
					}

					return a.PrintJSON(list)
				}

				if len(list) == 0 {
					fmt.Fprintln(a.Out, "no alarms set")

					return nil
				}

				// The alarm's words first, clipped, then its id: what rings reads before the number it can be moved or
				// taken off by.
				w := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)

				for _, al := range list {
					words := al.Text
					if al.Kind == alarm.Sleep && al.Note != "" {
						words = al.Note
					}

					if words = cli.OneLine(words); !full {
						words = txt.Clip(words, remindWords)
					}

					id := al.ID
					if al.Later != "" {
						id += " · " + al.Later
					}

					line := words + "\t" + id + "\t" + cli.AlarmTime(s, al.At) + "\t" + al.For() + "\t" + string(al.Kind)
					if all || al.State == alarm.Failed || al.Owed != "" {
						line += "\t" + alarm.StateWords(al)
					}

					fmt.Fprintln(w, line)
				}

				return w.Flush()
			})
		},
	}

	c.Flags().BoolVar(&all, "all", false, "also the alarms that rang or were taken off")
	c.Flags().BoolVar(&full, "full", false, "each alarm's words whole (default: at most 72 characters, then its id)")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")

	return c
}

func (a *area) remindMoveCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "move <id> <when>",
		Short: "Move an alarm to another time (a reminder, a role's wake-up, a parked item's return)",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.WithState(func(s *shift.Shift) error {
				words := strings.Join(args[1:], " ")

				line, err := roleops.MoveAlarm(s, args[0], words)
				if err != nil {
					return err
				}

				fmt.Fprintln(a.Out, line)

				return nil
			})
		},
	}
}

func (a *area) remindOffCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "off <id>",
		Short: "Take an alarm off; a sleeping role then stays down until started by hand",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.WithState(func(s *shift.Shift) error {
				line, err := roleops.AlarmOff(s, args[0])
				if err != nil {
					return err
				}

				fmt.Fprintln(a.Out, line)

				return nil
			})
		},
	}
}

func init() { commands.Add(cli.GroupSetup, build((*area).sleepCommand)) }

// sleepCommand is the old name of zmina down <role> --until: it keeps its own run, for without --until it refuses what down
// would do, put the role down. Its help is down's, as an old name's is.
func (a *area) sleepCommand() *cobra.Command {
	var (
		until, note string
		clear       bool
	)

	c := &cobra.Command{
		Use:         "sleep <role> --until <when>",
		Short:       "Old name of zmina down <role> --until",
		Hidden:      true,
		Annotations: map[string]string{cli.AliasTo: "down"},
		Args:        cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			defer a.OldNameNotice(cmd, "down <role> --until")

			if until == "" {
				return errors.New("--until: when it wakes")
			}

			return roleops.SleepRole(a.App, cmd, args[0], until, note, clear)
		},
	}

	c.Flags().StringVar(&until, "until", "", "when it wakes: "+alarm.WhenHelp)
	c.Flags().StringVar(&note, "note", "", "a markdown file with what it is told when it wakes (- reads stdin)")
	c.Flags().BoolVar(&clear, "clear", false, "drop a draft (C-c) or close a dialog (Escape) first instead of refusing")
	c.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		if down, err := cli.FindCommand(cmd.Root(), []string{"sleep"}); err == nil && down != cmd {
			down.InitDefaultHelpFlag()
			_ = down.Help()
		}
	})

	return c
}

// rang does what one alarm rung by a beat left outside the lock: a reminder for the owner goes through the crew's
// notify command, a line for another crew is queued for it (the mesh round after the beat takes it). It returns a
// line for the log and how it ended: an error leaves the alarm to be tried again (shift.RunTick records it); a
// failure is also in the event log.
func (a *area) rang(r shift.Rung) (string, error) {
	c, err := a.LoadCrew()
	if err != nil {
		return "alarms: " + err.Error(), err
	}

	fail := func(what string, err error) (string, error) {
		err = fmt.Errorf("%s: %w", what, err)
		line := r.ID + ": " + err.Error()
		_ = cli.EventLog(c).Add(events.Event{TS: time.Now(), Event: "alarm-failed", By: "ticker", Detail: line})

		return line, err
	}

	switch {
	case r.Notify != "" && c.NotifiesOn(crew.NotifyReminder):
		if err := pluginhost.Notify(c, crew.NotifyReminder, r.ID, r.Notify); err != nil {
			return fail("notify", err)
		}

		return r.ID + ": notified", nil
	case r.Tell != "":
		line, err := a.tell(r.Tell, r.Line)
		if err != nil {
			return fail("tell "+r.Tell, err)
		}

		return r.ID + ": " + line, nil
	}

	// No notify command any more (the crew file changed since the beat): nothing to run, so nothing is owed.
	return "", nil
}

// tell is App.TellCrew over this run; with none set (a run cmd did not compose) the line is refused.
func (a *area) tell(to, line string) (string, error) {
	if a.TellCrew == nil {
		return "", errors.New("no mesh here to tell " + to + " through")
	}

	return a.TellCrew(a.App, to, line)
}
