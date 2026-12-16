package working

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"

	"github.com/iamnikolie/zmina/internal/acceptance"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
	"github.com/spf13/cobra"
)

func init() { commands.Add(cli.GroupOwner, build((*area).acceptanceCommand)) }

func (a *area) acceptanceCommand() *cobra.Command {
	root := &cobra.Command{Use: "acceptance", Short: "Check delivered work against approved criteria and measure its outcome"}
	for _, spec := range []struct{ name, short string }{
		{"plan", "Approve criteria, capture a baseline and require an independent review before automatic delivery"},
		{"run", "Compare the staged result with the approved baseline and save observations"},
		{"packet", "Export the inspected files and brief into a new private directory for a blind review"},
		{"review", "Record the designated reviewer's observations for this exact run"},
		{"verify", "Read and hash a local artifact named by a delivered author"},
		{"scope", "Compare approved requirements and allowed paths to the current stage"},
		{"measure", "Record a measured outcome from a named source after delivery"},
		{"show", "Show the approved plan, before and after evidence and review"},
		{"report", "Report request to confirmed outcome times and due checks across works"},
	} {
		var file, origin, artifact string
		var replace, due bool
		c := &cobra.Command{Use: spec.name + " <W-n>", Short: spec.short, Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				switch spec.name {
				case "report":
					return a.acceptanceReport(due)
				case "plan", "run":
					return a.acceptanceObserve(cmd.Context(), args[0], file, origin, spec.name == "plan", replace)
				case "review", "measure":
					return a.acceptanceWrite(args[0], file, spec.name == "review")
				default:
					return a.acceptanceRead(args[0], spec.name, artifact)
				}
			}}
		switch spec.name {
		case "plan", "review", "measure":
			c.Flags().StringVar(&file, "file", "", "a local JSON document")
			_ = c.MarkFlagRequired("file")
		case "verify":
			c.Flags().StringVar(&artifact, "artifact", "", "local file named in the handoff, relative to the crew directory")
		case "report":
			c.Use = spec.name
			c.Args = cobra.NoArgs
			c.Flags().BoolVar(&due, "due", false, "only works with pending measurements")
		}
		if spec.name == "plan" || spec.name == "run" {
			c.Flags().StringVar(&origin, "origin", "", "explicit local HTTP fixture for journeys, http://127.0.0.1:<port>")
		}
		if spec.name == "plan" {
			c.Flags().BoolVar(&replace, "replace", false, "approve a new plan and baseline, superseding prior observations")
		}
		root.AddCommand(c)
	}
	return root
}

type acceptanceView struct {
	w     work.Work
	steps []task.Task
	r     acceptance.Record
}

func (a *area) acceptanceView(s *shift.Shift, id string) (acceptanceView, error) {
	var v acceptanceView
	w, err := worklist.WorkStore(s.Crew).Get(id)
	if err != nil {
		return v, err
	}
	v.w = w
	steps, bad, err := cli.TaskStore(s.Crew).Scan()
	if err != nil {
		return v, err
	}
	if len(bad) != 0 {
		return v, errors.New("cannot establish delivery while task records are unreadable")
	}
	b := work.Book{Node: localnode.NodeHere(), Crew: a.CrewKey(), Tasks: steps}
	v.steps = b.Steps(w.ID)
	if w.Acceptance != "" {
		v.r, err = acceptance.Load(s.Crew.StateDir(), w.ID, w.Acceptance)
	}
	return v, err
}

func (a *area) writeAcceptance(s *shift.Shift, v acceptanceView, verb string) error {
	if err := acceptance.Save(s.Crew.StateDir(), &v.w, v.r); err != nil {
		return err
	}
	if err := worklist.WorkStore(s.Crew).Put(v.w); err != nil {
		return err
	}
	s.Log("", "work-acceptance", v.w.ID, verb+" "+v.w.Acceptance)
	return nil
}

// Publish a unique incomplete attempt before any stage scan or probe.
// An interrupted trial holds automatic delivery. Concurrent trials may
// publish only if their own attempt is still the active work revision.
func (a *area) beginAcceptanceTrial(id, attempt string) error {
	return a.WithState(func(s *shift.Shift) error {
		if err := a.OwnerHandIn(s, "acceptance observations"); err != nil {
			return err
		}
		w, err := worklist.WorkStore(s.Crew).Get(id)
		if err != nil {
			return err
		}
		if !w.State.Open() {
			return errors.New("need an open work")
		}
		if w.Acceptance == "" {
			return errors.New("approve an acceptance plan first")
		}
		r, err := acceptance.Load(s.Crew.StateDir(), w.ID, w.Acceptance)
		if err != nil {
			return err
		}
		r.Run, r.Review, r.Attempt = nil, nil, attempt
		return a.writeAcceptance(s, acceptanceView{w: w, r: r}, "trial-started")
	})
}

// Capture outside the state lock. Only publish if the same work, opening,
// plan and author revisions are still current under the lock.
func (a *area) acceptanceObserve(ctx context.Context, id, file, origin string, plan, replace bool) error {
	if err := a.OwnerHand("acceptance observations"); err != nil {
		return err
	}
	var p acceptance.Plan
	var attempt string
	if plan {
		if err := acceptance.Input(file, &p); err != nil {
			return err
		}
	} else {
		attempt = rand.Text()
		if err := a.beginAcceptanceTrial(id, attempt); err != nil {
			return err
		}
	}
	var v acceptanceView
	err := a.ReadState(func(s *shift.Shift) error {
		var err error
		v, err = a.acceptanceView(s, id)
		if err != nil {
			return err
		}
		if !v.w.State.Open() {
			return errors.New("need an open work")
		}
		if plan {
			if v.w.Acceptance != "" && !replace {
				return errors.New("already planned, use --replace to approve a new baseline")
			}
			if err = p.Check(v.w, s.Now()); err != nil {
				return err
			}
			if p.Reviewer != "hand" && s.Crew.Roles[p.Reviewer] == nil {
				return errors.New("reviewer must be hand or a role of this crew")
			}
			v.r = acceptance.Record{Work: v.w.ID, Brief: acceptance.Intent(v.w), Planned: s.Now(), Plan: p, Reminders: v.r.Reminders}
		} else if v.r.Attempt != attempt {
			return errors.New("acceptance trial superseded")
		}
		snap, err := acceptance.Capture(s.Crew.Dir, v.r.Plan)
		if err != nil {
			return err
		}
		var src acceptance.Source
		if !plan {
			src, err = acceptance.SourceOf(s.Crew.StateDir(), v.r.Plan, v.steps)
			if err != nil {
				return err
			}
		}
		obs, err := acceptance.Observe(ctx, v.r.Plan, snap, origin, s.Now())
		if err != nil {
			return err
		}
		if plan {
			v.r.Before = obs
		} else {
			run := v.r.Compare(v.w, v.steps, src, obs)
			v.r.Attempt = ""
			v.r.Run = &run
			v.r.Review = nil
		}
		return nil
	})
	if err != nil {
		return err
	}
	err = a.WithState(func(s *shift.Shift) error {
		if err := a.OwnerHandIn(s, "acceptance observations"); err != nil {
			return err
		}
		now, err := a.acceptanceView(s, id)
		if err != nil {
			return err
		}
		if acceptance.Binding(now.w, now.steps) != acceptance.Binding(v.w, v.steps) {
			return errors.New("work changed during observation, retry")
		}
		now.r = v.r
		if plan {
			return a.writeAcceptance(s, now, "plan")
		}
		return a.writeAcceptance(s, now, "run")
	})
	if err != nil {
		return err
	}
	if plan {
		return a.PrintJSON(v.r.Before)
	}
	if err = a.PrintJSON(v.r.Run); err != nil {
		return err
	}
	if len(v.r.Run.Failures) > 0 {
		return errors.New("acceptance failed, see saved observations")
	}
	return nil
}

func (a *area) acceptanceWrite(id, file string, review bool) error {
	var v acceptance.Judgment
	var reading acceptance.Reading
	var checked string
	if review {
		if err := acceptance.Input(file, &v); err != nil {
			return err
		}
		// The handoffs may be archived. Load them before acquiring the
		// state lock and bind the result to the exact reviewed proof.
		if err := a.ReadState(func(s *shift.Shift) error {
			view, err := a.acceptanceView(s, id)
			if err != nil {
				return err
			}
			if view.w.Acceptance == "" {
				return errors.New("no acceptance plan")
			}
			if !view.w.State.Open() {
				return errors.New("work already closed")
			}
			if s.By != view.r.Plan.Reviewer {
				return fmt.Errorf("review reserved for %s", view.r.Plan.Reviewer)
			}
			if err := view.r.Current(view.w, view.steps); err != nil {
				return err
			}
			checked = acceptance.Binding(view.w, view.steps)
			return view.r.CheckAuthors(s.Crew, view.steps)
		}); err != nil {
			return err
		}
	} else {
		if err := a.OwnerHand("acceptance measurement"); err != nil {
			return err
		}
		if err := acceptance.Input(file, &reading); err != nil {
			return err
		}
	}
	return a.WithState(func(s *shift.Shift) error {
		view, err := a.acceptanceView(s, id)
		if err != nil {
			return err
		}
		if view.w.Acceptance == "" {
			return errors.New("no acceptance plan")
		}
		if review {
			if !view.w.State.Open() {
				return errors.New("work already closed")
			}
			if view.r.Plan.Reviewer == "hand" {
				if err := a.OwnerHandIn(s, "acceptance review"); err != nil {
					return err
				}
			}
			if checked != acceptance.Binding(view.w, view.steps) {
				return errors.New("delivery changed while checking authors, review again")
			}
			before := view.r.Review
			if err = view.r.Judge(view.w, view.steps, s.By, v, s.Now()); err != nil {
				return err
			}
			if before == nil {
				if err = a.writeAcceptance(s, view, "review"); err != nil {
					return err
				}
			}
			return a.PrintJSON(view.r.Review)
		}
		before := len(view.r.Measures)
		if err = view.r.Measure(view.w, reading, s.Now()); err != nil {
			return err
		}
		if len(view.r.Measures) != before {
			if err = a.writeAcceptance(s, view, "measure"); err != nil {
				return err
			}
			view.w, err = worklist.WorkStore(s.Crew).Get(view.w.ID)
			if err != nil {
				return err
			}
		}
		if err = workops.FollowUp(s, view.w, s.Now()); err != nil {
			return err
		}
		return a.PrintJSON(acceptance.ReportFor(view.w, view.r, s.Now()))
	})
}

func (a *area) acceptanceRead(id, op, artifact string) error {
	if op != "show" {
		if err := a.OwnerHand("acceptance file access"); err != nil {
			return err
		}
	}
	return a.ReadState(func(s *shift.Shift) error {
		v, err := a.acceptanceView(s, id)
		if err != nil {
			return err
		}
		if op == "verify" {
			got, err := acceptance.AvailabilityOf(s.Crew.StateDir(), s.Crew.Dir, v.w, v.steps, v.r, artifact)
			if err != nil {
				return err
			}
			return a.PrintJSON(got)
		}
		if v.w.Acceptance == "" {
			return errors.New("no acceptance plan")
		}
		if op == "show" {
			return a.PrintJSON(struct {
				Report acceptance.Report `json:"report"`
				Record acceptance.Record `json:"record"`
			}{acceptance.ReportFor(v.w, v.r, s.Now()), v.r})
		}
		snap, err := acceptance.Capture(s.Crew.Dir, v.r.Plan)
		if err != nil {
			return err
		}
		if op == "scope" {
			change := acceptance.ScopeOf(v.w, v.r, snap)
			if err = a.PrintJSON(change); err != nil {
				return err
			}
			if change.Material {
				return errors.New("material scope change")
			}
			return nil
		}
		if !v.w.State.Open() {
			return errors.New("packet requires an open review")
		}
		if err = v.r.Current(v.w, v.steps); err != nil {
			return err
		}
		dir, err := acceptance.Packet(v.r, snap)
		if err != nil {
			return err
		}
		fmt.Fprintln(a.Out, dir)
		return nil
	})
}

func (a *area) acceptanceReport(due bool) error {
	return a.ReadState(func(s *shift.Shift) error {
		works, bad, err := worklist.WorkStore(s.Crew).Scan()
		if err != nil {
			return err
		}
		if len(bad) != 0 {
			return errors.New("incomplete work ledger")
		}
		rows := []acceptance.Report{}
		for _, w := range works {
			var r acceptance.Record
			if w.Acceptance != "" {
				r, err = acceptance.Load(s.Crew.StateDir(), w.ID, w.Acceptance)
				if err != nil {
					return err
				}
			}
			row := acceptance.ReportFor(w, r, s.Now())
			include := !due
			for _, d := range row.Checks {
				include = include || d.Pending
			}
			if include {
				rows = append(rows, row)
			}
		}
		return a.PrintJSON(rows)
	})
}
