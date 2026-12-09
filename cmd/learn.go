package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/learn"
	"github.com/iamnikolie/zmina/internal/mesh"
)

// learnDir is where a crew that carries learn keeps its count: counts.jsonl, state.json and a lock.
func learnDir(c *crew.Crew) string { return filepath.Join(c.Layout().Dir, "learn") }

func learnStore(c *crew.Crew) learn.Store {
	return learn.Store{Path: filepath.Join(learnDir(c), "counts.jsonl")}
}

// learnState is the count's own record: the last day the beat counted, and the count each signal was last reported
// at (a rise sleeps until it passes it).
type learnState struct {
	Counted string         `json:"counted,omitempty"`
	Snoozed map[string]int `json:"snoozed,omitempty"`
	// Passed is the Monday of the last week's pass; Running when one began; LastError why the last one failed.
	Passed string `json:"passed,omitempty"`
	// Checked is the last day the picks were looked at: once a day is enough for a verdict.
	Checked   string    `json:"checked,omitempty"`
	Running   time.Time `json:"running,omitzero"`
	LastError string    `json:"last_error,omitempty"`
	// Reserved is the budget the running pass was given, held before its seat starts: a pass that never comes back
	// is counted at it when the next one finds it gone. With no pass running it is a cost the log did not take: the
	// next pass writes it before it starts, or does not start.
	Reserved float64 `json:"reserved,omitempty"`
	// Weeks is what the passes of each week cost, keyed by its Monday, kept here as well as in the log: the log's lines
	// go with its rotation. A week's total is only ever raised (by a pass's cost, or to the log's sum when a pass
	// starts), never reset or written over: a clock that steps into another week and back finds the week as it left it.
	Weeks map[string]float64 `json:"weeks,omitempty"`
	// Week and Spent are the one week an older zmina kept: read into Weeks, never written again.
	Week  string  `json:"week,omitempty"`
	Spent float64 `json:"spent,omitempty"`
	// Open is the week's question while it waits; Picks the candidates the owner picked; Past every candidate
	// offered and how it was answered, for the next passes.
	Open  *learnOpen   `json:"open,omitempty"`
	Picks []learnPick  `json:"picks,omitempty"`
	Past  []learn.Past `json:"past,omitempty"`
}

func loadLearnState(c *crew.Crew) learnState {
	st, _ := readLearnState(c)

	return st
}

// readLearnState is loadLearnState for a writer: a state that does not read is an error, never an empty state written
// over it (it holds the week's spend). None yet is the empty state.
func readLearnState(c *crew.Crew) (learnState, error) {
	var st learnState

	raw, err := os.ReadFile(filepath.Join(learnDir(c), "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}

	if err != nil {
		return learnState{}, fmt.Errorf("learn/state.json: %w", err)
	}

	if err := json.Unmarshal(raw, &st); err != nil {
		return learnState{}, fmt.Errorf("learn/state.json: %w", err)
	}

	// An older zmina's one week folds into Weeks: its spend kept, the pair not written again.
	if st.Week != "" {
		st.raise(st.Week, st.Spent)
	}

	st.Week, st.Spent = "", 0

	return st, nil
}

// learnKeepWeeks is how many weeks the state keeps the spend of: the newest by their Monday. A clock stepped far
// ahead adds one week, and does not push out the ones before it.
const learnKeepWeeks = 104

// weekSpent is what the state holds the week of monday cost.
func (st learnState) weekSpent(monday string) float64 { return st.Weeks[monday] }

// charge adds a cost to the week of monday.
func (st *learnState) charge(monday string, usd float64) {
	st.raise(monday, st.Weeks[monday]+usd)
}

// raise takes the week of monday up to usd, when it holds less: a week's total never goes down.
func (st *learnState) raise(monday string, usd float64) {
	if monday == "" || usd <= st.Weeks[monday] {
		return
	}

	if st.Weeks == nil {
		st.Weeks = map[string]float64{}
	}

	st.Weeks[monday] = usd

	if len(st.Weeks) > learnKeepWeeks {
		keys := make([]string, 0, len(st.Weeks))
		for k := range st.Weeks {
			keys = append(keys, k)
		}

		sort.Strings(keys)

		for _, k := range keys[:len(keys)-learnKeepWeeks] {
			delete(st.Weeks, k)
		}
	}
}

func saveLearnState(c *crew.Crew, st learnState) error {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}

	if err := fsx.MkdirAll(learnDir(c), 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(filepath.Join(learnDir(c), "state.json"), append(raw, '\n'), 0o600)
}

// learnCarrier is the crew of this node that carries learn: the first one, in the cockpit's order, whose crew file
// turns it on. One is enough; a second one with it on counts nothing, so there is one history a node.
func (a *app) learnCarrier() *crew.Crew {
	for _, uc := range uiCrews(a.extraCrew()) {
		c, err := crew.Load(uc.Path)
		if err == nil && c.Learn.On {
			return c
		}
	}

	return nil
}

// learnCrew is one crew this node counts: its key, its events and its clock.
type learnCrew struct {
	key    string
	events string
	loc    *time.Location
}

// learnCrews are every crew of this user on this node, as the cockpit finds them, whether or not it turns learn on:
// counting is reading their event logs. A crew file that does not load is still counted, on this machine's clock.
func (a *app) learnCrews() []learnCrew {
	var out []learnCrew

	for _, uc := range uiCrews(a.extraCrew()) {
		lc := learnCrew{key: uc.Key, events: crew.Layout{Dir: filepath.Dir(uc.Path)}.Events(), loc: time.Local}

		if c, err := crew.Load(uc.Path); err == nil {
			lc.loc = c.Location()
		}

		out = append(out, lc)
	}

	return out
}

// countCrew counts one crew's days from first to last out of its event log.
func countCrew(lc learnCrew, first, last string) ([]learn.Row, error) {
	log := events.Log{Path: lc.events}

	evs, err := log.Read(events.Filter{})
	if err != nil {
		return nil, err
	}

	return learn.Count(evs, lc.loc, lc.key, "", first, last), nil
}

// learnYesterday is the last whole day on a clock.
func learnYesterday(now time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}

	return now.In(loc).AddDate(0, 0, -1).Format(time.DateOnly)
}

// learnBeat is the ticker's part, on the crew that carries learn: once a day, after midnight on its clock, it
// counts every crew of the node up to yesterday into the history, from the day after the last one it holds (or as far
// back as a log goes, the first time). No model, no network.
func (a *app) learnBeat(now time.Time) {
	c, err := a.loadCrew()
	if err != nil || !c.Learn.On {
		return
	}

	if carrier := a.learnCarrier(); carrier == nil || carrier.Path != c.Path {
		return
	}

	yesterday := learnYesterday(now, c.Location())

	st := loadLearnState(c)
	if st.Counted == yesterday && st.Open == nil && !learnPassDue(c, st, now) &&
		(st.Checked == yesterday || !learnVerdictsDue(st)) {
		return
	}

	unlock, ok := learnLock(c)
	if !ok {
		return
	}

	// A state that does not read is left as it is, not written over: doctor says so.
	st, err = readLearnState(c)
	if err != nil {
		unlock()

		return
	}

	if st.Counted != yesterday {
		added, err := a.learnCount(c, yesterday, now)
		if err != nil {
			a.logCrew(c, "learn-failed", err.Error())
		} else {
			st.Counted = yesterday

			if added > 0 {
				a.logCrew(c, "learn-counted", fmt.Sprintf("%d crew-days up to %s", added, yesterday))
			}
		}
	}

	a.learnFollow(c, &st, now)
	st.Checked = yesterday

	if err := saveLearnState(c, st); err != nil {
		a.logCrew(c, "learn-failed", err.Error())
	}

	unlock()

	// The week's pass is a model call in a process of its own: none while the Claude plan is held.
	if st.Counted == yesterday && learnPassDue(c, st, now) && !learnPlanHeld(a, now) {
		spawnLearnPass(c)
	}
}

// learnVerdictsDue says whether a pick still waits for its task or its verdict: the beat looks once a day for it.
func learnVerdictsDue(st learnState) bool {
	for _, p := range st.Picks {
		if p.Verdict == "" || p.Verdict == learn.Helped {
			return true
		}
	}

	return false
}

// learnCount adds to the history every day up to last it does not hold, for every crew of the node; it says how many
// rows it added. A crew's newest day, counted the morning after, carries the zmina that counted it. A crew whose clock
// is behind the carrier's is counted up to its own yesterday at now: a day still running there is never written, as a
// written day is not counted again; the next beat adds it.
func (a *app) learnCount(c *crew.Crew, last string, now time.Time) (int, error) {
	store := learnStore(c)

	have, err := store.Load()
	if err != nil {
		return 0, err
	}

	var (
		rows []learn.Row
		errs []error
	)

	for _, lc := range a.learnCrews() {
		last := min(last, learnYesterday(now, lc.loc))

		first := learn.AddDays(last, -learn.Keep+1)
		if prev := learn.Last(have, lc.key, ""); prev != "" {
			first = max(first, learn.AddDays(prev, 1))
		}

		if first > last {
			continue
		}

		got, err := countCrew(lc, first, last)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", lc.key, err))

			continue
		}

		for i := range got {
			if got[i].Day == last {
				got[i].Version = version
			}
		}

		rows = append(rows, got...)
	}

	added, err := store.Add(rows, learn.AddDays(last, 1))

	return added, errors.Join(append(errs, err)...)
}

// learnLock takes the history's lock without waiting: a beat that finds it taken leaves the count to the holder.
func learnLock(c *crew.Crew) (func(), bool) {
	if err := fsx.MkdirAll(learnDir(c), 0o700); err != nil {
		return nil, false
	}

	f, err := os.OpenFile(filepath.Join(learnDir(c), "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}

	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		_ = f.Close()

		return nil, false
	}

	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, true
}

// logCrew writes an event to a crew's log, by the ticker.
func (a *app) logCrew(c *crew.Crew, event, detail string) {
	_ = logCrewErr(c, event, detail)
}

// logCrewErr is logCrew for a line that must be written: a pass's cost, which the week's budget is read from.
func logCrewErr(c *crew.Crew, event, detail string) error {
	l := events.Log{Path: c.Layout().Events()}

	return l.Add(events.Event{Role: "zmina", Event: event, By: "ticker", Detail: detail})
}

// learnRows are the rows of every crew of this node from first to last: the history's where it has them, a count of
// the logs for the rest (so the table is there with learn off, and has today's view before the beat ran).
func (a *app) learnRows(first, last string) ([]learn.Row, []string) {
	var (
		have     []learn.Row
		problems []string
	)

	if c := a.learnCarrier(); c != nil {
		rows, err := learnStore(c).Load()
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
		got, err := countCrew(lc, first, last)
		if err != nil {
			problems = append(problems, lc.key+": "+err.Error())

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

// learnCells is what a node answers a peer's learn counts --cells with: its crews' rows, numbers only.
type learnCells struct {
	Rows     []learn.Row `json:"rows"`
	Problems []string    `json:"problems,omitempty"`
}

// peersLearn asks every peer with an address for its crews' rows, all at once; a peer that does not answer is
// missing, with why.
func peersLearn(ctx context.Context, weeks int) learnCells {
	me, err := openNode()
	if err != nil {
		return learnCells{}
	}

	peers, err := me.Peers()
	if err != nil {
		return learnCells{Problems: []string{"mesh: " + err.Error()}}
	}

	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out learnCells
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

func peerLearn(ctx context.Context, p mesh.Peer, weeks int) (learnCells, error) {
	ctx, cancel := context.WithTimeout(ctx, peerUsageTimeout)
	defer cancel()

	var errs []error

	for _, addr := range p.Addrs {
		raw, err := runPeer(ctx, addr, nil, "learn", "counts", "--cells", "--weeks", strconv.Itoa(weeks))
		if err != nil {
			errs = append(errs, err)

			continue
		}

		var lc learnCells
		if err := json.Unmarshal(raw, &lc); err != nil {
			return lc, fmt.Errorf("its zmina does not answer learn counts --cells (older than this one?): %w", err)
		}

		// A peer gives numbers and nothing else: what it called a node is replaced by its name here.
		for i := range lc.Rows {
			lc.Rows[i].Node, lc.Rows[i].Version = p.Name, ""
		}

		return lc, nil
	}

	return learnCells{}, firstLine(errors.Join(errs...))
}

func (a *app) learnCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "learn",
		Short: "zmina's count of its own shifts: hard signals a day per crew and role, and what rose",
		Args:  cobra.NoArgs,
	}

	c.AddCommand(a.learnCountsCommand(), a.learnPassCommand())

	return c
}

func (a *app) learnCountsCommand() *cobra.Command {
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
			last := learnYesterday(time.Now(), a.learnClock())
			first := learn.AddDays(last, -7*(weeks+learn.BaseWeeks)+1)

			rows, problems := a.learnRows(first, last)

			if cells {
				return json.NewEncoder(a.out).Encode(learnCells{Rows: rows, Problems: problems})
			}

			if all {
				peers := peersLearn(cmd.Context(), weeks)
				rows = append(rows, peers.Rows...)
				problems = append(problems, peers.Problems...)
			}

			var snoozed map[string]int
			if carrier := a.learnCarrier(); carrier != nil {
				snoozed = loadLearnState(carrier).Snoozed
			}

			rises := learn.Judge(rows, last, weeks, snoozed)

			if asJSON {
				return json.NewEncoder(a.out).Encode(map[string]any{"day": last, "signals": rises, "problems": problems})
			}

			printLearn(a.out, rows, rises, last, weeks)

			for _, p := range problems {
				fmt.Fprintln(a.out, "missing: "+p)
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
func (a *app) learnClock() *time.Location {
	if c := a.learnCarrier(); c != nil {
		return c.Location()
	}

	if c, err := a.loadCrew(); err == nil {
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
