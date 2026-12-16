package learning

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/orgview"
	"github.com/iamnikolie/zmina/internal/cli/ops/worklist"
	"github.com/iamnikolie/zmina/internal/coord"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/crewname"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/retro"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/spf13/cobra"
)

func (a *area) learnRetroCommand() *cobra.Command {
	var week, org, probe string
	var n int
	var asJSON bool
	c := &cobra.Command{
		Use: "retro", Short: "Review completed weeks, repeated defects, policy signals, automation candidates and open debt",
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.OwnerHand("learn retro"); err != nil {
				return err
			}
			now := time.Now().UTC()
			w, err := retro.Weeks(now, week, n)
			if err != nil {
				return err
			}
			if probe != "" {
				if org != "" || !mesh.ValidName(probe) {
					return errors.New("invalid request for one retrospective")
				}
				summary, err := retroLocal(a.CrewPath(), orgview.CoordHere(a.CrewKey()), probe, w, now)
				if err != nil {
					return err
				}
				return a.PrintJSON(summary)
			}
			report, err := a.retroReport(cmd.Context(), org, w, now, true)
			if err != nil {
				return err
			}
			if asJSON {
				return a.PrintJSON(report)
			}
			a.printRetro(report)
			return nil
		},
	}
	c.Flags().StringVar(&week, "week", "", "Monday of the last completed UTC week to review")
	c.Flags().IntVar(&n, "weeks", 4, "number of completed weeks, 1 to 16")
	c.Flags().StringVar(&org, "org", "", "read all members of this organization, including declared peers")
	c.Flags().BoolVar(&asJSON, "json", false, "print structured evidence")
	c.Flags().StringVar(&probe, "probe", "", "request identifier")
	_ = c.Flags().MarkHidden("probe")
	return c
}

// Collect the ledger under the ordinary state lock. Do not hold it while
// reading rotated events, analyzing evidence or waiting on another crew.
func retroLedgers(c *crew.Crew, place string) (in retro.Input, bad int, err error) {
	l, err := shift.TryLockAs(c.StateDir(), shift.LockOpts{Verb: "learn retro"})
	if err != nil {
		return in, 0, err
	}
	defer l.Release()
	var problems []string
	in.Tasks, problems, err = cli.TaskStore(c).Scan()
	if err != nil {
		return in, 0, err
	}
	bad += len(problems)
	in.Works, problems, err = worklist.WorkStore(c).Scan()
	if err != nil {
		return in, 0, err
	}
	bad += len(problems)
	in.Asks, problems, err = cli.AskStore(c).Scan()
	if err != nil {
		return in, 0, err
	}
	bad += len(problems)
	in.Later, problems, err = cli.LaterStore(c).Scan()
	if err != nil {
		return in, 0, err
	}
	bad += len(problems)
	in.Entries, err = coord.Entries(c.StateDir(), place)
	in.DefaultCheck = c.DoneCheck != nil && !c.DoneCheck.Off()
	return in, bad, err
}

func retroLocal(path, place, probe string, w retro.Window, now time.Time) (retro.Crew, error) {
	c, err := crew.Load(path)
	if err != nil {
		return retro.Crew{}, err
	}
	in, bad, err := retroLedgers(c, place)
	if err != nil {
		return retro.Crew{}, err
	}
	var unreadable int
	in.Events, unreadable, err = cli.EventLog(c).Scan(events.Filter{})
	if err != nil {
		return retro.Crew{}, err
	}
	result := retro.Analyze(place, probe, w, now, in)
	if unreadable > 0 {
		result.Problems = append(result.Problems, fmt.Sprintf("%d unreadable event lines, automation candidates withheld", unreadable))
		result.Procedures = nil
	}
	if bad > 0 {
		result.Problems = append(result.Problems, fmt.Sprintf("%d unreadable ledger records, automation candidates withheld", bad))
		result.Procedures = nil
	}
	return result, nil
}

func (a *area) retroReport(ctx context.Context, org string, w retro.Window, now time.Time, peers bool) (retro.Report, error) {
	if org == "" {
		c, err := retroLocal(a.CrewPath(), orgview.CoordHere(a.CrewKey()), "", w, now)
		if err != nil {
			return retro.Report{}, err
		}
		return retro.Collect(org, w, now, []retro.Crew{c}, nil), nil
	}
	o, err := crewname.OpenOrg(org)
	if err != nil {
		return retro.Report{}, err
	}
	type result struct {
		crew   retro.Crew
		reason string
	}
	probe := rand.Text()
	reads := orgops.AtPlaces(o.Places, func(p orgops.Place) result {
		place := p.Node + "/" + p.Crew
		if p.Err != nil {
			return result{reason: "ambiguous or missing crew file"}
		}
		if p.File != "" {
			c, err := retroLocal(p.File, place, "", w, now)
			if err != nil {
				return result{reason: "local ledger unavailable or busy"}
			}
			return result{crew: c}
		}
		if !peers {
			return result{reason: "remote member excluded from local archive"}
		}
		if o.Me == nil {
			return result{reason: "mesh unavailable"}
		}
		ask, err := peercli.FarAskCtx(ctx, o.Me, p)
		if err != nil {
			return result{reason: "peer unavailable"}
		}
		var c retro.Crew
		n := int(w.End.Sub(w.Start) / (7 * 24 * time.Hour))
		err = ask(&c, "learn", "retro", "--week", w.End.AddDate(0, 0, -7).Format(time.DateOnly), "--weeks", strconv.Itoa(n), "--probe", probe)
		if err != nil || c.Validate(place, probe, w, time.Now()) != nil {
			return result{reason: "peer unavailable, stale or incompatible"}
		}
		c.Probe = ""
		return result{crew: c}
	})
	var crews []retro.Crew
	var missing []string
	for i, r := range reads {
		p := o.Places[i]
		if r.reason != "" {
			missing = append(missing, p.Node+"/"+p.Crew+": "+r.reason)
			if !peers && (p.File != "" || p.Err != nil) {
				return retro.Report{}, errors.New(missing[len(missing)-1])
			}
		} else {
			crews = append(crews, r.crew)
		}
	}
	return retro.Collect(org, w, now, crews, missing), nil
}

func (a *area) weeklyRetro(c *crew.Crew, now time.Time) error {
	dir, name := learn.Dir(c), c.Learn.Retro
	w, err := retro.Weeks(now, "", 4)
	if err != nil {
		return err
	}
	if exists, err := retro.Existing(dir, name, w); err != nil || exists {
		return err
	}
	report, err := a.retroReport(context.Background(), name, w, now.UTC(), false)
	if err != nil {
		return err
	}
	return retro.Archive(dir, report)
}

func (a *area) printRetro(r retro.Report) {
	fmt.Fprintf(a.Out, "Completed weeks UTC · %d crew locations · current backlog at %s\n", len(r.Crews), r.At.UTC().Format(time.RFC3339))
	for _, p := range r.Problems {
		fmt.Fprintln(a.Out, "partial ·", p)
	}
	for _, week := range r.Totals {
		fmt.Fprintf(a.Out, "%s · %d tasks done · %d works finished · %d accepted · %d open decisions (%d aging) · %d deferred lists · %d new findings · %d/%d event days\n", week.Monday, week.Done, week.Delivered, week.Accepted, week.Decisions, week.Overdue, week.Technical, week.Findings, week.EventDays, 7*len(r.Crews))
		if len(week.Signals) > 0 {
			fmt.Fprintln(a.Out, "  signals ·", countsLine(week.Signals))
		}
	}
	for _, c := range r.Crews {
		fmt.Fprintf(a.Out, "%s · finished in window [%s] · open works [%s] · owner decisions [%s]\n", c.Place, strings.Join(c.Finished, ", "), strings.Join(c.Commitments, ", "), strings.Join(c.OpenDecisions, ", "))
		for _, group := range []struct {
			name string
			rows []retro.Evidence
		}{{"brief", c.Briefs}, {"policy", c.Policies}, {"automation candidate", c.Procedures}} {
			for _, e := range group.rows {
				fmt.Fprintf(a.Out, "  %s · %s · %d over %d days [%s]", group.name, strings.TrimSpace(e.Kind+" "+e.Role), e.Count, e.Days, strings.Join(e.Examples, ", "))
				if group.name == "brief" && e.Kind != "work has no concrete done condition" {
					fmt.Fprintf(a.Out, " · rework %d/%d", e.Reworked, e.Count)
					if e.Other > 0 {
						fmt.Fprintf(a.Out, " vs %d/%d", e.OtherReworked, e.Other)
					}
				}
				fmt.Fprintln(a.Out, " ·", e.Suggestion)
			}
		}
		for _, d := range c.Debt {
			fmt.Fprintf(a.Out, "  debt · %s · %s since %s · %d · rework [%s] · linked decisions [%s]\n", d.ID, d.Kind, d.Since.UTC().Format(time.DateOnly), d.Count, strings.Join(d.Rework, ", "), strings.Join(d.Decisions, ", "))
		}
	}
}
