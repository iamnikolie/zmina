package working

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/orgview"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

func init() { commands.Add(cli.GroupDispatcher, build((*area).coordCommand)) }

func (a *area) coordCommand() *cobra.Command {
	c := &cobra.Command{Use: "coord", Short: "Inspect dependencies, stop impact, coverage, delivery agreements and parallel branches"}
	for _, view := range []struct{ name, desc string }{
		{"waits", "Trace explicit waits and prerequisites, confirming cross-crew cycles twice"},
		{"impact", "Preview a role or node stop without stopping anything"},
		{"coverage", "Check declared owners, review seats, leads and task holders"},
		{"agreements", "Read offers, provider signatures and owner acceptance receipts"},
	} {
		c.AddCommand(a.coordView(view.name, view.desc))
	}
	for _, kind := range []string{"offer", "sign", "accept"} {
		c.AddCommand(a.coordWrite(kind))
	}
	c.AddCommand(a.coordSnapshot(), a.coordConflicts())
	return c
}

func coordRead(c *crew.Crew, st *shift.State, place, probe string, terms bool) (coord.Snapshot, error) {
	tasks, bad, err := cli.TaskStore(c).Scan()
	if err != nil {
		return coord.Snapshot{}, err
	}
	works, other, err := worklist.WorkStore(c).Scan()
	if err != nil {
		return coord.Snapshot{}, err
	}
	snap := coord.Ledger(place, probe, time.Now().UTC(), tasks, works)
	if n := len(bad) + len(other); n != 0 {
		snap.Problems = append(snap.Problems, fmt.Sprintf("%d unreadable task or work records", n))
	}
	st.FoldWas(c.Was())
	snap.SeatsOf(c, st)
	if terms {
		snap.Agreements, err = coord.Entries(c.StateDir(), place)
	}
	return snap, err
}

func coordLocal(file, place, probe string, terms bool) (coord.Snapshot, error) {
	c, err := crew.Load(file)
	if err != nil {
		return coord.Snapshot{}, err
	}
	l, err := shift.TryLockAs(c.StateDir(), shift.LockOpts{Verb: "coord"})
	if err != nil {
		return coord.Snapshot{}, err
	}
	defer l.Release()
	return coordRead(c, l.State, place, probe, terms)
}

// snapshot is the read end of an explicit peer request. It never follows
// links to other crews, calls providers or serializes full task records.
func (a *area) coordSnapshot() *cobra.Command {
	var probe string
	var terms bool
	c := &cobra.Command{Use: "snapshot", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if err := a.OwnerHand("coord snapshot"); err != nil {
			return err
		}
		if !mesh.ValidName(probe) {
			return errors.New("need --probe")
		}
		snap, err := coordLocal(a.CrewPath(), orgview.CoordHere(a.CrewKey()), probe, terms)
		if err != nil {
			return err
		}
		return a.PrintJSON(snap)
	}}
	c.Flags().StringVar(&probe, "probe", "", "request identifier")
	c.Flags().BoolVar(&terms, "agreements", false, "include agreement entries")
	return c
}

func coordScope(ctx context.Context, places []orgops.Place, terms bool) coord.Scope {
	type result struct {
		snap coord.Snapshot
		err  error
	}
	me, nodeErr := mesh.Open(localnode.MeshDir())
	probe := rand.Text()
	reads := orgops.AtPlaces(places, func(p orgops.Place) result {
		if p.Err != nil {
			return result{err: p.Err}
		}
		if p.File != "" {
			snap, err := coordLocal(p.File, p.Node+"/"+p.Crew, probe, terms)
			return result{snap, err}
		}
		if nodeErr != nil {
			return result{err: nodeErr}
		}
		ask, err := peercli.FarAskCtx(ctx, me, p)
		if err != nil {
			return result{err: err}
		}
		words := []string{"coord", "snapshot", "--probe", probe}
		if terms {
			words = append(words, "--agreements")
		}
		var snap coord.Snapshot
		err = ask(&snap, words...)
		return result{snap, err}
	})
	var scope coord.Scope
	for i, r := range reads {
		p := places[i]
		scope.Add(p.Node+"/"+p.Crew, probe, time.Now(), r.snap, r.err)
	}
	return scope
}
