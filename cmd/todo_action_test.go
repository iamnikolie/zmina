package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
	"github.com/iamnikolie/zmina/internal/cli/running"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/txt"
)

// The crew push a plugin's yes runs, over the push world's pipes (beta is a node of its own, never a real one): telegram is the
// plugin the crew file allows the action, pager one it does not.
const actionPlugins = `plugins:
  - name: telegram
    run: [/bin/true]
    actions: [crew-push]
  - name: pager
    run: [/bin/true]
`

func newActionWorld(t *testing.T) *pushWorld {
	t.Helper()

	w := newPushWorld(t)

	body, err := os.ReadFile(w.file)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(w.file, append(body, actionPlugins...), 0o600))

	// beta holds this node's file with one role less: the diff a yes is asked for is that role.
	local, err := os.ReadFile(w.file)
	require.NoError(t, err)
	w.setBeta(strings.Replace(string(local), "  dev:\n    place: beta\n", "", 1))
	require.NotEqual(t, string(local), string(must(os.ReadFile(w.betaFile()))))

	return w
}

func must(raw []byte, err error) []byte {
	if err != nil {
		panic(err)
	}

	return raw
}

// zmAct runs one zmina command on alpha over the world's pipes.
func (w *pushWorld) zmAct(args ...string) (string, string, error) {
	w.t.Helper()

	var out, errb bytes.Buffer

	root := newRoot(&app{App: &cli.App{Out: &out, Err: &errb, PushTransport: w}})
	root.SetArgs(append([]string{"--crew", w.file}, args...))
	err := root.Execute()

	return out.String(), errb.String(), err
}

// ask makes a crew push ask as a role does, and gives its id and action.
func (w *pushWorld) ask() (string, asks.Action) {
	w.t.Helper()
	w.t.Setenv("ZMINA_ROLE", "dev")
	w.t.Setenv("ZMINA_PLUGIN", "")

	out, errOut, err := w.zmAct("todo", "add", "--action", "crew-push", "beta")
	require.NoError(w.t, err, errOut)

	id := strings.TrimSpace(out)

	return id, w.action(id)
}

func (w *pushWorld) action(id string) asks.Action {
	w.t.Helper()

	a, err := cli.AskStore(mustCrew(w.t, w.file)).Get(id)
	require.NoError(w.t, err)
	require.NotNil(w.t, a.Action)

	return *a.Action
}

func (w *pushWorld) askOf(id string) asks.Ask {
	w.t.Helper()

	a, err := cli.AskStore(mustCrew(w.t, w.file)).Get(id)
	require.NoError(w.t, err)

	return a
}

// yes is the plugin's yes, as its event's argv says it: ZMINA_PLUGIN set, no role.
func (w *pushWorld) yes(plugin, sum, id string) (string, string, error) {
	w.t.Helper()
	w.t.Setenv("ZMINA_ROLE", "")
	w.t.Setenv("ZMINA_PLUGIN", plugin)

	return w.zmAct("todo", "yes", "--by", plugin, "--action-sum", sum, "--", id)
}

func (w *pushWorld) crewPushEvents() []string {
	w.t.Helper()

	evs, err := cli.EventLog(mustCrew(w.t, w.file)).Read(events.Filter{})
	require.NoError(w.t, err)

	var out []string

	for _, e := range evs {
		if e.Event == "crew-push" {
			out = append(out, e.Detail)
		}
	}

	return out
}

func TestActionAskIsBuiltByZminaFromBothFiles(t *testing.T) {
	w := newActionWorld(t)
	before := w.betaSum()

	id, act := w.ask()
	assert.Equal(t, "A-1", id)

	local := must(os.ReadFile(w.file))
	assert.Equal(t, asks.ActionCrewPush, act.Kind)
	assert.Equal(t, "beta", act.Node)
	assert.Equal(t, w.key, act.Crew)
	assert.Equal(t, crew.SumOf(local), act.Source)
	assert.Equal(t, before, act.Target)
	assert.Equal(t, string(must(os.ReadFile(w.betaFile()))), string(act.TargetFile))
	assert.Contains(t, act.Diff, "+    place: beta")
	assert.Equal(t, asks.ActionSum(id, act), act.Sum)

	a := w.askOf(id)
	assert.Equal(t, "dev", a.Role)
	assert.Empty(t, a.Rec, "no recommendation: no yes on the page or in a terminal")
	assert.Equal(t, before, w.betaSum(), "asking writes nothing on beta")

	evs := w.crewPushEvents()
	require.Len(t, evs, 1)
	assert.Contains(t, evs[0], "A-1 asked: ops to beta")

	// The ask is zmina's words only.
	t.Setenv("ZMINA_ROLE", "dev")

	for _, f := range [][]string{{"--rec", "push"}, {"--option", "push"}, {"--reason", "x"}, {"--title", "x"}, {"--kind", "check"}} {
		_, _, err := w.zmAct(append([]string{"todo", "add", "--action", "crew-push"}, append(f, "beta")...)...)
		require.ErrorContains(t, err, "builds the ask itself", f[0])
	}

	_, _, err := w.zmAct("todo", "edit", id, "--rec", "push")
	require.ErrorContains(t, err, "is not edited")

	_, _, err = w.zmAct("todo", "add", "--action", "crew-push", "beta", "and", "words")
	require.ErrorContains(t, err, "takes the node and nothing else")

	_, _, err = w.zmAct("todo", "add", "--action", "crew-retire", "beta")
	require.ErrorContains(t, err, "the one action is crew-push")

	_, _, err = w.zmAct("todo", "add", "--action", "crew-push", "gamma")
	require.ErrorContains(t, err, "gamma is not one of nodes:")

	// A node that holds this file already is asked nothing.
	w.setBeta(string(local))

	_, _, err = w.zmAct("todo", "add", "--action", "crew-push", "beta")
	require.ErrorContains(t, err, "holds this node's file already")

	// Nor is a node without the crew: an ask never makes one.
	require.NoError(t, os.RemoveAll(filepath.Dir(w.betaFile())))

	_, _, err = w.zmAct("todo", "add", "--action", "crew-push", "beta")
	require.ErrorContains(t, err, "an ask never makes a crew there")
}

func TestActionYesPushesOnceAndLeavesATrail(t *testing.T) {
	w := newActionWorld(t)
	before := w.betaSum()

	id, act := w.ask()
	puts := len(w.puts)

	out, errOut, err := w.yes("telegram", act.Sum, id)
	require.NoError(t, err, errOut)
	assert.Contains(t, out, "pushed ops to beta")

	local := must(os.ReadFile(w.file))
	assert.Equal(t, string(local), string(must(os.ReadFile(w.betaFile()))), "beta holds the file the owner said yes to")
	assert.Len(t, w.puts, puts+1, "one push")

	vs, err := crew.HistoryOf(w.betaFile()).List()
	require.NoError(t, err)
	require.NotEmpty(t, vs)
	assert.Equal(t, "mesh alpha", vs[0].By)

	a := w.askOf(id)
	assert.Equal(t, asks.Yes, a.State)
	assert.Equal(t, "plugin telegram", a.ClosedBy)
	assert.Contains(t, a.Answer, "pushed ops to beta")
	assert.Contains(t, a.Action.Result, "pushed ops to beta")

	evs := w.crewPushEvents()
	require.Len(t, evs, 3)
	assert.Contains(t, evs[1], "A-1 yes, owner via plugin telegram: ops to beta, source "+txt.Short12(act.Source)+", target "+txt.Short12(before))
	assert.Contains(t, evs[2], "A-1 pushed ops to beta")

	// The dispatcher hears it.
	assert.Contains(t, strings.Join(stateOf(t, w.file).Signals, "\n"), "A-1 · yes: crew push beta: pushed ops to beta")

	// A second yes, the same sum: the ask took its first answer.
	_, _, err = w.yes("telegram", act.Sum, id)
	require.ErrorContains(t, err, "A-1 is already yes")
	assert.Len(t, w.puts, puts+1, "nothing more sent")
}

func TestActionYesVoidedByAChangedSourceFile(t *testing.T) {
	w := newActionWorld(t)
	before := w.betaSum()

	id, act := w.ask()
	puts := len(w.puts)

	// The file here changed after the ask: the yes was given to another one.
	require.NoError(t, os.WriteFile(w.file, append(must(os.ReadFile(w.file)), "# changed\n"...), 0o600))

	out, _, err := w.yes("telegram", act.Sum, id)
	require.ErrorContains(t, err, "refused: drift: this node's file is")
	assert.Contains(t, out, "+# changed", "the diff as it would go now goes back")
	assert.Len(t, w.puts, puts, "nothing sent")
	assert.Equal(t, before, w.betaSum())

	a := w.askOf(id)
	assert.Equal(t, asks.Yes, a.State, "the yes is spent: one try")
	assert.Contains(t, a.Answer, "refused: drift")

	assert.Contains(t, strings.Join(stateOf(t, w.file).Signals, "\n"), "a new ask shows the diff as it is now: zmina todo add --action crew-push beta")

	_, _, err = w.yes("telegram", act.Sum, id)
	require.ErrorContains(t, err, "already yes")
}

func TestActionYesVoidedByAChangedTargetFile(t *testing.T) {
	w := newActionWorld(t)

	id, act := w.ask()

	// An edit on beta after the ask: the push is based on the file the owner saw replaced, so beta refuses it.
	edited := string(act.TargetFile) + "# edited on beta\n"
	w.setBeta(edited)

	out, _, err := w.yes("telegram", act.Sum, id)
	require.ErrorContains(t, err, "refused: drift: beta's file is")
	assert.Contains(t, out, "-# edited on beta", "the diff against beta's file now goes back")
	assert.Equal(t, edited, string(must(os.ReadFile(w.betaFile()))), "nothing written on beta")

	a := w.askOf(id)
	assert.Equal(t, asks.Yes, a.State)
	assert.Contains(t, a.Action.Result, "refused: drift")
}

func TestActionYesForAnotherAskOrAForgedSumIsRefused(t *testing.T) {
	w := newActionWorld(t)

	first, act1 := w.ask()
	second, act2 := w.ask()
	assert.NotEqual(t, act1.Sum, act2.Sum, "the same files, another ask: another sum")

	puts := len(w.puts)
	before := w.betaSum()

	_, _, err := w.yes("telegram", act1.Sum, second)
	require.ErrorContains(t, err, "is not this ask's diff")

	_, _, err = w.yes("telegram", strings.Repeat("0", 64), first)
	require.ErrorContains(t, err, "is not this ask's diff")

	assert.Len(t, w.puts, puts)
	assert.Equal(t, before, w.betaSum())
	assert.True(t, w.askOf(first).Open(), "a yes that is not its own leaves the ask open")
	assert.True(t, w.askOf(second).Open())
}

func TestActionYesIsNeverARolesNorTheTerminalsNorThePages(t *testing.T) {
	w := newActionWorld(t)
	id, act := w.ask()
	puts := len(w.puts)

	// A role, whatever it says it is.
	t.Setenv("ZMINA_ROLE", "dev")
	t.Setenv("ZMINA_PLUGIN", "telegram")

	_, _, err := w.zmAct("todo", "yes", "--by", "telegram", "--action-sum", act.Sum, "--", id)
	require.ErrorContains(t, err, "a role (dev) does not answer in a plugin's voice")

	_, _, err = w.zmAct("todo", "yes", "--action-sum", act.Sum, "--", id)
	require.ErrorContains(t, err, "a role (dev) does not give it")

	_, _, err = w.zmAct("todo", "yes", id)
	require.ErrorContains(t, err, "is a crew push")

	// The owner's hand, no plugin: crew push is his, in a terminal.
	t.Setenv("ZMINA_ROLE", "")
	t.Setenv("ZMINA_PLUGIN", "")

	_, _, err = w.zmAct("todo", "yes", "--action-sum", act.Sum, "--", id)
	require.ErrorContains(t, err, "given through a plugin the crew file allows it")

	_, _, err = w.zmAct("todo", "yes", id)
	require.ErrorContains(t, err, "is a crew push")

	// The page.
	_, err = cockpit.Services(&cli.App{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}).TodoAct(w.key, "yes", id, "")
	require.ErrorContains(t, err, "is a crew push")

	// A plugin the crew file does not allow the action, and a plugin's plain yes.
	_, _, err = w.yes("pager", act.Sum, id)
	require.ErrorContains(t, err, "plugin pager is not allowed the action crew-push")

	t.Setenv("ZMINA_PLUGIN", "telegram")

	_, _, err = w.zmAct("todo", "yes", "--by", "telegram", "--", id)
	require.ErrorContains(t, err, "is a crew push")

	// crew push itself stays the owner's hand's.
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = w.push("beta")
	require.ErrorContains(t, err, "a role (dev) does not run it")

	assert.Len(t, w.puts, puts, "nothing sent")
	assert.True(t, w.askOf(id).Open())
}

// A role can write an ask's file: what it writes is checked against the files, never taken as the owner saw it.
func TestActionYesToAnAskARoleRewroteIsRefused(t *testing.T) {
	w := newActionWorld(t)
	id, act := w.ask()
	before := w.betaSum()

	rewrite := func(f func(*asks.Action)) string {
		store := cli.AskStore(mustCrew(t, w.file))
		a, err := store.Get(id)
		require.NoError(t, err)

		f(a.Action)
		a.Action.Sum = asks.ActionSum(id, *a.Action)
		require.NoError(t, store.Put(a))

		return a.Action.Sum
	}

	// A diff that is not the one of the files, with its own sum.
	sum := rewrite(func(a *asks.Action) { a.Diff = "+# nothing to see\n" })

	_, _, err := w.yes("telegram", sum, id)
	require.ErrorContains(t, err, "does not hold together")
	assert.Equal(t, before, w.betaSum())

	// The sum the plugin was told before the rewrite names another diff.
	w2 := newActionWorld(t)
	id2, act2 := w2.ask()

	store := cli.AskStore(mustCrew(t, w2.file))
	a, err := store.Get(id2)
	require.NoError(t, err)

	a.Action.Diff += "+# more\n"
	a.Action.Sum = asks.ActionSum(id2, *a.Action)
	require.NoError(t, store.Put(a))

	_, _, err = w2.yes("telegram", act2.Sum, id2)
	require.ErrorContains(t, err, "is not this ask's diff")
	assert.True(t, w2.askOf(id2).Open())

	_ = act
}

// A diff over what an event carries goes to no card: no yes is offered there, and none is taken.
func TestActionWithALongDiffTakesTheTerminal(t *testing.T) {
	w := newActionWorld(t)

	long := "# " + strings.Repeat("x", plugin.DiffMax) + "\n"
	require.NoError(t, os.WriteFile(w.file, append(must(os.ReadFile(w.file)), long...), 0o600))

	id, act := w.ask()
	require.Greater(t, len(act.Diff), plugin.DiffMax)

	cr := mustCrew(t, w.file)
	tg, _ := cr.PluginNamed("telegram")
	ev := plugin.Builder{Crew: w.file, Plugin: "telegram"}.Item(plugin.Ask, running.ActionFacts(plugin.Item{ID: id}, act, tg))
	assert.Equal(t, asks.ActionCrewPush, ev.Action)
	assert.True(t, ev.NeedsTerminal)
	assert.Empty(t, ev.Diff)
	assert.Empty(t, ev.ActionSum)
	assert.Empty(t, ev.Answer.Yes)
	assert.Contains(t, ev.Text, "does not go whole on this card")

	puts := len(w.puts)

	_, _, err := w.yes("telegram", act.Sum, id)
	require.ErrorContains(t, err, "does not go whole to a plugin")
	assert.Len(t, w.puts, puts)
	assert.True(t, w.askOf(id).Open())
}

func TestActionEventShowsTheDiffOnlyToAPluginAllowedIt(t *testing.T) {
	w := newActionWorld(t)
	id, act := w.ask()

	cr := mustCrew(t, w.file)
	tg, _ := cr.PluginNamed("telegram")
	pager, _ := cr.PluginNamed("pager")

	ev := plugin.Builder{Crew: w.file, Plugin: "telegram"}.Item(plugin.Ask, running.ActionFacts(plugin.Item{ID: id, Title: "role's words"}, act, tg))
	assert.Equal(t, "crew push ops to beta", ev.Title, "the title is the action's, never a role's")
	assert.Equal(t, act.Diff, ev.Diff)
	assert.Equal(t, act.Sum, ev.ActionSum)
	assert.Equal(t, []string{"zmina", "--crew", w.file, "todo", "yes", "--by", "telegram", "--action-sum", act.Sum, "--", id}, ev.Answer.Yes)
	assert.False(t, ev.NeedsTerminal)

	raw, err := json.Marshal(ev)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"action":"crew-push"`)

	ev = plugin.Builder{Crew: w.file, Plugin: "pager"}.Item(plugin.Ask, running.ActionFacts(plugin.Item{ID: id}, act, pager))
	assert.Empty(t, ev.Diff)
	assert.Empty(t, ev.Answer.Yes)
	assert.True(t, ev.NeedsTerminal)
}

func TestPluginActionsAreCheckedAndNoSeatSetsThem(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "crew.yaml")
	require.NoError(t, os.WriteFile(file, []byte("roles:\n  dispatcher: {}\n  dev: {}\nplugins:\n  - name: telegram\n    run: [/bin/true]\n    actions: [crew-move]\n"), 0o600))

	_, err := crew.Load(file)
	require.ErrorContains(t, err, `actions "crew-move": one of crew-push`)

	require.NoError(t, os.WriteFile(file, []byte("roles:\n  dispatcher: {}\n  dev: {}\n"), 0o600))
	t.Setenv("ZMINA_ROLE", "dev")

	_, _, err = zm(t, file, "seat", "set", "dev", "actions=crew-push")
	require.Error(t, err)
	assert.NotContains(t, string(must(os.ReadFile(file))), "actions")
}

// Files too different to diff line by line give a short note, not the difference: no yes is offered to it, and none is taken.
func TestActionDiffTooDifferentOrUnfaithfulTakesTheTerminal(t *testing.T) {
	for name, edit := range map[string]func(w *pushWorld){
		"too different": func(w *pushWorld) {
			var here, there strings.Builder
			for i := range 4200 {
				fmt.Fprintf(&here, "# here %d\n", i)
				fmt.Fprintf(&there, "# there %d\n", i)
			}

			require.NoError(t, os.WriteFile(w.file, append(must(os.ReadFile(w.file)), here.String()...), 0o600))
			w.setBeta(string(must(os.ReadFile(w.betaFile()))) + there.String())
		},
		"a character it cannot show": func(w *pushWorld) {
			require.NoError(t, os.WriteFile(w.file, append(must(os.ReadFile(w.file)), "# zero\u200bwidth\n"...), 0o600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newActionWorld(t)
			edit(w)

			id, act := w.ask()
			assert.False(t, act.Whole)

			cr := mustCrew(t, w.file)
			tg, _ := cr.PluginNamed("telegram")
			ev := plugin.Builder{Crew: w.file, Plugin: "telegram"}.Item(plugin.Ask, running.ActionFacts(plugin.Item{ID: id}, act, tg))
			assert.Empty(t, ev.Answer.Yes)
			assert.True(t, ev.NeedsTerminal)

			before, puts := w.betaSum(), len(w.puts)

			_, _, err := w.yes("telegram", act.Sum, id)
			require.ErrorContains(t, err, "does not go whole to a plugin")
			assert.True(t, w.askOf(id).Open())

			// A role that marks it whole: the files say otherwise, and nothing is pushed.
			store := cli.AskStore(cr)
			a, err := store.Get(id)
			require.NoError(t, err)
			a.Action.Whole = true
			require.NoError(t, store.Put(a))

			_, _, err = w.yes("telegram", act.Sum, id)
			require.ErrorContains(t, err, "is not whole")
			assert.Len(t, w.puts, puts)
			assert.Equal(t, before, w.betaSum())
		})
	}
}

// The cockpit offers no Yes for a crew push: its card has no decision.
func TestActionAskHasNoCockpitYes(t *testing.T) {
	w := newActionWorld(t)
	id, _ := w.ask()

	data, err := cockpit.Services(&cli.App{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}).Items(w.key, id)
	require.NoError(t, err)

	var out struct {
		Items map[string]board.ItemCard `json:"items"`
	}
	require.NoError(t, json.Unmarshal(data, &out))
	assert.Equal(t, "need", out.Items[id].State)
	assert.Nil(t, out.Items[id].Decision)
}

// A plugin hears how the push ended, and not before it has.
func TestActionAnsweredEventCarriesTheResultOnlyOnceThereIsOne(t *testing.T) {
	w := newActionWorld(t)
	id, act := w.ask()

	_, errOut, err := w.yes("telegram", act.Sum, id)
	require.NoError(t, err, errOut)

	cr := mustCrew(t, w.file)
	cl := running.ClosureOf(cr, plugin.Entry{ID: id, Kind: plugin.Ask}, time.Now())
	assert.Equal(t, plugin.HowAnswered, cl.How)
	assert.Contains(t, cl.Text, "pushed ops to beta")
	assert.False(t, running.ReadGaps(cr, time.Now()).Items[id], "a result: told as ended")

	// While the push runs, the ask is closed with no result yet: no plugin is told it ended.
	store := cli.AskStore(cr)
	a, err := store.Get(id)
	require.NoError(t, err)
	a.Action.Result, a.Updated = asks.ActionPushing, time.Now()
	require.NoError(t, store.Put(a))

	assert.True(t, running.ReadGaps(cr, time.Now()).Items[id])
	assert.False(t, running.ReadGaps(cr, time.Now().Add(running.ActionInFlight+time.Second)).Items[id], "a push that never came back is told as it stands")

	// A drift refusal is told as such.
	w2 := newActionWorld(t)
	id2, act2 := w2.ask()
	require.NoError(t, os.WriteFile(w2.file, append(must(os.ReadFile(w2.file)), "# changed\n"...), 0o600))

	_, _, err = w2.yes("telegram", act2.Sum, id2)
	require.Error(t, err)
	assert.Contains(t, running.ClosureOf(mustCrew(t, w2.file), plugin.Entry{ID: id2, Kind: plugin.Ask}, time.Now()).Text, "refused: drift")
}
