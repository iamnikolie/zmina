package learning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/spf13/cobra"
)

// learnCarrier is the crew of this node that carries learn: the first one, in the cockpit's order, whose crew file
// turns it on. One is enough; a second one with it on counts nothing, so there is one history a node.
func (a *area) learnCarrier() *crew.Crew {
	for _, uc := range localnode.LocalCrews(a.ExtraCrew()) {
		c, err := crew.Load(uc.Path)
		if err == nil && c.Learn.On {
			return c
		}
	}

	return nil
}

// learnCrews are every crew of this user on this node, as the cockpit finds them, whether or not it turns learn on:
// counting is reading their event logs. A crew file that does not load is still counted, on this machine's clock.
func (a *area) learnCrews() []learn.Crew {
	var out []learn.Crew

	for _, uc := range localnode.LocalCrews(a.ExtraCrew()) {
		lc := learn.Crew{Key: uc.Key, Events: crew.Layout{Dir: filepath.Dir(uc.Path)}.Events(), Loc: time.Local}

		if c, err := crew.Load(uc.Path); err == nil {
			lc.Loc = c.Location()
		}

		out = append(out, lc)
	}

	return out
}

// learnBeat is the ticker's part, on the crew that carries learn: once a day, after midnight on its clock, it
// counts every crew of the node up to yesterday into the history, from the day after the last one it holds (or as far
// back as a log goes, the first time). No model, no network.
func (a *area) learnBeat(now time.Time) {
	c, err := a.LoadCrew()
	if err != nil || !c.Learn.On {
		return
	}

	if carrier := a.learnCarrier(); carrier == nil || carrier.Path != c.Path {
		return
	}

	yesterday := learn.Yesterday(now, c.Location())

	st := learn.LoadState(c)
	if st.Counted == yesterday && st.Open == nil && !learn.PassDue(c, st, now) &&
		(st.Checked == yesterday || !learn.VerdictsDue(st)) {
		return
	}

	unlock, ok := learn.Lock(c)
	if !ok {
		return
	}

	// A state that does not read is left as it is, not written over: doctor says so.
	st, err = learn.ReadState(c)
	if err != nil {
		unlock()

		return
	}

	if st.Counted != yesterday {
		added, err := a.learnCount(c, yesterday, now)
		if err != nil {
			a.logCrew(c, "learn-failed", err.Error())
		} else {
			if c.Learn.Retro != "" {
				if err := a.weeklyRetro(c, now); err != nil {
					a.logCrew(c, "learn-failed", "retrospective: "+err.Error())
				}
			}
			st.Counted = yesterday

			if added > 0 {
				a.logCrew(c, "learn-counted", fmt.Sprintf("%d crew-days up to %s", added, yesterday))
			}
		}
	}

	a.learnFollow(c, &st, now)
	st.Checked = yesterday

	if err := learn.SaveState(c, st); err != nil {
		a.logCrew(c, "learn-failed", err.Error())
	}

	unlock()

	// The week's pass is a model call in a process of its own: none while the Claude plan is held.
	if st.Counted == yesterday && learn.PassDue(c, st, now) && !budget.ClaudePlanHeld(a.App, now) {
		learn.SpawnPass(c)
	}
}

// learnCount adds to the history every day up to last it does not hold, for every crew of the node; it says how many
// rows it added. A crew's newest day, counted the morning after, carries the zmina that counted it. A crew whose clock
// is behind the carrier's is counted up to its own yesterday at now: a day still running there is never written, as a
// written day is not counted again; the next beat adds it.
func (a *area) learnCount(c *crew.Crew, last string, now time.Time) (int, error) {
	store := learn.StoreOf(c)

	have, err := store.Load()
	if err != nil {
		return 0, err
	}

	var (
		rows []learn.Row
		errs []error
	)

	for _, lc := range a.learnCrews() {
		last := min(last, learn.Yesterday(now, lc.Loc))

		first := learn.AddDays(last, -learn.Keep+1)
		if prev := learn.Last(have, lc.Key, ""); prev != "" {
			first = max(first, learn.AddDays(prev, 1))
		}

		if first > last {
			continue
		}

		got, err := learn.CountCrew(lc, first, last)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", lc.Key, err))

			continue
		}

		for i := range got {
			if got[i].Day == last {
				got[i].Version = a.Version
			}
		}

		rows = append(rows, got...)
	}

	added, err := store.Add(rows, learn.AddDays(last, 1))

	return added, errors.Join(append(errs, err)...)
}

// logCrew writes an event to a crew's log, by the ticker.
func (a *area) logCrew(c *crew.Crew, event, detail string) {
	_ = logCrewErr(c, event, detail)
}

// logCrewErr is logCrew for a line that must be written: a pass's cost, which the week's budget is read from.
func logCrewErr(c *crew.Crew, event, detail string) error {
	l := events.Log{Path: c.Layout().Events()}

	return l.Add(events.Event{Role: "zmina", Event: event, By: "ticker", Detail: detail})
}

// learnRows are the rows of every crew of this node from first to last: the history's where it has them, a count of
// the logs for the rest (so the table is there with learn off, and has today's view before the beat ran).
func (a *area) learnRows(first, last string) ([]learn.Row, []string) {
	var (
		have     []learn.Row
		problems []string
	)

	if c := a.learnCarrier(); c != nil {
		rows, err := learn.StoreOf(c).Load()
		if err != nil {
			problems = append(problems, err.Error())
		}

		for _, r := range rows {
			if r.Node == "" && r.Day >= first && r.Day <= last {
				have = append(have, r)
			}
		}
	}

	held := map[string]bool{}
	for _, r := range have {
		held[r.Crew+" "+r.Day] = true
	}

	for _, lc := range a.learnCrews() {
		got, err := learn.CountCrew(lc, first, last)
		if err != nil {
			problems = append(problems, lc.Key+": "+err.Error())

			continue
		}

		for _, r := range got {
			if !held[r.Crew+" "+r.Day] {
				have = append(have, r)
			}
		}
	}

	return have, problems
}

// peersLearn asks every peer with an address for its crews' rows, all at once; a peer that does not answer is
// missing, with why.
func peersLearn(ctx context.Context, weeks int) learn.Cells {
	me, err := localnode.Open()
	if err != nil {
		return learn.Cells{}
	}

	peers, err := me.Peers()
	if err != nil {
		return learn.Cells{Problems: []string{"mesh: " + err.Error()}}
	}

	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out learn.Cells
	)

	for _, p := range peers {
		if len(p.Addrs) == 0 {
			continue
		}

		wg.Add(1)

		go func(p mesh.Peer) {
			defer wg.Done()

			cells, err := peerLearn(ctx, p, weeks)

			mu.Lock()
			defer mu.Unlock()

			if err != nil {
				out.Problems = append(out.Problems, p.Name+": "+err.Error())

				return
			}

			out.Rows = append(out.Rows, cells.Rows...)
			for _, pr := range cells.Problems {
				out.Problems = append(out.Problems, p.Name+": "+pr)
			}
		}(p)
	}

	wg.Wait()
	slices.Sort(out.Problems)

	return out
}

func peerLearn(ctx context.Context, p mesh.Peer, weeks int) (learn.Cells, error) {
	ctx, cancel := context.WithTimeout(ctx, peercli.PeerUsageTimeout)
	defer cancel()

	var errs []error

	for _, addr := range p.Addrs {
		raw, err := peercli.RunPeer(ctx, addr, nil, "learn", "counts", "--cells", "--weeks", strconv.Itoa(weeks))
		if err != nil {
			errs = append(errs, err)

			continue
		}

		var lc learn.Cells
		if err := json.Unmarshal(raw, &lc); err != nil {
			return lc, fmt.Errorf("its zmina does not answer learn counts --cells (older than this one?): %w", err)
		}

		// A peer gives numbers and nothing else: what it called a node is replaced by its name here.
		for i := range lc.Rows {
			lc.Rows[i].Node, lc.Rows[i].Version = p.Name, ""
		}

		return lc, nil
	}

	return learn.Cells{}, peercli.FirstLine(errors.Join(errs...))
}

func init() { commands.Add(cli.GroupOwner, build((*area).learnCommand)) }

func (a *area) learnCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "learn",
		Short: "zmina's count of its own shifts: hard signals a day per crew and role, and what rose",
		Args:  cobra.NoArgs,
	}

	c.AddCommand(a.learnCountsCommand(), a.learnPassCommand(), a.learnRetroCommand(), a.learnShareCommand(), a.learnExportCommand())

	return c
}

func (a *area) learnCountsCommand() *cobra.Command {
	var (
		weeks       int
		all, asJSON bool
		cells       bool
	)

	c := &cobra.Command{
		Use:   "counts",
		Short: "Every signal week by week over every crew of this node (--all: and the mesh's), and what rose",
		Long: `Counts what the crews' event logs show of zmina going wrong — panics, state not saved, second review
rejects, tasks reopened, failed checks after a merge, stuck roles, lines said again or crossed or given back,
questions to the owner and the ones that lapsed, paused scouts, failed loop gates — over every crew of this user on
this node, week by week up to yesterday, and marks a signal that rose against its own past. It reads files only: no
model, no network (--all asks the mesh's nodes for their numbers).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			weeks = max(weeks, 1)
			last := learn.Yesterday(time.Now(), a.learnClock())
			first := learn.AddDays(last, -7*(weeks+learn.BaseWeeks)+1)

			rows, problems := a.learnRows(first, last)

			if cells {
				return json.NewEncoder(a.Out).Encode(learn.Cells{Rows: rows, Problems: problems})
			}

			if all {
				peers := peersLearn(cmd.Context(), weeks)
				rows = append(rows, peers.Rows...)
				problems = append(problems, peers.Problems...)
			}

			var snoozed map[string]int
			if carrier := a.learnCarrier(); carrier != nil {
				snoozed = learn.LoadState(carrier).Snoozed
			}

			rises := learn.Judge(rows, last, weeks, snoozed)

			if asJSON {
				return json.NewEncoder(a.Out).Encode(map[string]any{"day": last, "signals": rises, "problems": problems})
			}

			printLearn(a.Out, rows, rises, last, weeks)

			for _, p := range problems {
				fmt.Fprintln(a.Out, "missing: "+p)
			}

			return nil
		},
	}

	c.Flags().IntVar(&weeks, "weeks", 4, "how many weeks to show, the last one the seven days up to yesterday")
	c.Flags().BoolVar(&all, "all", false, "add every peer's crews through the mesh (their numbers only)")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")
	c.Flags().BoolVar(&cells, "cells", false, "print this node's rows as JSON (what a peer answers --all with)")
	_ = c.Flags().MarkHidden("cells")

	return c
}

// learnClock is the clock the days are cut on: the crew that carries learn's, else this crew's, else this machine's.
func (a *area) learnClock() *time.Location {
	if c := a.learnCarrier(); c != nil {
		return c.Location()
	}

	if c, err := a.LoadCrew(); err == nil {
		return c.Location()
	}

	return time.Local
}

// printLearn prints the table: a signal a line, its weeks oldest first, the base, the count that is a rise, and what
// the rule says; then the denominators, and the crews counted.
func printLearn(out io.Writer, rows []learn.Row, rises []learn.Rise, last string, weeks int) {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)

	head := []string{"SIGNAL"}
	for i := weeks - 1; i >= 0; i-- {
		head = append(head, "TO "+learn.AddDays(last, -7*i)[5:])
	}

	fmt.Fprintln(w, strings.Join(append(head, "BASE", "NEED", "RISE"), "\t"))

	for _, r := range rises {
		line := []string{r.Signal}
		for _, n := range r.Weeks {
			line = append(line, weekCell(n))
		}

		need := strconv.Itoa(r.Need)
		if r.Young {
			need += " young"
		}

		base := strconv.FormatFloat(r.M, 'f', 1, 64)
		if r.Hard {
			base = "-"
		}

		if r.PerUnit {
			base += " per unit"
		}

		fmt.Fprintln(w, strings.Join(append(line, base, need, riseWord(r)), "\t"))
	}

	for _, den := range learn.Dens {
		line := []string{"(" + den + ")"}

		for i := weeks - 1; i >= 0; i-- {
			n, counted := 0, false

			for _, row := range rows {
				if row.Day <= learn.AddDays(last, -7*i) && row.Day > learn.AddDays(last, -7*i-7) {
					n += row.Den[den]
					counted = true
				}
			}

			if !counted {
				n = -1
			}

			line = append(line, weekCell(n))
		}

		fmt.Fprintln(w, strings.Join(line, "\t"))
	}

	_ = w.Flush()

	crews := map[string]bool{}
	for _, r := range rows {
		where := r.Crew
		if r.Node != "" {
			where = r.Node + "/" + r.Crew
		}

		crews[where] = true
	}

	names := make([]string, 0, len(crews))
	for k := range crews {
		names = append(names, k)
	}

	sort.Strings(names)
	fmt.Fprintf(out, "crews counted: %s\n", strings.Join(names, ", "))

	for _, r := range learn.Risen(rises) {
		fmt.Fprintf(out, "rose: %s %d in the last 7 days (need %d), in %s; roles %s\n", r.Signal, r.X, r.Need,
			countsLine(r.Crews), countsLine(r.Roles))
	}
}

func weekCell(n int) string {
	if n < 0 {
		return "-"
	}

	return strconv.Itoa(n)
}

func riseWord(r learn.Rise) string {
	switch {
	case r.Snoozed:
		return "reported"
	case r.Risen:
		return "ROSE"
	case r.X > 0 && !r.Burning && r.X >= r.Need:
		return "cooled"
	}

	return ""
}

// countsLine is "a 3, b 1": the biggest first.
func countsLine(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Slice(keys, func(i, j int) bool {
		if m[keys[i]] != m[keys[j]] {
			return m[keys[i]] > m[keys[j]]
		}

		return keys[i] < keys[j]
	})

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		name := k
		if name == "" {
			name = "(crew)"
		}

		parts = append(parts, name+" "+strconv.Itoa(m[k]))
	}

	return strings.Join(parts, ", ")
}
