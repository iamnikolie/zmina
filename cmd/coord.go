package cmd

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

func init() { register(groupDispatcher, (*app).coordCommand) }

func (a *app) coordCommand() *cobra.Command {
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

func (a *app) coordHere() string { return txt.IfEmpty(cli.NodeHere(), "here") + "/" + a.CrewKey() }

// Canonicalize an explicit name for this ledger to the same T-ID the
// existing local waiter and the cycle guard recognize. Leave people alone.
func (a *app) coordWait(on string) string {
	here := a.coordHere()
	ref, ok := coord.Ref(here, on)
	if ok && strings.HasPrefix(ref, here+"/") && task.ValidID(strings.TrimPrefix(ref, here+"/")) {
		return strings.TrimPrefix(ref, here+"/")
	}
	return on
}

func coordRead(c *crew.Crew, st *shift.State, place, probe string, terms bool) (coord.Snapshot, error) {
	tasks, bad, err := cli.TaskStore(c).Scan()
	if err != nil {
		return coord.Snapshot{}, err
	}
	works, other, err := cli.WorkStore(c).Scan()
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
func (a *app) coordSnapshot() *cobra.Command {
	var probe string
	var terms bool
	c := &cobra.Command{Use: "snapshot", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if err := a.OwnerHand("coord snapshot"); err != nil {
			return err
		}
		if !mesh.ValidName(probe) {
			return errors.New("need --probe")
		}
		snap, err := coordLocal(a.CrewPath(), a.coordHere(), probe, terms)
		if err != nil {
			return err
		}
		return a.PrintJSON(snap)
	}}
	c.Flags().StringVar(&probe, "probe", "", "request identifier")
	c.Flags().BoolVar(&terms, "agreements", false, "include agreement entries")
	return c
}

// coordPlaces follows only places the caller explicitly includes. Ledger
// text never supplies a command, address, selection or file to read.
func (a *app) coordPlaces(include []string, org string, local bool) ([]orgops.Place, error) {
	here := a.coordHere()
	node, key, _ := strings.Cut(here, "/")
	places := map[string]orgops.Place{}
	if local {
		places[here] = orgops.Place{Node: node, Crew: key, File: a.CrewPath()}
	}
	if org != "" {
		o, err := openOrg(org)
		if err != nil {
			return nil, err
		}
		for _, p := range o.places {
			name := p.Node + "/" + p.Crew
			if name != here {
				places[name] = p
			}
		}
	}
	for _, raw := range include {
		name, err := coord.Place(raw, node)
		if err != nil {
			return nil, err
		}
		if _, exists := places[name]; exists {
			continue
		}
		n, k, _ := strings.Cut(name, "/")
		p := orgops.Place{Node: n, Crew: k}
		if n == node {
			crewFile, err := cli.LocalCrew(k)
			p.File, p.Err = crewFile.Path, err
		}
		places[name] = p
	}
	var out []orgops.Place
	for _, name := range slices.Sorted(maps.Keys(places)) {
		out = append(out, places[name])
	}
	return out, nil
}

func coordScope(ctx context.Context, places []orgops.Place, terms bool) coord.Scope {
	type result struct {
		snap coord.Snapshot
		err  error
	}
	me, nodeErr := mesh.Open(cli.MeshDir())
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
		ask, err := farAskCtx(ctx, me, p)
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
