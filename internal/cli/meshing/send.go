package meshing

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/assign"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewline"
	"github.com/iamnikolie/zmina/internal/cli/ops/verdict"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/spf13/cobra"
)

// zmina send is the owner's: it reaches a role here, a crew across, the organization or a far node.
func init() { commands.Add(cli.GroupOwner, build((*area).sendCommand)) }

// queueSend queues a line for a role with the facts of its card, lets it go at once when the role can take it, and says what became
// of it: it is the delivery of `send --when-idle`, and of the owner's answer a plugin gives.
func (a *area) queueSend(s *shift.Shift, role, text string, facts shift.Facts) error {
	id, err := s.QueueTrackedFrom(role, text, facts)
	if err != nil {
		return err
	}

	// It goes now when the role can take it, else with the beat. Its own line is the last one queued: it
	// went when it is no longer waiting (a line before it takes the pass first).
	rs := s.State.Role(role)
	queued := rs.Inbox[len(rs.Inbox)-1]
	s.DeliverTo(role)
	went := !slices.Contains(rs.Inbox, queued) &&
		!slices.ContainsFunc(rs.Failed, func(f shift.Failed) bool {
			// A line that went in one post with others (a joined post) failed with them, as a part.
			return f.Line == queued || slices.ContainsFunc(f.Parts, func(p shift.Part) bool { return p.Line == queued })
		})

	var said string

	switch {
	case id != "" && went:
		said = fmt.Sprintf("delivered to %s as %s: said again until it acks", role, id)
	case id != "":
		said = fmt.Sprintf("queued for %s as %s: delivered once it is up and between turns; said again until it acks", role, id)
	case went:
		said = fmt.Sprintf("delivered to %s", role)
	default:
		said = fmt.Sprintf("queued for %s: typed the first time it is up and idle", role)
	}

	fmt.Fprintln(a.Out, said+a.startForLine(s, role, text, went))

	return nil
}

// startForLine starts the seat a line was just queued for when it is down and the crew file says reconcile: assign, and says what
// the reply adds: "" when nothing was tried. Only the owner's own line, the cockpit's and the dispatcher's start a seat (startsSeats): a line from one seat to
// another never does, which would let seats start one another in a chain. Nor does a slash command (a command to a session, not
// work), a line to the dispatcher (the ticker opens it), or one to a copy (zmina up --as starts one). A seat that was put down by
// hand, is asleep or broken, has its plan held, or is going down is not started (shift.StartBlock); the line waits as it always did.
func (a *area) startForLine(s *shift.Shift, role, text string, went bool) string {
	if !s.Crew.Reconcile.Assign || went || role == s.Crew.Dispatcher || strings.HasPrefix(strings.TrimSpace(text), "/") {
		return ""
	}

	if !assign.StartsSeats(s) {
		return ""
	}

	pane, err := s.Tmux.Probe(role)
	if err != nil || pane.State == tmux.Up {
		return ""
	}

	if base, num, isCopy := shift.SplitInstance(role); isCopy {
		return fmt.Sprintf("; %s is down: not started (a copy is started with zmina up %s --as %d)", role, base, num)
	}

	if why := s.StartForLine(role); why != "" {
		s.Log(role, "line-refused", "", "a line from "+s.By+" did not start it: "+why)

		return fmt.Sprintf("; %s is down: not started (%s)", role, why)
	}

	s.Log(role, "line-started", "", "up for a line from "+s.By+" (reconcile: assign)")

	return fmt.Sprintf("; %s is down: started it", role)
}

func (a *area) sendCommand() *cobra.Command {
	var (
		whenIdle, onPurpose bool
		taskID              string
		dialog, via         string
		ifUp, signal        bool
		from, key           string
	)

	c := &cobra.Command{
		Use:   "send <role> <text>",
		Short: "Type one line into a role's prompt and press Enter (dispatcher: this crew's dispatcher, --when-idle --signal a signal as note queued it, --key a report; <node>/<crew>, a node or another crew's name, when no role has it: that crew's dispatcher, as data with receipts, --queue for one not running; <crew>/<role> or <node>/<crew>/<role>: a role of another crew of this crew's organization, on this node or another, queued as data with an ack id; --when-idle: queued; it goes at once when the role can take it, else with the ticker; --task T-n, with --when-idle: the task it is about; --by <plugin> --dialog <id>: the owner's answer to the question a role's turn ended on, given through a plugin)",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			// This crew's dispatcher by the word: a signal as note queued it, a report as report recorded it, else a line to its key.
			if args[0] == cli.DispatcherWord && via == "" {
				to, handled, err := a.sendDispatcher(args[1:], dispatcherLine{WhenIdle: whenIdle, IfUp: ifUp, Signal: signal, From: from, Key: key, Task: taskID})
				if handled || err != nil {
					return err
				}

				args[0] = to
			} else if signal || ifUp || from != "" || key != "" {
				return errors.New("--signal, --if-up, --from and --key are for zmina send dispatcher: a signal or a report for this crew's dispatcher")
			}

			// Another crew's dispatcher (<node>/<crew>, a node, a crew by name; never a role of this crew): one line as tell sent it.
			if via == "" {
				to, ok, err := a.sendCrew(args[0])
				switch {
				case err != nil:
					return err
				case ok && dialog != "":
					return errors.New("--dialog needs --by <plugin>: it names the question a plugin's answer is to")
				case ok && taskID != "":
					return fmt.Errorf("--task is for a line to a role; a line to %s's dispatcher carries no task card: name the task in its words", to)
				case ok:
					return a.tellLine(cmd, to, args[1:], onPurpose, "zmina send")
				}
			}

			if onPurpose {
				return fmt.Errorf("--queue is for a line to another crew's dispatcher (<node>/<crew>), and %s is none; a line for a role waits with --when-idle", args[0])
			}

			text := strings.Join(args[1:], " ")

			// The owner's words through a plugin are folded to one line whatever they hold; any other line is one.
			if via == "" && strings.ContainsAny(text, "\r\n") {
				return errors.New(`send takes one line: join the points with " · " (a long line is kept whole), or put a long text in a file and send its path`)
			}

			// A plugin's answer is the owner's own words to the question a role's turn ended on, and to that question only: both flags or none.
			switch {
			case via != "" && dialog == "":
				return errors.New("--by needs --dialog <id>: a plugin answers only the question it was told of")
			case dialog != "" && via == "":
				return errors.New("--dialog needs --by <plugin>: it names the question a plugin's answer is to")
			case via != "" && (taskID != "" || whenIdle):
				return errors.New("--by answers a question the role's turn ended on: it takes neither --when-idle nor --task")
			case via != "" && isOrgTarget(args[0]):
				return errors.New("--by answers a question a role of this crew ended its turn on, never another crew's role")
			}

			var across, inOrg *peercli.AcrossLine

			err := a.WithState(func(s *shift.Shift) error {
				if via != "" {
					plug, err := verdict.PluginVoice(a.App, s, via)
					if err != nil {
						return err
					}

					return a.AnswerTurn(a.App, s, plug, dialog, args[0], text)
				}

				// A role of this crew named with its crew, or with its node and crew: the role, or its copy on that node, as below.
				if own, ok := crewline.OwnRoleTarget(a.CrewKey(), s, args[0]); ok {
					args[0] = own
				}

				// A role of another crew of this crew's organization (<crew>/<role>, or <node>/<crew>/<role>): a signed line
				// from the calling role, queued for it, with or without --when-idle.
				if isOrgTarget(args[0]) {
					x, err := a.lineOrg(s, args[0], text, taskID)
					if err != nil {
						return err
					}

					inOrg = x

					return nil
				}

				// role@node: one node's copy of a role. Another node's goes there as below; this node's is the bare name.
				role, at, aterr := s.CopyAt(args[0])
				if aterr != nil {
					return aterr
				}

				if at != "" {
					x, err := a.lineAcross(s, role, at, text, taskID)
					if err != nil {
						return err
					}

					if x == nil {
						return errors.New(s.AwayCopy(role, at))
					}

					across = x

					return nil
				}

				// A role's old name (was:) is the role.
				args[0] = s.Crew.Canonical(role)

				// A role the crew file places on another node of the crew: the line goes there, signed, from the calling
				// role, and waits for it as a queued line, with or without --when-idle (whether it is idle there is not
				// known here). Any other role placed away is not written to from here.
				if line := s.PlacedAway(args[0]); line != "" {
					x, err := a.lineAcross(s, args[0], "", text, taskID)
					if err != nil {
						return err
					}

					if x == nil {
						return errors.New(line)
					}

					across = x

					return nil
				}

				// A line sent now keeps no card when it has to be typed, so no task could be kept on it and no mark made: the
				// task goes with a queued line.
				if taskID != "" && !whenIdle {
					return errors.New("--task needs --when-idle: only a queued line keeps its task, and a line sent now has no card to keep it on")
				}

				// Nor to one whose move is open: it is going down, and a line queued for it would be left behind.
				if line := s.MovingLine(args[0]); line != "" {
					return errors.New(line)
				}

				// The task a line is about is what its sender says here, never read from its words: it is kept on the line's
				// card, and a line that crossed a newer line of its reader's on that task is delivered with a mark that says so.
				facts := shift.Facts{}

				if taskID != "" {
					t, err := s.Tasks.Get(taskID)
					if err != nil {
						return err
					}

					facts.Task = t.ID
				}

				if whenIdle {
					return a.queueSend(s, args[0], text, facts)
				}

				err := s.Send(args[0], text)

				// A line a held plan would not have: queued instead of typed, and said so.
				if queued := (*shift.SendQueued)(nil); errors.As(err, &queued) {
					fmt.Fprintln(a.Out, queued.Say(s.Crew.Location()))

					return nil
				}

				return err
			})

			// Handed over once the crew lock is let go: the same session may bring a line for this crew.
			if err == nil && across != nil {
				a.handAcross(cmd.Context(), across)
			}

			// On this node at once; to another node over the mesh, as a line to this crew's role there goes.
			if err == nil && inOrg != nil && inOrg.Node == inOrg.Me.Name {
				a.handOrg(inOrg)
			} else if err == nil && inOrg != nil {
				a.handAcross(cmd.Context(), inOrg)
			}

			return err
		},
	}

	c.Flags().BoolVar(&whenIdle, "when-idle", false, "queue the line: it goes at once when the role is up and can take it, else the ticker types it once the role is idle")
	c.Flags().StringVar(&taskID, "task", "", "the task the line is about (T-n, must exist; needs --when-idle): the line says so on its card, and when it was written before its reader's last line to you on that task, or before you were handed or had fetched it, it reaches the reader behind a [written …] mark")
	c.Flags().BoolVar(&onPurpose, "queue", false, "to another crew's dispatcher: queue the line even though that crew is not running")
	c.Flags().BoolVar(&signal, "signal", false, "to dispatcher with --when-idle: a signal (<source>: <text>, folded to one line, an identical one waiting is not queued twice, among the 20 signals); without it the line is one line with an S-id, said again until the dispatcher acks it")
	c.Flags().BoolVar(&ifUp, "if-up", false, "to dispatcher with --when-idle: a signal (as --signal) that queues nothing and exits 3 when the dispatcher is not up")
	c.Flags().StringVar(&from, "from", "", "to dispatcher with --when-idle: a signal (as --signal) from this source (default $ZMINA_ROLE, else hand)")
	c.Flags().StringVar(&key, "key", "", "to dispatcher: a report under this stable key from the calling role; an identical repeat counts instead of notifying again")
	c.Flags().StringVar(&via, "by", "", "a plugin giving the owner's answer to the question a role's turn ended on: its name, with ZMINA_PLUGIN=<name> set; needs --dialog")
	c.Flags().StringVar(&dialog, "dialog", "", "the id of the dialog event the plugin was told the question in (role:fingerprint:mark): refused unless the role is waiting on that very question; needs --by")

	return c
}
