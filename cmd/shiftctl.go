package cmd

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// stopShift stops the shift (zmina down --shift): the ticker starts nothing, then every role goes down, the dispatcher too.
func (a *app) stopShift(clear bool) error {
	if err := a.withState(func(s *shift.Shift) error { s.Stop(); return nil }); err != nil {
		return err
	}

	fmt.Fprintln(a.out, "shift stopped: the ticker starts nothing until 'zmina up --shift'")

	return a.downEveryRole(clear)
}

// downEveryRole puts every role that is up or dead down, the dispatcher too.
func (a *app) downEveryRole(clear bool) error {
	return a.downRoles(func(s *shift.Shift) ([]string, error) {
		var names []string

		for _, v := range s.Views() {
			if v.State == shift.PresenceUp || v.State == shift.PresenceDead {
				names = append(names, v.Role)
			}
		}

		return names, nil
	}, shift.DownOptions{Force: true, Clear: clear}, true, false)
}

// startShift lifts a stop and starts the dispatcher (zmina up --shift).
func (a *app) startShift() error {
	return a.withState(func(s *shift.Shift) error {
		if err := s.Start(); err != nil {
			return err
		}

		fmt.Fprintln(a.out, "shift started:", s.Crew.Roles[s.Crew.Dispatcher].Session, "is up")

		return nil
	})
}

// onlyWith refuses what cmd was given beside its flag that takes the whole run (--shift, --until): a role when roles is false,
// and every flag of cmd's own but flag and those in keep. The refusal names line, the command to type.
func onlyWith(cmd *cobra.Command, args []string, roles bool, flag, line string, keep ...string) error {
	var extra []string

	if !roles && len(args) > 0 {
		extra = append(extra, "role")
	}

	cmd.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
		if f.Changed && f.Name != flag && !slices.Contains(keep, f.Name) {
			extra = append(extra, "--"+f.Name)
		}
	})

	if len(extra) == 0 {
		return nil
	}

	return fmt.Errorf("--%s takes no %s: %s", flag, strings.Join(extra, ", "), line)
}

type linesView struct {
	Unacked []shift.Ack       `json:"unacked"`
	Queues  []shift.QueueView `json:"queues"`
}

func init() { register(groupDispatcher, (*app).linesCommand) }

// linesCommand is zmina lines: a role's lines, the ones delivered and not acked and the ones waiting to be typed or failed
// (once zmina pending and zmina queue, whose old names run these).
func (a *app) linesCommand() *cobra.Command {
	var asJSON, all, full bool

	// mine is a run of lines itself: the lines of one role (role, the caller by default) or of each (every), its unacked ones
	// first, then its queue as lines ls shows it.
	var (
		mine, every bool
		role        string
	)

	c := &cobra.Command{
		Use:   "lines",
		Short: "Your lines: delivered and not acked, waiting to be typed, failed (--role, --all for every role)",
		Args:  cobra.NoArgs,
	}

	ls := &cobra.Command{
		Use:   "ls",
		Short: "Every role's queue: the dispatcher's signals and notes, each role's inbox and failed lines",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.readState(func(s *shift.Shift) error {
				qs := s.Queues()

				var unacked []shift.Ack

				if mine {
					who := linesRole(s, role, every)
					qs, unacked = slices.DeleteFunc(qs, func(q shift.QueueView) bool { return who != "" && q.Role != who }), s.Pending(who)

					if asJSON {
						v := linesView{Unacked: unacked, Queues: qs}
						if v.Unacked == nil {
							v.Unacked = []shift.Ack{}
						}

						if v.Queues == nil {
							v.Queues = []shift.QueueView{}
						}

						return a.printJSON(v)
					}

					if len(unacked) > 0 {
						fmt.Fprintln(a.out, "unacked (zmina ack <ids> once handled):")
						a.printUnacked(unacked, "  ", full)
					}
				}

				if asJSON {
					if qs == nil {
						qs = []shift.QueueView{}
					}

					return a.printJSON(qs)
				}

				if len(qs) == 0 {
					if len(unacked) == 0 {
						fmt.Fprintln(a.out, "nothing waits")
					}

					return nil
				}

				// The words of a line come first and its ids after them; rest is what zmina adds to a posted or failed
				// line, never clipped away.
				line := func(kind, text, rest string) {
					fmt.Fprintln(a.out, "  "+kind+queueLine(text, full)+rest)
				}

				// What zmina saw of a line (its card, the one that is its own: QueueView.resolveCards), in one indented
				// line under it; nothing when it has none.
				facts := func(c *shift.Card) {
					if words := queueFacts(c); words != "" {
						fmt.Fprintln(a.out, queueFactsIndent+words)
					}
				}

				now := s.Now()

				for _, q := range qs {
					fmt.Fprintln(a.out, q.Role+":")

					if q.PlanHeld != "" {
						fmt.Fprintf(a.out, "  held: the %s is at its hold share, nothing is delivered until %s (the owner's own line goes through)\n",
							q.PlanHeld, q.PlanHeldUntil.Format("Mon 15:04 MST"))
					}

					if !q.BatchUntil.IsZero() {
						fmt.Fprintf(a.out, "  batched: routine lines only, they go together at %s (its batch window; a line of the owner's goes at once)\n",
							q.BatchUntil.Format("15:04 MST"))
					}

					for _, l := range q.Signals {
						line("signal   ", l, "")
					}

					for _, l := range q.Notes {
						line("note     ", l, "")
					}

					for i, l := range q.Inbox {
						line("inbox    ", l, "")
						facts(q.InboxFacts(i))
					}

					if q.Sent != nil {
						// A doorbell typed is shown as the lines it is for, each with its own facts.
						if q.Bell(q.Sent.Line, q.Sent.Parts) {
							for j, part := range q.Sent.Parts {
								line("typed    ", part.Line, fmt.Sprintf(" (typed into its prompt %s, %s ago, not landed yet: it may have it, %d of %d in one bell)",
									q.Sent.At.Local().Format("01-02 15:04"), txt.Age(now.Sub(q.Sent.At)), j+1, len(q.Sent.Parts)))
								facts(q.SentPartFacts(j))
							}
						} else {
							line("typed    ", q.Sent.Line, fmt.Sprintf(" (typed into its prompt %s, %s ago, not landed yet: it may have it)",
								q.Sent.At.Local().Format("01-02 15:04"), txt.Age(now.Sub(q.Sent.At))))
							facts(q.SentFacts())
						}
					}

					for i, p := range q.Posted {
						// The lines a role's queue gave to one numbered message are shown as the lines they are, each with
						// its own facts; a doorbell the same, said to be one.
						if q.Joined(p.Parts) {
							one := "one post"
							if q.Bell(p.Line, p.Parts) {
								one = "one bell"
							}

							for j, part := range p.Parts {
								line("posted   ", part.Line, fmt.Sprintf(" (to its inbox socket %s, %s ago, not yet seen, %d of %d in %s)",
									p.At.Local().Format("01-02 15:04"), txt.Age(now.Sub(p.At)), j+1, len(p.Parts), one))
								facts(q.PostedPartFacts(i, j))
							}

							continue
						}

						line("posted   ", p.Line, fmt.Sprintf(" (to its inbox socket %s, %s ago, not yet seen)",
							p.At.Local().Format("01-02 15:04"), txt.Age(now.Sub(p.At))))
						facts(q.PostedFacts(i))
					}

					// The lines of a doorbell the role was shown and has not read: the bell is no record in flight, and its lines
					// wait for the role to fetch them.
					for i := range q.Unfetched {
						c := q.Unfetched[i]
						line("bell     ", c.Head, fmt.Sprintf(" (a bell shown %s, %s ago, its text not fetched by %s)",
							c.Bell.Shown.Local().Format("01-02 15:04"), txt.Age(now.Sub(c.Bell.Shown)), q.Role))
						facts(&c)
					}

					// Two groups in words: what may have reached the role is looked at before it is sent again; what
					// did not is safe to send again.
					failed := func(unclear bool, heading string) {
						first := true

						for i, f := range q.Failed {
							if f.Unclear != unclear {
								continue
							}

							if first {
								fmt.Fprintln(a.out, "  "+heading)

								first = false
							}

							if q.Joined(f.Parts) {
								one := "one post"
								if q.Bell(f.Line, f.Parts) {
									one = "one bell"
								}

								for j, part := range f.Parts {
									line("  ", part.Line, fmt.Sprintf(" (%s, %s, %s ago, %d of %d in %s)", f.Error,
										f.At.Local().Format("01-02 15:04"), txt.Age(now.Sub(f.At)), j+1, len(f.Parts), one))
									facts(q.FailedPartFacts(i, j))
								}

								continue
							}

							line("  ", f.Line, fmt.Sprintf(" (%s, %s, %s ago)", f.Error,
								f.At.Local().Format("01-02 15:04"), txt.Age(now.Sub(f.At))))
							facts(q.FailedFacts(i))
						}
					}

					failed(true, "attention required (may have reached "+q.Role+"; look before retrying, zmina lines retry "+q.Role+" --unclear sends it again):")
					failed(false, "failed (nothing reached "+q.Role+"; zmina lines retry "+q.Role+" is safe):")
				}

				return nil
			})
		},
	}
	ls.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	ls.Flags().BoolVar(&full, "full", false, "every line whole (default: its words in one line of at most 160 characters, then its ids)")

	var unclear bool

	retry := &cobra.Command{
		Use:   "retry <role>",
		Short: "Put a role's failed lines back at the head of its inbox (not the ones that may have reached it, unless --unclear)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.withState(func(s *shift.Shift) error {
				n, skipped, err := s.Retry(args[0], unclear)
				if err == nil {
					fmt.Fprintf(a.out, "%s: %d lines back in the inbox\n", args[0], n)

					if skipped > 0 {
						fmt.Fprintf(a.out, "%s: %d lines left failed: they may have reached the role, and a retry would say them twice; "+
							"look at them (zmina lines ls), then zmina --crew %s lines retry %s --unclear sends them again, or lines drop clears them\n",
							args[0], skipped, txt.QuoteArg(s.Crew.Path), txt.QuoteArg(args[0]))
					}
				}

				return err
			})
		},
	}
	retry.Flags().BoolVar(&unclear, "unclear", false, "also the lines that may have reached the role (attention required in lines ls)")

	drop := &cobra.Command{
		Use:   "drop <role>",
		Short: "Drop a role's failed lines (--all: its inbox too; for the dispatcher also its signals and notes)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.withState(func(s *shift.Shift) error {
				n, err := s.Drop(args[0], all)
				if err == nil {
					fmt.Fprintf(a.out, "%s: %d lines dropped\n", args[0], n)
					if waiting := len(s.State.Role(args[0]).Inbox); !all && waiting > 0 {
						fmt.Fprintf(a.out, "%d inbox lines remain; use zmina --crew %s lines drop %s --all to drop them\n", waiting, txt.QuoteArg(s.Crew.Path), txt.QuoteArg(args[0]))
					}
				}

				return err
			})
		},
	}
	drop.Flags().BoolVar(&all, "all", false, "also the inbox (and the dispatcher's signals and notes)")

	c.RunE = func(cmd *cobra.Command, args []string) error {
		mine = true

		return ls.RunE(cmd, args)
	}
	c.Flags().StringVar(&role, "role", "", "this role's lines (default $ZMINA_ROLE)")
	c.Flags().BoolVar(&every, "all", false, "every role's lines")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	c.Flags().BoolVar(&full, "full", false, "every line whole")
	c.AddCommand(ls, retry, drop, a.unackedCommand(), a.linesShowCommand(), a.receiptsCommand())

	return c
}

// queueAliases are the old names of lines ls, retry and drop, under zmina queue as they were.
func (a *app) queueAliases() *cobra.Command {
	c := &cobra.Command{Use: "queue", Short: "Old name of zmina lines", Hidden: true}
	c.AddCommand(a.aliasCommand("ls", "lines", "ls"), a.aliasCommand("retry", "lines", "retry"), a.aliasCommand("drop", "lines", "drop"))

	return c
}

func (a *app) stateCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "state",
		Short: "zmina's own state file (state.json)",
	}

	recover := &cobra.Command{
		Use:   "recover",
		Short: "Move an unreadable state.json aside (state.json.broken-<time>) so zmina starts fresh",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.loadCrew()
			if err != nil {
				return err
			}

			aside, err := shift.Recover(c.StateDir(), time.Now())
			if err != nil {
				return err
			}

			fmt.Fprintf(a.out, "moved to %s; zmina starts from an empty state — holds, queues and resume ids in it "+
				"are not applied (read them there)\n", aside)

			return nil
		},
	}

	show := &cobra.Command{
		Use:   "show",
		Short: "Print the state as zmina reads it (JSON)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.loadCrew()
			if err != nil {
				return err
			}

			st, err := shift.Read(c.StateDir())
			if err != nil {
				return err
			}

			return a.printJSON(st)
		},
	}

	c.AddCommand(recover, show)

	return c
}
