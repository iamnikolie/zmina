package asking

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/assign"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/execution"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/spf13/cobra"
)

func init() { commands.Add(cli.GroupOwner, build((*area).laterCommand)) }

func (a *area) laterCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "later",
		Short: "The parked list: decisions and ideas put aside to come back to, held by no role",
	}

	c.AddCommand(a.laterAddCommand(), a.laterLsCommand(), a.laterCloseCommand("done", later.Done),
		a.laterCloseCommand("drop", later.Dropped), a.laterTakeCommand(), a.laterKeepCommand(), a.laterSweepCommand(),
		a.laterSweptCommand())

	return c
}

func (a *area) laterAddCommand() *cobra.Command {
	var note, until string

	c := &cobra.Command{
		Use:   "add <text...>",
		Short: "Park something; prints its id (L-3). --until brings it back to your todo at that time",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.WithState(func(s *shift.Shift) error {
				var when time.Time

				if until != "" {
					var err error
					if when, err = alarm.When(until, s.Now(), s.Clock()); err != nil {
						return err
					}
				}

				it, err := cli.LaterStore(s.Crew).Add(later.Item{Text: strings.Join(args, " "), Note: note, By: s.By},
					s.Now())
				if err != nil {
					return err
				}

				s.Log("", "later", it.ID, "parked: "+it.Text)

				if until == "" {
					fmt.Fprintln(a.Out, it.ID)

					return nil
				}

				al, err := s.Alarms.Add(alarm.Alarm{Kind: alarm.Later, At: when, When: until, Text: it.Text,
					Later: it.ID, By: s.By}, s.Now())
				if err != nil {
					return fmt.Errorf("%s is parked, but its alarm is not set: %w", it.ID, err)
				}

				s.Log("", "alarm", it.ID, al.ID+" set: "+it.ID+" back at "+cli.AlarmTime(s, al.At))
				fmt.Fprintf(a.Out, "%s · back %s · %s\n", it.ID, cli.AlarmTime(s, al.At), al.ID)

				return nil
			})
		},
	}

	c.Flags().StringVar(&note, "note", "", "a note")
	c.Flags().StringVar(&until, "until", "", "bring it back to your todo then: "+alarm.WhenHelp)

	return c
}

func (a *area) laterLsCommand() *cobra.Command {
	var all, asJSON, full bool

	c := &cobra.Command{
		Use:   "ls",
		Short: "What is parked, oldest first; --all also the closed items",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.ReadState(func(s *shift.Shift) error {
				items, problems, err := cli.LaterStore(s.Crew).Scan()
				if err != nil {
					return err
				}

				for _, p := range problems {
					fmt.Fprintln(a.Err, "zmina: warning:", p)
				}

				out := []later.Item{}

				for _, it := range items {
					if all || it.Open() {
						out = append(out, it)
					}
				}

				if asJSON {
					return a.PrintJSON(out)
				}

				if len(out) == 0 {
					fmt.Fprintln(a.Out, "nothing parked")

					return nil
				}

				w := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)
				back := laterBack(s.Crew)

				for _, it := range out {
					line := it.ID + "\t" + txt.Age(s.Now().Sub(it.Created)) + "\t"
					if all {
						line += later.StateText(it) + "\t"
					}

					text := it.Text
					if when, ok := back[it.ID]; ok && it.Open() {
						text = "[back " + when.In(s.Crew.Location()).Format("01-02 15:04") + "] " + text
					}
					if it.Note != "" {
						text += " · " + it.Note
					}

					if !full {
						text = txt.Clip(cli.OneLine(text), 100)
					}

					line += text

					fmt.Fprintln(w, line)
				}

				if err := w.Flush(); err != nil {
					return err
				}

				if line := laterSummary(out, back, s.Now()); line != "" && !all {
					fmt.Fprintln(a.Out, line)
				}

				if line := sweepFooter(s, items); line != "" {
					fmt.Fprintln(a.Out, line)
				}

				return nil
			})
		},
	}

	c.Flags().BoolVar(&all, "all", false, "also done, dropped and taken items")
	c.Flags().BoolVar(&full, "full", false, "each item's whole text and note (default: one line)")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")

	return c
}

func (a *area) laterCloseCommand(use string, st later.State) *cobra.Command {
	var note string

	c := &cobra.Command{
		Use:   use + " <id>",
		Short: "Take an item off the list as " + string(st),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.WithState(func(s *shift.Shift) error {
				store := cli.LaterStore(s.Crew)

				// An item an open sweep lists is closed on evidence: a note that says what shows it.
				if it, err := store.Get(args[0]); err == nil {
					if err := refuseBareClose(s, it, st, note); err != nil {
						return err
					}
				}

				it, err := store.Close(args[0], st, note, s.Now())
				if err != nil {
					return err
				}

				s.Log("", "later", it.ID, string(st)+": "+it.Text)
				fmt.Fprintf(a.Out, "%s · %s\n", it.ID, it.State)

				return nil
			})
		},
	}

	c.Flags().StringVar(&note, "note", "", "a note on the item")

	return c
}

func (a *area) laterTakeCommand() *cobra.Command {
	var (
		n      ledger.NewTask
		resume bool
	)

	c := &cobra.Command{
		Use: "take <id> <role>",
		Short: "Turn a parked item into a task for a role (--repo, --worktree as in task new) and close it; " +
			"--resume starts the role on the conversation it was parked from",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.WithState(func(s *shift.Shift) error {
				role := args[1]
				if _, err := s.Role(role); err != nil {
					return err
				}

				// A retry can reuse a task claimed before the role became a pass, skipping Ledger.New.
				if why := s.Crew.TakesNoTask(role); why != "" {
					return errors.New(why)
				}

				// A task for a role the crew file places on another node is that node's ledger's, as task new says.
				if line := s.PlacedAway(role); line != "" {
					return errors.New(line)
				}

				if line := s.MovingLine(role); line != "" {
					return errors.New(line)
				}

				store := cli.LaterStore(s.Crew)

				it, err := store.Get(args[0])
				if err != nil {
					return err
				}

				if !it.Open() {
					return fmt.Errorf("%s is already %s", it.ID, later.StateText(it))
				}

				if resume {
					if err := canResume(s, it, role); err != nil {
						return err
					}
				}

				n.Execution, n.TakenFrom = "", ""
				var claimed task.Task
				if it.From != "" {
					source, readErr := s.Tasks.Get(it.From)
					if readErr != nil {
						if it.Execution != "" {
							return fmt.Errorf("parked execution source: %w", readErr)
						}
						j, err := execution.Read(s.Crew.StateDir(), it.From)
						if err != nil {
							return err
						}
						if len(j.Events) > 0 {
							return fmt.Errorf("parked execution source: %w", readErr)
						}
					} else {
						if it.Execution != "" && it.Execution != execution.Stream(source) {
							return errors.New("parked execution changed")
						}
						st, err := execution.Load(s.Crew.StateDir(), source)
						if err != nil {
							return err
						}
						if st.Seq > 0 {
							if source.State != task.Parked || source.Later != it.ID {
								return fmt.Errorf("%s is no longer parked as %s", source.ID, it.ID)
							}
							if err := worklist.ExecInputs(s).Check(source, st); err != nil {
								return err
							}
							n.Execution, n.TakenFrom = st.Task, it.ID
							claimed, err = s.ExecutionClaim(it.ID)
							if err != nil {
								return err
							}
							if claimed.ID != "" && (claimed.Role != role || !claimed.State.Active() || claimed.Execution != n.Execution) {
								return fmt.Errorf("%s already claimed by %s (%s)", it.ID, claimed.ID, claimed.Role)
							}
						}
					}
				}
				n.Role, n.Asked, n.By = args[1], it.Text, s.By
				n.Note = "from " + it.ID
				if it.Note != "" {
					n.Note += ": " + it.Note
				}

				n.Sweep, n.Review, n.AskedFor, n.Title = nil, nil, nil, ""

				// A sweep put away (task park, an idle release) is taken up as a sweep again, over what it still lists.
				if from, ok := parkedSweep(s, it); ok {
					if err := continueSweep(s, &n, it, from, role); err != nil {
						return err
					}
				}

				// A review put away is taken up as the same review again, and the task it is of follows it.
				reviewed, isReview := continueReview(s, &n, it, role)

				// The works a parked step held go on with the task it is taken as (the beat drops the parked one).
				if len(n.Works) == 0 {
					n.Works = a.parkedWorks(s, it.ID)
				}

				t := claimed
				if t.ID == "" {
					t, err = a.Ledger(s).New(n)
				} else if t.Base != "" {
					t, err = a.Ledger(s).AddWorktree(t)
				}
				if err != nil {
					// A task dropped because its worktree failed is on the ledger; the item stays parked.
					return err
				}

				if isReview {
					if err := review.Link(s, reviewed, t); err != nil {
						return err
					}
				}

				t.Checkpoint, t.HandoffIncomplete, t.Conversations = it.Checkpoint, it.Incomplete, it.Conversations
				if err := s.Tasks.Put(t); err != nil {
					return err
				}
				it.State, it.Task, it.Updated = later.Taken, t.ID, s.Now()
				if err := store.Put(it); err != nil {
					return fmt.Errorf("%s recorded, but %s is still parked: %w", t.ID, it.ID, err)
				}

				s.Log(t.Role, "later", it.ID, "taken as "+t.ID)
				fmt.Fprintf(a.Out, "%s · %s", t.ID, t.Role)

				if t.Worktree != "" {
					fmt.Fprintf(a.Out, " · worktree %s (branch %s from %s)", t.Worktree, t.Branch, t.Base)
				} else if t.Repo != "" {
					fmt.Fprintf(a.Out, " · repo %s", t.Repo)
				}

				fmt.Fprintf(a.Out, " · %s taken", it.ID)

				if resume {
					if err := s.UpWith(role, shift.UpOptions{Resume: it.Session}); err != nil {
						fmt.Fprintln(a.Out)

						return fmt.Errorf("%s recorded, but %s did not start on its conversation: %w", t.ID, role, err)
					}

					fmt.Fprintf(a.Out, " · %s up on %s", role, it.Session)
				}
				// Without --resume a seat that is down is started on the task when the crew file says reconcile: assign: on the
				// conversation the item was parked from when the task is compatible (up --task), and the start hands it out.
				// Refused, or with the key off, the packet is queued for the seat as always.
				var (
					startedOn bool
					notWhy    string
				)

				if !resume && assign.AssignStart(s, role) {
					if pane, perr := s.Tmux.Probe(role); perr == nil {
						startedOn, notWhy = assign.AssignTo(a.Err, s, t, pane)
					}
				}

				if startedOn {
					session := role
					if r, rerr := s.Role(role); rerr == nil {
						session = r.Session
					}

					fmt.Fprintf(a.Out, " · %s up as %s", role, session)

					if notWhy != "" {
						fmt.Fprintf(a.Out, " · its packet was not handed: %s", notWhy)
					}
				} else if !assign.QueuesBehind(a.Err, s, t) {
					if _, err := s.HandTask(role, t); err != nil {
						return err
					}

					// Goes now when the role is up and can take it; one just started by --resume has not booted: the beat.
					s.DeliverTo(role)

					if notWhy != "" {
						fmt.Fprintf(a.Out, " · %s not started: %s", role, notWhy)
					}
				}

				fmt.Fprintln(a.Out)

				return nil
			})
		},
	}

	c.Flags().StringVar(&n.Repo, "repo", "", "repository: a directory under the crew's dir, or a path")
	c.Flags().BoolVar(&n.Worktree, "worktree", false, "give the task its own git worktree and branch zmina/<id>")
	c.Flags().StringVar(&n.Base, "base", "", "branch or commit the worktree starts from (default: the repo's "+
		"current branch)")
	c.Flags().BoolVar(&resume, "resume", false, "start the role (down) on the conversation the item was parked "+
		"from, and queue it the new task's id")

	return c
}

// canResume checks that later take --resume can start the role on the item's conversation: the item was parked
// from a released role, it goes back to that role (or a copy of it: a conversation belongs to its directory), and
// the role is down.
func canResume(s *shift.Shift, it later.Item, role string) error {
	if it.Session == "" {
		return fmt.Errorf("%s has no conversation to resume: it was not parked from a role's task", it.ID)
	}

	base := func(name string) string { b, _, _ := strings.Cut(name, "#"); return b }
	if base(role) != base(it.Role) {
		return fmt.Errorf("%s was parked from %s; --resume continues it only there", it.ID, it.Role)
	}

	p, err := s.Tmux.Probe(role)
	if err != nil {
		return fmt.Errorf("%s: %w", role, err)
	}

	if p.State == tmux.Up {
		return fmt.Errorf("%s is up; --resume starts a role that is down (zmina down %s first)", role, role)
	}

	return nil
}

// parkedWorks is the open works of this crew, and those of other crews, that the tasks parked as item id are steps of.
func (a *area) parkedWorks(s *shift.Shift, id string) []string {
	all, err := s.Tasks.All()
	if err != nil {
		return nil
	}

	var out []string

	for _, t := range all {
		if t.State != task.Parked || later.Normalize(t.Later) != id {
			continue
		}

		for _, ref := range t.Works {
			if slices.ContainsFunc(out, func(o string) bool { return work.SameRef(o, ref) }) {
				continue
			}

			if r, err := work.ParseRef(ref); err == nil && r.Local(localnode.NodeHere(), a.CrewKey()) {
				if w, err := worklist.WorkStore(s.Crew).Get(r.ID); err != nil || !w.State.Open() {
					continue
				}
			}

			out = append(out, ref)
		}
	}

	return out
}

// laterBack is when each parked item comes back to the owner's todo (later add --until), by item id.
func laterBack(c *crew.Crew) map[string]time.Time {
	alarms, _, _ := cli.AlarmStore(c).Scan()
	out := map[string]time.Time{}

	for _, al := range alarms {
		if al.Kind == alarm.Later && al.State == alarm.Set && al.Later != "" {
			out[al.Later] = al.At
		}
	}

	return out
}

// laterSummary is one line under the list when parked items pile up: how many have no day to come back and how many
// are older than cli.ParkedAge, so the list gets taken, dropped or kept on purpose.
func laterSummary(items []later.Item, back map[string]time.Time, now time.Time) string {
	undated, old := 0, 0

	for _, it := range items {
		if !it.Open() {
			continue
		}

		if _, ok := back[it.ID]; !ok && it.Back.IsZero() {
			undated++
		}

		if now.Sub(it.Created) >= cli.ParkedAge {
			old++
		}
	}

	if old == 0 {
		return ""
	}

	return fmt.Sprintf("%d parked over %s, %d with no day to come back: take, drop or keep them", old, txt.Days(cli.ParkedAge),
		undated)
}
