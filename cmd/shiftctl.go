package cmd

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// stopShift stops the shift (zmina down --shift): the ticker starts nothing, then every role goes down, the dispatcher too.
func (a *app) stopShift(clear bool) error {
	if err := a.WithState(func(s *shift.Shift) error { s.Stop(); return nil }); err != nil {
		return err
	}

	fmt.Fprintln(a.Out, "shift stopped: the ticker starts nothing until 'zmina up --shift'")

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
	return a.WithState(func(s *shift.Shift) error {
		if err := s.Start(); err != nil {
			return err
		}

		fmt.Fprintln(a.Out, "shift started:", s.Crew.Roles[s.Crew.Dispatcher].Session, "is up")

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
			return a.ReadState(func(s *shift.Shift) error {
				return a.linesLs(s, linesLsOpts{asJSON: asJSON, full: full, mine: mine, every: every, role: role})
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
			return a.WithState(func(s *shift.Shift) error {
				return a.linesRetry(s, args[0], unclear)
			})
		},
	}
	retry.Flags().BoolVar(&unclear, "unclear", false, "also the lines that may have reached the role (attention required in lines ls)")

	drop := &cobra.Command{
		Use:   "drop <role>",
		Short: "Drop a role's failed lines (--all: its inbox too; for the dispatcher also its signals and notes)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.WithState(func(s *shift.Shift) error {
				return a.linesDrop(s, args[0], all)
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
	c.AddCommand(ls, retry, drop, a.unackedCommand(), a.receiptsCommand())

	// What the areas that moved out of cmd hang under lines (zmina lines show).
	for _, r := range areas {
		if err := cli.AddChildren(c, a.App, r.Commands()); err != nil {
			panic(err)
		}
	}

	return c
}

// linesLsOpts is what lines ls (and lines itself, which is a run of it for one role) was asked.
type linesLsOpts struct {
	asJSON, full, mine, every bool
	role                      string
}

// linesLs is lines ls: the queues, and with mine the caller's unacked lines before them.
func (a *app) linesLs(s *shift.Shift, o linesLsOpts) error {
	qs := s.Queues()

	var unacked []shift.Ack

	if o.mine {
		who := linesRole(s, o.role, o.every)
		qs, unacked = slices.DeleteFunc(qs, func(q shift.QueueView) bool { return who != "" && q.Role != who }), s.Pending(who)

		if o.asJSON {
			v := linesView{Unacked: unacked, Queues: qs}
			if v.Unacked == nil {
				v.Unacked = []shift.Ack{}
			}

			if v.Queues == nil {
				v.Queues = []shift.QueueView{}
			}

			return a.PrintJSON(v)
		}

		if len(unacked) > 0 {
			fmt.Fprintln(a.Out, "unacked (zmina ack <ids> once handled):")
			a.PrintUnacked(unacked, "  ", o.full)
		}
	}

	if o.asJSON {
		if qs == nil {
			qs = []shift.QueueView{}
		}

		return a.PrintJSON(qs)
	}

	if len(qs) == 0 {
		if len(unacked) == 0 {
			fmt.Fprintln(a.Out, "nothing waits")
		}

		return nil
	}

	p := linesPrinter{a: a, full: o.full, now: s.Now()}

	for _, q := range qs {
		p.queue(q)
	}

	return nil
}

// linesRetry is lines retry: a role's failed lines back at the head of its inbox.
func (a *app) linesRetry(s *shift.Shift, role string, unclear bool) error {
	n, skipped, err := s.Retry(role, unclear)
	if err == nil {
		fmt.Fprintf(a.Out, "%s: %d lines back in the inbox\n", role, n)

		if skipped > 0 {
			fmt.Fprintf(a.Out, "%s: %d lines left failed: they may have reached the role, and a retry would say them twice; "+
				"look at them (zmina lines ls), then zmina --crew %s lines retry %s --unclear sends them again, or lines drop clears them\n",
				role, skipped, txt.QuoteArg(s.Crew.Path), txt.QuoteArg(role))
		}
	}

	return err
}

// linesDrop is lines drop: a role's failed lines dropped, and with all its inbox too.
func (a *app) linesDrop(s *shift.Shift, role string, all bool) error {
	n, err := s.Drop(role, all)
	if err == nil {
		fmt.Fprintf(a.Out, "%s: %d lines dropped\n", role, n)
		if waiting := len(s.State.Role(role).Inbox); !all && waiting > 0 {
			fmt.Fprintf(a.Out, "%d inbox lines remain; use zmina --crew %s lines drop %s --all to drop them\n", waiting, txt.QuoteArg(s.Crew.Path), txt.QuoteArg(role))
		}
	}

	return err
}

// linesPrinter writes a role's queue as lines ls shows it: now is the time its ages are told from, full says every line whole.
type linesPrinter struct {
	a    *app
	full bool
	now  time.Time
}

// line writes one line of a queue. The words of a line come first and its ids after them; rest is what zmina adds to a posted
// or failed line, never clipped away.
func (p linesPrinter) line(kind, text, rest string) {
	fmt.Fprintln(p.a.Out, "  "+kind+queueLine(text, p.full)+rest)
}

// facts writes what zmina saw of a line (its card, the one that is its own: QueueView.resolveCards), in one indented
// line under it; nothing when it has none.
func (p linesPrinter) facts(c *shift.Card) {
	if words := queueFacts(c); words != "" {
		fmt.Fprintln(p.a.Out, queueFactsIndent+words)
	}
}

// queue writes one role's queue: its holds, the lines waiting, typed, posted, unfetched and failed ones.
func (p linesPrinter) queue(q shift.QueueView) {
	p.held(q)
	p.waiting(q)
	p.typed(q)
	p.posted(q)
	p.unfetched(q)

	p.failed(q, true, "attention required (may have reached "+q.Role+"; look before retrying, zmina lines retry "+q.Role+" --unclear sends it again):")
	p.failed(q, false, "failed (nothing reached "+q.Role+"; zmina lines retry "+q.Role+" is safe):")
}

// held writes the role's name and what holds or batches its lines.
func (p linesPrinter) held(q shift.QueueView) {
	a := p.a

	fmt.Fprintln(a.Out, q.Role+":")

	if q.PlanHeld != "" {
		fmt.Fprintf(a.Out, "  held: the %s is at its hold share, nothing is delivered until %s (the owner's own line goes through)\n",
			q.PlanHeld, q.PlanHeldUntil.Format("Mon 15:04 MST"))
	}

	if !q.BatchUntil.IsZero() {
		fmt.Fprintf(a.Out, "  batched: routine lines only, they go together at %s (its batch window; a line of the owner's goes at once)\n",
			q.BatchUntil.Format("15:04 MST"))
	}
}

// waiting writes the lines that wait to be typed: signals, notes and the inbox.
func (p linesPrinter) waiting(q shift.QueueView) {
	for _, l := range q.Signals {
		p.line("signal   ", l, "")
	}

	for _, l := range q.Notes {
		p.line("note     ", l, "")
	}

	for i, l := range q.Inbox {
		p.line("inbox    ", l, "")
		p.facts(q.InboxFacts(i))
	}
}

// typed writes the line typed into the role's prompt that has not landed yet.
func (p linesPrinter) typed(q shift.QueueView) {
	now := p.now

	if q.Sent != nil {
		// A doorbell typed is shown as the lines it is for, each with its own facts.
		if q.Bell(q.Sent.Line, q.Sent.Parts) {
			for j, part := range q.Sent.Parts {
				p.line("typed    ", part.Line, fmt.Sprintf(" (typed into its prompt %s, %s ago, not landed yet: it may have it, %d of %d in one bell)",
					q.Sent.At.Local().Format("01-02 15:04"), txt.Age(now.Sub(q.Sent.At)), j+1, len(q.Sent.Parts)))
				p.facts(q.SentPartFacts(j))
			}
		} else {
			p.line("typed    ", q.Sent.Line, fmt.Sprintf(" (typed into its prompt %s, %s ago, not landed yet: it may have it)",
				q.Sent.At.Local().Format("01-02 15:04"), txt.Age(now.Sub(q.Sent.At))))
			p.facts(q.SentFacts())
		}
	}
}

// posted writes the lines posted to the role's inbox socket and not yet seen.
func (p linesPrinter) posted(q shift.QueueView) {
	now := p.now

	for i, post := range q.Posted {
		// The lines a role's queue gave to one numbered message are shown as the lines they are, each with
		// its own facts; a doorbell the same, said to be one.
		if q.Joined(post.Parts) {
			one := "one post"
			if q.Bell(post.Line, post.Parts) {
				one = "one bell"
			}

			for j, part := range post.Parts {
				p.line("posted   ", part.Line, fmt.Sprintf(" (to its inbox socket %s, %s ago, not yet seen, %d of %d in %s)",
					post.At.Local().Format("01-02 15:04"), txt.Age(now.Sub(post.At)), j+1, len(post.Parts), one))
				p.facts(q.PostedPartFacts(i, j))
			}

			continue
		}

		p.line("posted   ", post.Line, fmt.Sprintf(" (to its inbox socket %s, %s ago, not yet seen)",
			post.At.Local().Format("01-02 15:04"), txt.Age(now.Sub(post.At))))
		p.facts(q.PostedFacts(i))
	}
}

// unfetched writes the lines of a doorbell the role was shown and has not read.
func (p linesPrinter) unfetched(q shift.QueueView) {
	now := p.now

	// The lines of a doorbell the role was shown and has not read: the bell is no record in flight, and its lines
	// wait for the role to fetch them.
	for i := range q.Unfetched {
		c := q.Unfetched[i]
		p.line("bell     ", c.Head, fmt.Sprintf(" (a bell shown %s, %s ago, its text not fetched by %s)",
			c.Bell.Shown.Local().Format("01-02 15:04"), txt.Age(now.Sub(c.Bell.Shown)), q.Role))
		p.facts(&c)
	}
}

// failed writes one group of the role's failed lines under heading: the ones that may have reached the role (unclear), or the
// ones that did not.
func (p linesPrinter) failed(q shift.QueueView, unclear bool, heading string) {
	a, now := p.a, p.now

	// Two groups in words: what may have reached the role is looked at before it is sent again; what
	// did not is safe to send again.
	first := true

	for i, f := range q.Failed {
		if f.Unclear != unclear {
			continue
		}

		if first {
			fmt.Fprintln(a.Out, "  "+heading)

			first = false
		}

		if q.Joined(f.Parts) {
			one := "one post"
			if q.Bell(f.Line, f.Parts) {
				one = "one bell"
			}

			for j, part := range f.Parts {
				p.line("  ", part.Line, fmt.Sprintf(" (%s, %s, %s ago, %d of %d in %s)", f.Error,
					f.At.Local().Format("01-02 15:04"), txt.Age(now.Sub(f.At)), j+1, len(f.Parts), one))
				p.facts(q.FailedPartFacts(i, j))
			}

			continue
		}

		p.line("  ", f.Line, fmt.Sprintf(" (%s, %s, %s ago)", f.Error,
			f.At.Local().Format("01-02 15:04"), txt.Age(now.Sub(f.At))))
		p.facts(q.FailedFacts(i))
	}
}

// queueAliases are the old names of lines ls, retry and drop, under zmina queue as they were.
func (a *app) queueAliases() *cobra.Command {
	c := &cobra.Command{Use: "queue", Short: "Old name of zmina lines", Hidden: true}
	c.AddCommand(a.AliasCommand("ls", "lines", "ls"), a.AliasCommand("retry", "lines", "retry"), a.AliasCommand("drop", "lines", "drop"))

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
			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			aside, err := shift.Recover(c.StateDir(), time.Now())
			if err != nil {
				return err
			}

			fmt.Fprintf(a.Out, "moved to %s; zmina starts from an empty state — holds, queues and resume ids in it "+
				"are not applied (read them there)\n", aside)

			return nil
		},
	}

	show := &cobra.Command{
		Use:   "show",
		Short: "Print the state as zmina reads it (JSON)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			st, err := shift.Read(c.StateDir())
			if err != nil {
				return err
			}

			return a.PrintJSON(st)
		},
	}

	c.AddCommand(recover, show)

	return c
}
