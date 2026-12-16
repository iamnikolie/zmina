package learning

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli/ops/itemview"
	"github.com/iamnikolie/zmina/internal/cli/ops/orgview"
	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

func readShareSource(c *crew.Crew, id string) (lesson.Lesson, error) {
	l, err := shift.TryLockAs(c.StateDir(), shift.LockOpts{Verb: "learn share"})
	if err != nil {
		return lesson.Lesson{}, err
	}
	defer l.Release()
	return itemview.LessonStore(c).Get(id)
}

func verifiedLesson(ctx context.Context, path, place, id, probe string) (lesson.Export, error) {
	c, err := crew.Load(path)
	if err != nil {
		return lesson.Export{}, err
	}
	source, err := readShareSource(c, id)
	if err != nil {
		return lesson.Export{}, err
	}
	export, err := lesson.ShareProof(ctx, c, source, place, probe, time.Now().UTC())
	if err != nil {
		return lesson.Export{}, err
	}
	current, err := readShareSource(c, id)
	if err != nil || !reflect.DeepEqual(source, current) {
		return lesson.Export{}, errors.New("source lesson changed while checking it")
	}
	return export, nil
}

func (a *area) learnExportCommand() *cobra.Command {
	var probe string
	c := &cobra.Command{Use: "export-lesson LS-n", Hidden: true, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.OwnerHand("learn export-lesson"); err != nil {
				return err
			}
			if !mesh.ValidName(probe) {
				return errors.New("need --probe")
			}
			export, err := verifiedLesson(cmd.Context(), a.CrewPath(), orgview.CoordHere(a.CrewKey()), args[0], probe)
			if err != nil {
				return err
			}
			return a.PrintJSON(export)
		}}
	c.Flags().StringVar(&probe, "probe", "", "request identifier")
	return c
}

type ShareResult struct {
	Source  lesson.Export `json:"source"`
	To      string        `json:"to"`
	Role    string        `json:"role"`
	Receipt string        `json:"receipt"`
	LocalID string        `json:"local_id,omitempty"`
	State   lesson.State  `json:"state,omitempty"`
	Added   bool          `json:"added"`
}

func (a *area) readShare(ctx context.Context, place, id, probe string) (lesson.Export, error) {
	places, err := orgview.CoordPlaces(a.App, []string{place}, "", false)
	if err != nil {
		return lesson.Export{}, err
	}
	p := places[0]
	if p.Err != nil {
		return lesson.Export{}, p.Err
	}
	name := p.Node + "/" + p.Crew
	if name == orgview.CoordHere(a.CrewKey()) {
		return lesson.Export{}, errors.New("select a different source crew")
	}
	if p.File != "" {
		return verifiedLesson(ctx, p.File, name, id, probe)
	}
	me, err := mesh.Open(localnode.MeshDir())
	if err != nil {
		return lesson.Export{}, err
	}
	ask, err := peercli.FarAskCtx(ctx, me, p)
	if err != nil {
		return lesson.Export{}, err
	}
	var x lesson.Export
	if err := ask(&x, "learn", "export-lesson", id, "--probe", probe); err != nil {
		return lesson.Export{}, errors.New("verified lesson unavailable from peer")
	}
	return x, nil
}

func (a *area) receiveShare(x lesson.Export, place, id, probe, role, approve string) (ShareResult, error) {
	s, err := a.NewShift()
	if err != nil {
		return ShareResult{}, err
	}
	l, err := shift.TryLockAs(s.Crew.StateDir(), shift.LockOpts{Verb: "learn share"})
	if err != nil {
		return ShareResult{}, err
	}
	defer l.Release()
	s.State = l.State
	s.FoldWas()
	a.ActAs(s)
	if err := a.OwnerHandIn(s, "learn share"); err != nil {
		return ShareResult{}, err
	}
	if _, err := s.Crew.Role(role); err != nil {
		return ShareResult{}, err
	}
	now := time.Now().UTC()
	if x.At.Before(now.Add(-coord.Fresh)) || x.At.After(now.Add(coord.ClockSkew)) {
		return ShareResult{}, errors.New("stale lesson preview")
	}
	if err := x.Check(s.Crew, place, id, probe); err != nil {
		return ShareResult{}, err
	}
	x.Probe = ""
	to := orgview.CoordHere(a.CrewKey())
	r := ShareResult{Source: x, To: to, Role: role, Receipt: x.Receipt(to, role)}
	if approve == "" {
		return r, nil
	}
	saved, added, err := itemview.LessonStore(s.Crew).Receive(x, to, role, approve, now)
	if err != nil {
		return ShareResult{}, err
	}
	r.LocalID, r.State, r.Added = saved.ID, saved.State, added
	return r, nil
}

func (a *area) learnShareCommand() *cobra.Command {
	var role, approve string
	var asJSON bool
	c := &cobra.Command{Use: "share [node/]crew LS-n", Short: "Preview a verified rule from another crew and optionally file it for local triage", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.OwnerHand("learn share"); err != nil {
				return err
			}
			if role == "" {
				return errors.New("name the destination role with --as")
			}
			node, _, _ := strings.Cut(orgview.CoordHere(a.CrewKey()), "/")
			place, err := coord.Place(args[0], node)
			if err != nil {
				return err
			}
			id, probe := lesson.Normalize(args[1]), rand.Text()
			if !lesson.ValidID(id) {
				return errors.New("need a lesson ID")
			}
			x, err := a.readShare(cmd.Context(), place, id, probe)
			if err != nil {
				return err
			}
			result, err := a.receiveShare(x, place, id, probe, role, approve)
			if err != nil {
				return err
			}
			if asJSON {
				return a.PrintJSON(result)
			}
			fmt.Fprintf(a.Out, "%s %s at %s · %s\n%s\n", x.Place, x.ID, x.Commit, x.Applies, x.Rule)
			if result.LocalID == "" {
				fmt.Fprintf(a.Out, "Preview for %s/%s · repeat with --approve %s to file for local lesson triage\n", result.To, result.Role, result.Receipt)
			} else {
				fmt.Fprintf(a.Out, "%s/%s · %s (%s)\n", result.To, result.Role, result.LocalID, result.State)
			}
			return nil
		}}
	c.Flags().StringVar(&role, "as", "", "existing destination role")
	c.Flags().StringVar(&approve, "approve", "", "exact receipt from the preview")
	c.Flags().BoolVar(&asJSON, "json", false, "structured preview or candidate receipt")
	return c
}
