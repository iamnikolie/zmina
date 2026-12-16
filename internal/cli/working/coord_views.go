package working

import (
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/ops/orgview"
	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

func (a *area) coordView(view, desc string) *cobra.Command {
	var include []string
	var org, role, node string
	var asJSON bool
	c := &cobra.Command{Use: view, Short: desc, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		terms := view == "agreements"
		if terms || len(include) > 0 || org != "" {
			if err := a.OwnerHand("coord " + view); err != nil {
				return err
			}
		}
		places, err := orgview.CoordPlaces(a.App, include, org, true)
		if err != nil {
			return err
		}
		scope := coordScope(cmd.Context(), places, terms)
		if len(scope.Snapshots) == 0 {
			return fmt.Errorf("no readable crews: %s", strings.Join(scope.Problems, ", "))
		}
		now := time.Now()
		g := scope.Graph()
		if view == "waits" && len(g.Cycles) > 0 && len(g.Sources) > 1 {
			scope.ConfirmCycles(&g, coordScope(cmd.Context(), places, false))
		}
		if !asJSON {
			for _, src := range g.Sources {
				fmt.Fprintf(a.Out, "%s · read %s\n", src.Place, src.Read.Format(time.RFC3339))
			}
			problems := scope.Problems
			if view == "waits" || view == "impact" {
				problems = g.Problems
			}
			for _, p := range problems {
				fmt.Fprintln(a.Out, "unknown ·", p)
			}
		}
		switch view {
		case "waits":
			if asJSON {
				return a.PrintJSON(g)
			}
			for _, e := range g.Edges {
				fmt.Fprintf(a.Out, "%s -> %s · %s · %s\n", e.From, e.To, e.Kind, e.Status)
			}
			for _, path := range g.Cycles {
				fmt.Fprintln(a.Out, "circular wait ·", strings.Join(path, " -> "))
			}
			fmt.Fprintf(a.Out, "%d dependencies · %d confirmed cycles in scope\n", len(g.Edges), len(g.Cycles))
		case "coverage":
			rows := scope.Coverage(now)
			if asJSON {
				return a.PrintJSON(struct {
					Sources  []coord.Source   `json:"sources"`
					Problems []string         `json:"problems"`
					Duties   []coord.Coverage `json:"duties"`
				}{g.Sources, scope.Problems, rows})
			}
			for _, row := range rows {
				fmt.Fprintf(a.Out, "%s · %s · %s · %s\n", row.Status, row.Place, row.Name, strings.Join(row.Evidence, ", "))
			}
		case "impact":
			r, err := scope.Impact(orgview.CoordHere(a.CrewKey()), role, node, now)
			if err != nil {
				return err
			}
			if asJSON {
				return a.PrintJSON(r)
			}
			for _, seat := range r.Seats {
				fmt.Fprintf(a.Out, "%s · %s · queued %d · in flight %d · unacked %d · failed %d\n", seat.Ref, seat.State, seat.Queued, seat.InFlight, seat.Unacked, seat.Failed)
			}
			for _, ref := range r.Held {
				fmt.Fprintln(a.Out, "held ·", ref)
			}
			for _, e := range r.Dependents {
				fmt.Fprintf(a.Out, "dependent · %s -> %s · %s\n", e.From, e.To, e.Kind)
			}
			for _, gap := range r.Gaps {
				fmt.Fprintf(a.Out, "coverage lost · %s · %s · %s\n", gap.Place, gap.Name, gap.Status)
			}
			fmt.Fprintf(a.Out, "preview only · %d seats · %d held · %d dependents in scope\n", len(r.Seats), len(r.Held), len(r.Dependents))
		case "agreements":
			rows := scope.Agreements(now)
			if asJSON {
				return a.PrintJSON(struct {
					Sources    []coord.Source    `json:"sources"`
					Problems   []string          `json:"problems"`
					Agreements []coord.Agreement `json:"agreements"`
				}{g.Sources, scope.Problems, rows})
			}
			for _, r := range rows {
				late := ""
				if r.AcceptedLate {
					late = " · accepted after deadline"
				}
				if r.Overdue {
					late = " · overdue"
				}
				fmt.Fprintf(a.Out, "%s · %s%s · %s -> %s · by %s\n  deliver %q · accept when %q\n  --terms %s\n", r.Key, r.Status, late, r.Consumer, r.Provider, r.By.Format(time.RFC3339), r.Deliver, r.Criterion, r.Digest)
				if r.Status == "ready" {
					fmt.Fprintln(a.Out, "  --revision", r.Revision)
				}
				if r.Proof != "" {
					fmt.Fprintf(a.Out, "  receipt %s · %s · %q\n", r.Accepted.Format(time.RFC3339), r.ReceiptRevision, r.Proof)
				}
			}
			fmt.Fprintf(a.Out, "%d agreements in scope\n", len(rows))
		}
		return nil
	}}
	c.Flags().StringArrayVar(&include, "include", nil, "also read [node/]crew (repeatable)")
	c.Flags().StringVar(&org, "org", "", "also read all places declared in this organization")
	c.Flags().BoolVar(&asJSON, "json", false, "structured report including sources and incomplete reads")
	if view == "impact" {
		c.Flags().StringVar(&role, "role", "", "one seat of this crew, including an explicit copy")
		c.Flags().StringVar(&node, "node", "", "one node across the selected crews")
		c.MarkFlagsMutuallyExclusive("role", "node")
		c.MarkFlagsOneRequired("role", "node")
	}
	return c
}

func (a *area) coordWrite(kind string) *cobra.Command {
	var action coord.Action
	var other, by string
	var asJSON bool
	use, desc, n := kind+" <key>", "Sign a delivery offer on its provider crew", 1
	switch kind {
	case "offer":
		use += " <waiting-id>"
		desc = "Offer delivery terms for an existing cross-crew wait"
		n++
	case "accept":
		desc = "Record acceptance of the signed delivery revision on its consumer crew"
	}
	c := &cobra.Command{Use: use, Short: desc, Args: cobra.ExactArgs(n), RunE: func(cmd *cobra.Command, args []string) error {
		if err := a.OwnerHand("coord " + kind); err != nil {
			return err
		}
		action.Kind, action.Key, action.Local = kind, args[0], orgview.CoordHere(a.CrewKey())
		if kind == "offer" {
			action.Source = args[1]
			d, err := time.Parse(time.RFC3339, by)
			if err != nil {
				return fmt.Errorf("--by needs an RFC3339 deadline including zone")
			}
			action.By = d
		}
		places, err := orgview.CoordPlaces(a.App, []string{other}, "", false)
		if err != nil {
			return err
		}
		p := places[0]
		action.Other = p.Node + "/" + p.Crew
		if action.Local == action.Other {
			return fmt.Errorf("--with must name a different place")
		}
		scope := coordScope(cmd.Context(), places, true)
		if len(scope.Problems) > 0 {
			return fmt.Errorf("%s", strings.Join(scope.Problems, ", "))
		}
		entry, fresh, err := a.recordAgreement(scope, action)
		if err != nil {
			return err
		}
		if asJSON {
			return a.PrintJSON(entry)
		}
		status := "recorded"
		if !fresh {
			status = "already recorded"
		}
		fmt.Fprintf(a.Out, "%s · %s %s · %s -> %s · --terms %s\n", entry.Key, kind, status, entry.Consumer, entry.Provider, entry.Digest)
		return nil
	}}
	c.Flags().StringVar(&other, "with", "", "other [node/]crew to read")
	c.Flags().BoolVar(&asJSON, "json", false, "print the saved entry")
	if kind == "offer" {
		c.Flags().StringVar(&by, "by", "", "delivery deadline in RFC3339 including zone")
		c.Flags().StringVar(&action.Deliver, "deliver", "", "deliverable")
		c.Flags().StringVar(&action.Criterion, "criterion", "", "acceptance criterion")
	} else {
		c.Flags().StringVar(&action.Digest, "terms", "", "exact offer digest from coord agreements")
	}
	if kind == "accept" {
		c.Flags().StringVar(&action.Revision, "revision", "", "delivery revision from coord agreements")
		c.Flags().StringVar(&action.Proof, "proof", "", "how the criterion was checked")
	}
	return c
}

func (a *area) recordAgreement(scope coord.Scope, action coord.Action) (coord.Entry, bool, error) {
	c, err := crew.Load(a.CrewPath())
	if err != nil {
		return coord.Entry{}, false, err
	}
	l, err := shift.Lock(c.StateDir())
	if err != nil {
		return coord.Entry{}, false, err
	}
	defer l.Release()
	if action.Local != orgview.CoordHere(a.CrewKey()) {
		return coord.Entry{}, false, fmt.Errorf("crew address changed, retry")
	}
	local, err := coordRead(c, l.State, action.Local, "local", true)
	if err != nil {
		return coord.Entry{}, false, err
	}
	scope.Add(action.Local, "local", time.Now(), local, nil)
	e, fresh, err := scope.Plan(action, time.Now().UTC())
	if err != nil || !fresh {
		return e, false, err
	}
	return e, true, e.Save(c.StateDir(), action.Local)
}
