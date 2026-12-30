package running

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/assign"
	"github.com/iamnikolie/zmina/internal/cli/ops/budget"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// The work a source brings in (crew.PluginSource). The delivery of its plugin asks it for work once every: has passed, under the
// plugin's lock and no state lock, and files each item it takes under the state lock, one at a time. An item is one task for
// ever: its key is the plugin and the item's id, kept on the task as it is written and in the source's own file after.

// errShiftStopped is a pull or a filing that is not made: the shift is stopped, and nothing new is begun.
var errShiftStopped = errors.New("the shift is stopped")

// sourcePull asks a plugin's source for work, when it is due here, and files what the crew takes.
func (a *area) sourcePull(c *crew.Crew, pl crew.Plugin, now time.Time, caller string) []string {
	src := pl.Source
	if !sourceHere(c, src) {
		return nil
	}

	a.sourceSay(c, pl.Name)

	var lines []string

	say := func(format string, args ...any) {
		lines = append(lines, fmt.Sprintf("plugin %s: ", pl.Name)+fmt.Sprintf(format, args...))
	}

	path := c.Layout().PluginSource(pl.Name)

	st, err := plugin.LoadSource(path)
	if err != nil {
		// Not judged empty: what it holds is all that keeps some items from being filed twice.
		say("no work is asked for: %v", err)
		pluginProblem(c, caller, pl.Name, "no work is asked for: "+err.Error())

		return lines
	}

	// An answer of the owner is taken whenever it is there, pull or not.
	if a.sourceAnswers(pl.Name, st, now, caller, say) {
		if err := st.Save(path); err != nil {
			say("not saved: %v", err)
			pluginProblem(c, caller, pl.Name, "source not saved: "+err.Error())

			return lines
		}
	}

	if st.Last != nil && now.Sub(st.Last.At) < src.EveryD()-plugin.Jitter && !now.Before(st.Last.At) {
		return lines
	}

	held, err := a.sourceHeld(c, pl.Name, st)
	if errors.Is(err, errShiftStopped) {
		return lines
	}

	run := plugin.PullRun{At: now}

	var reply plugin.PullReply

	if err == nil {
		reply, err = a.sourceAsk(c, pl, held, now)
	}

	// The same trouble is said once, not every beat.
	if err != nil {
		run.Err = err.Error()
		if st.Last == nil || st.Last.Err != run.Err {
			say("pull failed: %v", err)
			pluginProblem(c, caller, pl.Name, "pull failed: "+err.Error())
		}
	} else {
		run.OK, run.Items = true, len(reply.Items)
	}

	st.Last = &run

	save := func() bool {
		if err := st.Save(path); err != nil {
			say("not saved: %v", err)
			pluginProblem(c, caller, pl.Name, "source not saved: "+err.Error())

			return false
		}

		return true
	}

	st.Prune(now)

	// A file that cannot be written files nothing: the task alone would hold the key.
	if !save() {
		return lines
	}

	// The changes first: a cancelled item makes room for a new one.
	for _, ch := range reply.Changes {
		line, err := a.sourceChange(pl.Name, st, ch, now, caller)
		if errors.Is(err, errShiftStopped) {
			return lines
		}

		if err != nil {
			line = fmt.Sprintf("%s: %s not taken: %v", shift.QuoteN(ch.ID, 80), ch.Change, err)
			pluginProblem(c, caller, pl.Name, line)
		}

		if line != "" {
			say("%s", line)
		}

		if !save() {
			return lines
		}
	}

	for _, it := range reply.Items {
		line, err := a.sourceTake(pl.Name, st, it, now, caller)
		if errors.Is(err, errShiftStopped) {
			break
		}

		if err != nil {
			line = fmt.Sprintf("%s not filed, taken when it is offered again: %v", shift.QuoteN(it.ID, 80), err)
			pluginProblem(c, caller, pl.Name, line)
		}

		if line != "" {
			say("%s", line)
		}

		if !save() {
			break
		}
	}

	return lines
}

// sourceHeld is the items of the source whose tasks are active, oldest task first, and those that wait for the
// owner's yes. It takes into st the item of any task it does
// not have: one whose filing was cut short after the task was written.
func (a *area) sourceHeld(c *crew.Crew, name string, st *plugin.SourceState) ([]plugin.Held, error) {
	held := []plugin.Held{}

	err := a.ReadState(func(s *shift.Shift) error {
		if !s.State.Stopped.IsZero() || s.Crew.IsRetired() {
			return errShiftStopped
		}

		all, err := sourceLedger(c, name, st)
		if err != nil {
			return err
		}

		for _, t := range all {
			if t.State.Active() {
				last := t.Source.Messages
				held = append(held, plugin.Held{ID: t.Source.ID, Rev: t.Source.Rev, Task: t.ID, Messages: lastMessages(last)})
			}
		}

		for _, id := range st.WithAsk() {
			if e := st.Items[id]; e.Task == "" {
				held = append(held, plugin.Held{ID: id, Rev: e.Rev, Messages: lastMessages(e.Messages)})
			}
		}

		return nil
	})

	return held, err
}

func lastMessages(all []string) []string { return all[max(0, len(all)-plugin.HeldMessages):] }

// sourceLedger is the tasks of the source, in the ledger's order, each with its item: by the task's own field, or, when an older
// zmina lost that, by st. A task st does not have is taken into it. A task file that does not read is an error: it may be the
// task of an item that is offered now.
func sourceLedger(c *crew.Crew, name string, st *plugin.SourceState) ([]task.Task, error) {
	all, bad, err := cli.TaskStore(c).ScanFiles()
	if err != nil {
		return nil, err
	}

	if len(bad) > 0 {
		return nil, fmt.Errorf("%d task files do not read (zmina doctor): no work is taken until they do", len(bad))
	}

	byTask := map[string]string{}

	for id, e := range st.Items {
		if e.Task != "" {
			byTask[e.Task] = id
		}
	}

	var mine []task.Task

	for _, t := range all {
		id, known := byTask[t.ID]

		switch {
		case t.Source != nil && t.Source.Plugin == name:
			if e := st.Items[t.Source.ID]; e == nil || e.Task == "" {
				st.Take(t.Source.ID, t.Source.Rev, t.ID, t.Created)
				st.Items[t.Source.ID].Messages = t.Source.Messages
			}
		case known:
			t.Source = &task.Source{Plugin: name, ID: id, Rev: st.Items[id].Rev, Messages: st.Items[id].Messages}
		default:
			continue
		}

		mine = append(mine, t)
	}

	return mine, nil
}

// sourceAsk runs the pull and reads its reply.
func (a *area) sourceAsk(c *crew.Crew, pl crew.Plugin, held []plugin.Held, now time.Time) (plugin.PullReply, error) {
	prog, err := plugin.Resolve(pl, c.Layout().Dir)
	if err != nil {
		return plugin.PullReply{}, err
	}

	ev := plugin.PullEvent{V: plugin.Version, Event: plugin.Pull, ID: plugin.PullID(now), Roles: sourceRoles(c), Held: held}

	if most := pl.Source.MaxOpen; most != nil {
		free := max(0, *most-len(held))
		ev.Free = &free
	}

	res := plugin.Exec(plugin.Spec{Program: prog, Dir: c.Dir, Stdin: plugin.JSONLine(ev), Timeout: pl.TimeoutD(),
		StdoutMax: plugin.PullMax, Env: plugin.Env(os.Environ(), pl.Name, plugin.Pull, c.Path)})

	switch {
	case !res.OK():
		return plugin.PullReply{}, errors.New(res.Reason(pl.TimeoutD()))
	case res.StdoutCut:
		return plugin.PullReply{}, fmt.Errorf("it printed over %d bytes: nothing of the reply is taken", plugin.PullMax)
	}

	return plugin.ParsePull(res.Stdout)
}

// sourceTake files one item, or refuses it, and keeps which in st. It returns the line that says so, empty when there is nothing
// new. An error is an item left as it was: it is judged again when it is offered again.
func (a *area) sourceTake(name string, st *plugin.SourceState, it plugin.SourceItem, now time.Time, caller string) (string, error) {
	if e := st.Items[it.ID]; e != nil && (e.Task != "" || e.Ask != "" && e.Rev == it.Rev) {
		st.Again(it.ID)

		return "", nil
	}

	var (
		line  string
		taken error
	)

	// The filing's own error is kept apart: returned, it would take the state back over a task that is on the ledger.
	err := a.WithState(func(s *shift.Shift) error {
		line, taken = a.sourceFile(s, name, st, it, now, caller)

		return nil
	})

	return line, errors.Join(taken, err)
}

// sourceFile is sourceTake under the state lock, by the crew file as it is now: the item is filed, put to the owner or refused.
func (a *area) sourceFile(s *shift.Shift, name string, st *plugin.SourceState, it plugin.SourceItem, now time.Time, caller string) (string, error) {
	if !s.State.Stopped.IsZero() || s.Crew.IsRetired() {
		return "", errShiftStopped
	}

	pl, ok := s.Crew.PluginNamed(name)
	if !ok || pl.Source == nil {
		return "", fmt.Errorf("plugin %s is no source in the crew file any more", name)
	}

	mine, err := sourceLedger(s.Crew, name, st)
	if err != nil {
		return "", err
	}

	e := st.Items[it.ID]
	if e != nil && e.Task != "" {
		return "", nil
	}

	open, waits := 0, e != nil && e.Ask != ""

	for _, t := range mine {
		if t.State.Active() {
			open++
		}
	}

	for _, id := range st.WithAsk() {
		if st.Items[id].Task == "" {
			open++
		}
	}

	switch {
	case e != nil && e.Refused == plugin.RefusedOwner && e.Rev == it.Rev:
		// His no holds until the item changes.
		return a.sourceRefuse(s, name, st, it, plugin.RefusedOwner, now, caller), nil
	case !waits && pl.Source.MaxOpen != nil && open >= *pl.Source.MaxOpen && it.Problem == "":
		return a.sourceRefuse(s, name, st, it, plugin.RefusedFull, now, caller), nil
	}

	if refused := a.sourceJudge(s, it); refused != "" {
		return a.sourceRefuse(s, name, st, it, refused, now, caller), nil
	}

	if sourceTrusts(s) {
		return a.sourceStart(s, name, st, it, now, caller)
	}

	if waits {
		if err := a.sourceWithdraw(s, e, "the item changed at the source: asked again", now); err != nil {
			return "", err
		}
	}

	ask, err := a.sourceAskOwner(s, name, st, it, now)
	if err != nil {
		return "", err
	}

	line := name + " " + shift.QuoteN(it.ID, 80) + " waits for the owner's yes: " + ask
	sourceLog(s.Crew, caller, "source-asked", "", line)

	return line, nil
}

// sourceJudge is why the crew cannot take an item (a Refused word), empty when it can.
func (a *area) sourceJudge(s *shift.Shift, it plugin.SourceItem) string {
	if it.Problem != "" {
		return plugin.RefusedInvalid
	}

	if it.Role != "" {
		role := s.Crew.Canonical(strings.TrimSpace(it.Role))
		if _, err := s.Role(role); err != nil || s.Crew.TakesNoTask(role) != "" || s.PlacedAway(role) != "" {
			return plugin.RefusedRole
		}
	}

	if it.Repo != "" && !a.Ledger(s).RepoThere(it.Repo) {
		return plugin.RefusedRepo
	}

	return ""
}

// sourceRefuse keeps a refusal and returns the line that says it, empty when it was said before.
func (a *area) sourceRefuse(s *shift.Shift, name string, st *plugin.SourceState, it plugin.SourceItem, why string, now time.Time, caller string) string {
	if err := a.sourceWithdrawOf(s, st, it.ID, now); err != nil {
		return shift.QuoteN(it.ID, 80) + " refused, but its question stays on the todo: " + err.Error()
	}

	if !st.Refuse(it.ID, it.Rev, why, now) {
		return ""
	}

	switch {
	case it.Problem != "":
		why += " (" + it.Problem + ")"
	case why == plugin.RefusedRole:
		why += " " + shift.QuoteN(it.Role, plugin.ItemWordMax)
	case why == plugin.RefusedRepo:
		why += " " + shift.QuoteN(it.Repo, 200)
	}

	id := shift.QuoteN(it.ID, 80)
	sourceLog(s.Crew, caller, "source-refused", "", name+" "+id+": "+why)

	return id + " refused: " + why
}

func (a *area) sourceWithdrawOf(s *shift.Shift, st *plugin.SourceState, id string, now time.Time) error {
	if e := st.Items[id]; e != nil {
		return a.sourceWithdraw(s, e, "it can not be taken any more", now)
	}

	return nil
}

// sourceStart makes the task of an item that is judged and allowed.
func (a *area) sourceStart(s *shift.Shift, name string, st *plugin.SourceState, it plugin.SourceItem, now time.Time, caller string) (string, error) {
	// The role or the repo may have gone while it waited for its yes.
	if refused := a.sourceJudge(s, it); refused != "" {
		return a.sourceRefuse(s, name, st, it, refused, now, caller), nil
	}

	var messages []string
	if e := st.Items[it.ID]; e != nil {
		messages = e.Messages
	}

	t, err := a.sourceTask(s, name, it, messages, caller)
	if t.ID == "" {
		return "", err
	}

	// The task is on the ledger, whatever went wrong after: the item is its.
	st.Take(it.ID, it.Rev, t.ID, now)

	detail := name + " " + shift.QuoteN(it.ID, 80) + " for " + t.Role
	if len(it.Ignored) > 0 {
		detail += "; ignored: " + shift.QuoteN(strings.Join(it.Ignored, ", "), 200)
	}

	if err != nil {
		detail += "; then: " + err.Error()
	}

	sourceLog(s.Crew, caller, "source-task", t.ID, detail)

	return t.ID + " from " + detail, nil
}

// sourceTask makes the task of an item as the owner's task new would: for the role it names, else the one the routes pick, else the
// dispatcher. The task is handed at once, or the seat started on it.
func (a *area) sourceTask(s *shift.Shift, name string, it plugin.SourceItem, messages []string, caller string) (task.Task, error) {
	pick, err := a.sourcePick(s, name, it)
	if err != nil {
		return task.Task{}, err
	}

	note := "from source " + name
	if by := strings.TrimSpace(it.By); by != "" {
		note += ", ordered by " + shift.QuoteN(by, plugin.ItemWordMax)
	}

	class := task.Class(cmp.Or(it.Class, string(task.Normal)))

	n := ledger.NewTask{
		Title: shift.QuoteN(it.Title, plugin.TitleMax), Project: it.Project, URL: it.URL, Repo: it.Repo, Worktree: it.Worktree,
		Criteria: it.Criteria, Budget: it.Budget, Note: note, Class: class, Paced: budget.PacedFor(a.Err, s, pick.Role, class),
		Source: &task.Source{Plugin: name, ID: it.ID, Rev: it.Rev, Messages: messages},
	}

	if it.Check != "" {
		n.Check = &donecheck.Spec{Run: it.Check}
	}

	// Filed as the source, for the record; handed by whoever runs the delivery, as any task the beat makes.
	s.By = ledger.SourceBy(name)
	t, pane, err := assign.OpenTask(a.App, s, pick, n)
	s.By = caller

	if err != nil || t.WaitsForPace() {
		return t, err
	}

	return assign.Give(a.Err, s, t, pane)
}

// sourcePick is the seat of an item. One no route places goes to the dispatcher, whose work it is to find a seat for it.
func (a *area) sourcePick(s *shift.Shift, name string, it plugin.SourceItem) (assign.RolePick, error) {
	ask, text := assign.RouteAsk{Repo: it.Repo, Project: it.Project, Kind: it.Kind}, sourceText(it)

	if it.Role != "" {
		return assign.PickRole(a.Err, s, ask, false, "source "+name+" names it", []string{s.Crew.Canonical(strings.TrimSpace(it.Role)), text})
	}

	if len(s.Crew.RouteTable().Rules) > 0 {
		pick, err := assign.PickRole(a.Err, s, ask, true, "", []string{text})

		var elsewhere *assign.RouteTellError
		if err == nil || !errors.As(err, &elsewhere) && pick.Decision.Matched() {
			return pick, err
		}
	}

	return assign.PickRole(a.Err, s, ask, false, "the routes name no seat for the item of source "+name, []string{s.Crew.Dispatcher, text})
}

// sourceText is what the task asks: the item's own words, its title when it has none, and when it is due.
func sourceText(it plugin.SourceItem) string {
	text := cmp.Or(strings.TrimSpace(cleanText(it.Text)), shift.QuoteN(it.Title, plugin.TitleMax))
	if strings.TrimSpace(it.Due) != "" {
		text += "\n\nDue: " + shift.QuoteN(it.Due, plugin.ItemWordMax)
	}

	return text
}

// cleanText is a source's text as it goes to a seat: its lines as they are, with control characters gone and a session tag masked, which
// is zmina's own mark and nobody else's to write.
func cleanText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")

	return shift.MaskTags(strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\v', '\f', '\u0085', '\u2028', '\u2029':
			return '\n'
		case '\t':
			return r
		}

		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}

		return r
	}, text))
}

// sourceRoles is the seats an item may name: those that take a task on this node.
func sourceRoles(c *crew.Crew) []string {
	roles := []string{}

	for _, name := range c.Names() {
		if r := c.Roles[name]; c.TakesNoTask(name) == "" && (!c.Spread() || slices.Contains(c.PlacesOf(r), c.Here)) {
			roles = append(roles, name)
		}
	}

	return roles
}

// sourceLog puts what became of an item in the event log.
func sourceLog(c *crew.Crew, caller, event, id, detail string) {
	_ = cli.EventLog(c).Add(events.Event{TS: time.Now(), Event: event, By: caller, Task: id, Detail: detail})
}
