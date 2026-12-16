package working

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/delivery"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/execution"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/spf13/cobra"
)

func init() { commands.Add(cli.GroupDispatcher, build((*area).executionCommand)) }

func (a *area) executionCommand() *cobra.Command {
	c := &cobra.Command{Use: "execution", Short: "Restore a task, replay recorded decisions or run an idempotent step"}
	c.AddCommand(a.execRead(false), a.execRead(true), a.execSave(), a.execObserve(), a.execAction(false), a.execAction(true), a.execReconcile())
	return c
}

func (a *area) execRead(replay bool) *cobra.Command {
	use, short := "resume <task>", "Restore the last cursor and pending operations, checking current inputs"
	if replay {
		use, short = "replay <task>", "Verify every recorded transition and command without calling any tool or model"
	}
	var asJSON, history bool
	c := &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		crew, err := a.LoadCrew()
		if err != nil {
			return err
		}
		ts := &task.Store{Dir: crew.Layout().Tasks(), Rename: crew.Canonical}
		id := task.Normalize(args[0])
		t, err := ts.Get(id)
		if err != nil && !replay {
			return err
		}
		if err == nil {
			id = execution.Stream(t)
		}
		j, err := execution.Read(crew.StateDir(), id)
		if err != nil {
			return err
		}
		if len(j.Events) == 0 {
			return fmt.Errorf("%s has no execution history", id)
		}
		st, err := j.Replay(replay)
		if err != nil {
			return err
		}
		var stale []string
		if replay {
			snap, err := j.Replay(false)
			if err != nil {
				return err
			}
			if execution.Digest(st) != execution.Digest(snap) {
				return errors.New("snapshot and full history disagree")
			}
		} else {
			stale = (execution.Inputs{Crew: crew, Task: ts.Get}).Stale(t, st)
			if t.State != task.Open {
				stale = append(stale, "task is "+string(t.State))
			}
		}
		var events []execution.Event
		if history {
			events = j.Events
		}
		if asJSON || history {
			return a.PrintJSON(struct {
				execution.State
				Head   string            `json:"head"`
				Review []string          `json:"review,omitempty"`
				Events []execution.Event `json:"events,omitempty"`
			}{st, j.Head, stale, events})
		}
		fmt.Fprintf(a.Out, "%s · %d events · %s\n", id, st.Seq, j.Head)
		if replay {
			fmt.Fprintln(a.Out, "replay verified · no commands executed")
		}
		if cp := st.Checkpoint; cp != nil {
			fmt.Fprintf(a.Out, "cursor: %s\nnext: %s\n", cp.Cursor, cp.Next)
		}
		for _, k := range st.Order {
			op := st.Operations[k]
			fmt.Fprintf(a.Out, "%s  %s  %s  %s\n", op.Key, op.Status, op.Token, op.Receipt)
		}
		for _, v := range stale {
			fmt.Fprintln(a.Out, "review:", v)
		}
		if len(stale) > 0 {
			return errors.New("review before resuming")
		}
		return nil
	}}
	c.Flags().BoolVar(&asJSON, "json", false, "include observations and recorded output")
	c.Flags().BoolVar(&history, "history", false, "include all ordered input events as JSON")
	return c
}

type execWrite func(*shift.Shift, task.Task, execution.State) error

func (a *area) execWrite(id, handoff string, owner bool, fn execWrite) error {
	return a.WithState(func(s *shift.Shift) error {
		t, err := s.Tasks.Get(id)
		if err != nil {
			return err
		}
		if err := s.ExecutionHolder(t); err != nil {
			return err
		}
		if line := s.MovingLine(t.Role); line != "" {
			return errors.New(line)
		}
		if owner || s.By == "hand" {
			if err := a.OwnerHandIn(s, "this execution change"); err != nil {
				return err
			}
		} else {
			if s.By != t.Role {
				return fmt.Errorf("%s belongs to %s", t.ID, t.Role)
			}
			var st ledger.Standing
			t, st, err = delivery.HoldDelivery(a.App, s, t, handoff, true)
			if err != nil {
				return err
			}
			if st.Late {
				return st.Err(t.ID)
			}
		}
		st, err := execution.Load(s.Crew.StateDir(), t)
		if err != nil {
			return err
		}
		return fn(s, t, st)
	})
}

func RecordExec(s *shift.Shift, stream string, e execution.Event) (execution.State, error) {
	e.At, e.By = s.Now().UTC(), s.By
	if e.Kind == execution.Start && s.By != "hand" && s.Crew.AutonomyBudget > 0 {
		return execution.AppendGuarded(s.Crew.StateDir(), stream, e, func() error {
			return cli.ReserveUnit(s.Crew, e.At, s.By, "effect/"+stream+"/"+e.Key)
		})
	}
	return execution.Append(s.Crew.StateDir(), stream, e)
}

func (a *area) execSave() *cobra.Command {
	var cursor, next, handoff string
	var watch, unwatch []string
	var reviewed bool
	c := &cobra.Command{Use: "save <task>", Short: "Checkpoint the workflow and pin the decisions, tasks or works it relies on", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, args []string) error {
		return a.execWrite(args[0], handoff, false, func(s *shift.Shift, t task.Task, st execution.State) error {
			in := worklist.ExecInputs(s)
			if !reviewed {
				if err := in.Check(t, st); err != nil {
					return fmt.Errorf("%w; review the new inputs and pass --revalidate", err)
				}
			}
			refs := slices.Clone(watch)
			if st.Checkpoint == nil && len(unwatch) > 0 {
				return errors.New("no pinned inputs to remove")
			}
			if st.Checkpoint != nil {
				pins := maps.Clone(st.Checkpoint.Pins)
				for _, ref := range unwatch {
					if !reviewed || ref == st.Task || pins[ref] == "" || slices.Contains(t.Works, ref) {
						return fmt.Errorf("only a reviewed, optional pin may be removed: %s", ref)
					}
					delete(pins, ref)
				}
				refs = append(refs, slices.Sorted(maps.Keys(pins))...)
			}
			cp, err := in.Capture(t, cursor, next, refs)
			if err != nil {
				return err
			}
			after, err := RecordExec(s, st.Task, execution.Event{Kind: execution.Save, Checkpoint: cp})
			if err == nil {
				fmt.Fprintf(a.Out, "%s · checkpoint %d · %s\n", st.Task, after.Seq, cp.Cursor)
			}
			return err
		})
	}}
	c.Flags().StringVar(&cursor, "cursor", "", "last completed step")
	c.Flags().StringVar(&next, "next", "", "next step after validation")
	c.Flags().StringSliceVar(&watch, "watch", nil, "pin local T-, A- or W- records")
	c.Flags().StringSliceVar(&unwatch, "unwatch", nil, "remove an optional pin after review with --revalidate")
	c.Flags().BoolVar(&reviewed, "revalidate", false, "confirm reviewed changes and refresh the input revisions")
	delivery.HandoffFlag(c, &handoff)
	return c
}

func (a *area) execObserve() *cobra.Command {
	var file, handoff string
	c := &cobra.Command{Use: "observe <task> <key>", Args: cobra.ExactArgs(2), Short: "Record a model result, decision or tool observation for offline replay", RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := cli.ReadSmallFile(file, cmd)
		if err != nil {
			return err
		}
		return a.execWrite(args[0], handoff, false, func(s *shift.Shift, t task.Task, st execution.State) error {
			_, err := RecordExec(s, st.Task, execution.Event{Kind: execution.Observe, Key: args[1], Data: string(raw)})
			if err == nil {
				fmt.Fprintf(a.Out, "%s · recorded %s\n", t.ID, args[1])
			}
			return err
		})
	}}
	c.Flags().StringVar(&file, "file", "-", "UTF-8 input or - for stdin")
	delivery.HandoffFlag(c, &handoff)
	return c
}

func (a *area) execLock(taskID string) (string, func(), error) {
	c, err := a.LoadCrew()
	if err != nil {
		return "", nil, err
	}
	t, err := (&task.Store{Dir: c.Layout().Tasks(), Rename: c.Canonical}).Get(taskID)
	if err != nil {
		return "", nil, err
	}
	id := execution.Stream(t)
	unlock, err := execution.Acquire(c.StateDir(), id)
	return id, unlock, err
}

func (a *area) execAction(undo bool) *cobra.Command {
	var timeout time.Duration
	var handoff, receipt, input string
	name, short := "run", "Run a caller-supplied operation once, retaining its receipt"
	if undo {
		name, short = "undo", "Compensate the last effect, binding the reversal to the recorded receipt"
	}
	c := &cobra.Command{Use: name + " <task> <key> -- <program> [args...]", Short: short, Args: cobra.MinimumNArgs(3), RunE: func(cmd *cobra.Command, args []string) error {
		if cmd.ArgsLenAtDash() != 2 || timeout <= 0 {
			return errors.New("use a positive timeout and -- before the adapter program")
		}
		id, unlock, err := a.execLock(args[0])
		if err != nil {
			return err
		}
		defer unlock()
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		key, original, reference := args[1], "", ""
		if undo {
			key, original = "undo:"+key, key
		}
		digest := execution.Digest([]any{cwd, args[2:], input, receipt})
		var op execution.Operation
		err = a.execWrite(args[0], handoff, undo, func(s *shift.Shift, t task.Task, st execution.State) error {
			if id != st.Task {
				return errors.New("execution changed while waiting for lock")
			}
			if undo {
				orig := st.Operations[original]
				if receipt == "" || orig.Status != execution.Applied || receipt != orig.Receipt {
					return errors.New("pass the matching original --receipt")
				}
				reference = orig.ID
			}
			old, ok := st.Operations[key]
			if ok {
				if old.Input != digest || old.Undo != original {
					return errors.New("this key names a different operation")
				}
				switch old.Status {
				case execution.Applied:
					if !undo && st.Operations["undo:"+key].Status == execution.Applied {
						return errors.New("operation was compensated, choose a new key for a new effect")
					}
					op = old
					return nil
				case execution.Pending:
					return fmt.Errorf("unknown outcome of %s, reconcile %s before retrying", key, old.Token)
				}
			}
			if !undo {
				if t.State != task.Open {
					return fmt.Errorf("task is %s", t.State)
				}
				if err := worklist.ExecInputs(s).Check(t, st); err != nil {
					return err
				}
			}
			after, err := RecordExec(s, id, execution.Event{Kind: execution.Start, Key: key, Input: digest, Undo: original})
			if err == nil {
				op = after.Operations[key]
			}
			return err
		})
		if err != nil {
			return err
		}
		if op.Status == execution.Applied {
			return a.PrintJSON(op)
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
		defer cancel()
		output, err := execution.Run(ctx, args[2:], op, reference)
		if err != nil {
			return fmt.Errorf("outcome uncertain for %s (%s), reconcile after checking the target: %w", key, op.Token, err)
		}
		err = a.WithState(func(s *shift.Shift) error {
			after, err := RecordExec(s, id, execution.Event{Kind: execution.Finish, Key: key, Token: op.Token, Receipt: execution.Digest([]string{op.Token, output}), Data: output})
			if err == nil {
				op = after.Operations[key]
			}
			return err
		})
		if err != nil {
			return fmt.Errorf("verify receipt of %s before retry: %w", op.Token, err)
		}
		return a.PrintJSON(op)
	}}
	c.Flags().DurationVar(&timeout, "timeout", 5*time.Minute, "operation deadline")
	c.Flags().StringVar(&input, "input-revision", "", "digest or version of any additional immutable inputs")
	if undo {
		c.Flags().StringVar(&receipt, "receipt", "", "original receipt being reversed")
	} else {
		delivery.HandoffFlag(c, &handoff)
	}
	return c
}

func (a *area) execReconcile() *cobra.Command {
	var token, evidence string
	c := &cobra.Command{Use: "reconcile <task> <key> applied|absent", Args: cobra.ExactArgs(3), Short: "Record the confirmed outcome of an interrupted effect (owner)", RunE: func(_ *cobra.Command, args []string) error {
		if token == "" || strings.TrimSpace(evidence) == "" || args[2] != "applied" && args[2] != "absent" {
			return errors.New("supply applied or absent, the --token and --evidence")
		}
		id, unlock, err := a.execLock(args[0])
		if err != nil {
			return err
		}
		defer unlock()
		return a.execWrite(args[0], "", true, func(s *shift.Shift, t task.Task, st execution.State) error {
			if id != st.Task {
				return errors.New("execution changed during reconciliation")
			}
			kind := execution.Finish
			if args[2] == "absent" {
				kind = execution.Absent
			}
			old := st.Operations[args[1]]
			if old.Token == token && old.Status == args[2] && old.Receipt == evidence {
				return a.PrintJSON(old)
			}
			after, err := RecordExec(s, id, execution.Event{Kind: kind, Key: args[1], Token: token, Receipt: evidence})
			if err != nil {
				return err
			}
			return a.PrintJSON(after.Operations[args[1]])
		})
	}}
	c.Flags().StringVar(&token, "token", "", "attempt token from the unresolved operation")
	c.Flags().StringVar(&evidence, "evidence", "", "verified external receipt or proof of absence")
	return c
}
