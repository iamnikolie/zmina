package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
)

// A crew push asked of the owner: a role asks with todo add --action crew-push <node> and nothing else; zmina reads the file
// there itself (as crew pull does), and keeps in the ask the node, the crew, both sums, the file there, the diff and the sum
// that binds them to the ask. The owner's yes comes through a plugin the crew file allows the action, and names that sum; zmina
// checks every field again against the files, and runs the push once, based on the file there that the owner saw replaced.

// actionFlags are the flags of todo add that put a role's words in an ask: an action ask is zmina's own words only.
var actionFlags = []string{"kind", "rec", "option", "reason", "title", "blocks", "security", "decide", "until"}

// todoAddAction makes an action ask (todo add --action crew-push <node>): nothing of it is the asker's words but the node, and the
// task it is about. The file there is read first, outside the state lock; an ask is made only when there is a file there to
// replace, it differs from this node's, and it came whole.
//
// typed (--rule crew-sync) puts the crew-sync rule on it, in the mode the crew file gives the kind: the rules pass reads the same two
// files and keeps its verdict on the ask, hidden until the owner answered (see rules_crewsync.go).
func (a *app) todoAddAction(ctx context.Context, kind string, args []string, ask asks.Ask, typed bool, changed func(string) bool) error {
	if kind != asks.ActionCrewPush {
		return fmt.Errorf("--action %q: the one action is %s", kind, asks.ActionCrewPush)
	}

	if len(args) != 1 {
		return errors.New("--action crew-push takes the node and nothing else: zmina todo add --action crew-push <node>")
	}

	for _, f := range actionFlags {
		if changed(f) {
			return fmt.Errorf("--action builds the ask itself from the files: --%s is not given with it", f)
		}
	}

	target := args[0]

	set, err := a.ActionSetup(target)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, cli.PeerActTimeout)
	defer cancel()

	// A request based on no file: the node writes nothing and answers with the file it holds.
	res, err := set.Me.CrewPut(ctx, a.MeshTransport(), target, mesh.TerminalRequest{Crew: set.Key, Payload: set.Raw, Base: cli.PullBase})

	var conflict *mesh.CrewConflict

	switch {
	case errors.As(err, &conflict):
	case err != nil:
		return fmt.Errorf("%s: %w; nothing is asked (an ask never makes a crew there)", target, err)
	case res.Status == mesh.PutSame && res.Sum == crew.SumOf(set.Raw):
		return fmt.Errorf("%s holds this node's file already (%s): nothing to push", target, txt.Short12(res.Sum))
	default:
		return fmt.Errorf("%s answered %q (%s) to a request based on no file: nothing is asked; zmina node ls shows what it tells", target,
			res.Status, txt.Short12(res.Sum))
	}

	switch {
	case conflict.Have == "":
		return fmt.Errorf("%s has no crew %s: an ask never makes one (zmina crew push %s --create is the owner's, in a terminal)", target,
			set.Key, target)
	case conflict.Current == nil:
		return fmt.Errorf("%s's file is too big to show (over %d bytes): nothing is asked", target, mesh.CrewFileMax)
	case crew.SumOf(conflict.Current) != conflict.Have:
		return fmt.Errorf("%s sent a file that is not the one it names (%s): nothing is asked", target, txt.Short12(conflict.Have))
	}

	diff, whole := todoflow.ActionDiff(target, set.Key, conflict.Current, set.Raw)
	act := asks.Action{Kind: asks.ActionCrewPush, Node: target, Crew: set.Key, Source: crew.SumOf(set.Raw), Target: conflict.Have,
		TargetFile: conflict.Current, Diff: diff, Whole: whole}

	return a.WithState(func(s *shift.Shift) error {
		ask.By = s.By
		if ask.Role == "" {
			ask.Role = ask.By
		}

		if ask.Task != "" {
			ask.Task = task.Normalize(ask.Task)
		}

		ask.Kind, ask.Title = asks.Decision, "crew push "+target
		ask.Text = fmt.Sprintf("Push this crew's file (%s) to %s: the file there (%s) is replaced by this node's (%s). The diff is what "+
			"%s gets; a yes runs the push once.", act.Crew, target, txt.Short12(act.Target), txt.Short12(act.Source), target)
		ask.Action = &act

		var ruleSaid string
		if typed {
			ruleSaid = rulework.RuleCrewSyncAsk(s.Crew, &ask)
		}

		store := cli.AskStore(s.Crew)

		ask.Entered = s.Entered

		added, err := store.Add(ask, s.Now())
		if err != nil {
			return err
		}

		// The sum names the ask: it is known once the ask has its id.
		act.Sum = asks.ActionSum(added.ID, act)
		added.Action = &act

		if err := store.Put(added); err != nil {
			return err
		}

		s.Log(added.Role, "asked", added.Task, added.ID+" "+string(added.Kind)+": "+added.Text)
		s.Log(added.Role, "crew-push", added.Task, fmt.Sprintf("%s asked: %s to %s, source %s, target %s, action %s", added.ID, act.Crew,
			target, txt.Short12(act.Source), txt.Short12(act.Target), txt.Short12(act.Sum)))
		fmt.Fprintln(a.Out, added.ID)

		if ruleSaid != "" {
			fmt.Fprintln(a.Err, "zmina:", ruleSaid)
		}

		return nil
	})
}

// actionInFlight is how long an action whose yes is being run (asks.ActionPushing) may stand so before a plugin is told
// of the ask as it stands (a push that never came back: its process was killed).
const actionInFlight = 3 * cli.PeerActTimeout

// actionYes is the owner's yes to an action ask, given through plugin voice with the sum it was shown (todo yes --by <plugin>
// --action-sum <sum>). A yes that is not this ask's (no plugin, a plugin not allowed the action, a role, another sum, an ask
// answered already) is refused and leaves the ask as it is. One that is spends the ask, whatever comes of it: the files are
// checked against every field of it, and the push is tried once, outside the state lock, based on the file there the owner
// saw replaced; then the result is written on the ask, in the event log and to the dispatcher.
func (a *app) actionYes(ctx context.Context, id, voice, sum string) error {
	var run *cli.ActionRun

	err := a.WithState(func(s *shift.Shift) error {
		via, err := a.pluginVoice(s, voice)
		if err != nil {
			return err
		}

		// A role, a Codex session a seat owns or not, is never the owner's yes.
		if s.By != "hand" {
			return fmt.Errorf("a yes to a crew push is the owner's, through a plugin; a role (%s) does not give it%s", s.By, cli.CodexThreadWords(s.By))
		}

		// Nor is a Codex session another crew of the node could own: the crew this yes reads is the caller's pick (--crew), and the
		// push it runs is signed with the node's owner key.
		if err := a.OwnerHandIn(s, "a yes to a crew push"); err != nil {
			return err
		}

		if via == "" {
			return errors.New("--action-sum is a yes to a crew push, given through a plugin the crew file allows it (--by <plugin>); " +
				"in a terminal, run zmina crew push <node> yourself")
		}

		if pl, _ := s.Crew.PluginNamed(via); !pl.Allows(crew.PluginActionCrewPush) {
			return fmt.Errorf("plugin %s is not allowed the action %s (the crew file names it in the plugin's actions)", via,
				crew.PluginActionCrewPush)
		}

		store := cli.AskStore(s.Crew)

		ask, err := store.Get(id)
		if err != nil {
			return err
		}

		switch {
		case !ask.Open():
			return fmt.Errorf("%s is already %s (an ask takes its first answer)", ask.ID, ask.State)
		case ask.Action == nil || ask.Action.Kind != asks.ActionCrewPush:
			return fmt.Errorf("%s is not a crew push: --action-sum says yes to nothing else", ask.ID)
		case sum != ask.Action.Sum || asks.ActionSum(ask.ID, *ask.Action) != ask.Action.Sum:
			s.Log("hand", "crew-push", ask.Task, fmt.Sprintf("%s refused: a yes through plugin %s that names %s, not this ask's diff", ask.ID,
				via, txt.Short12(sum)))

			return fmt.Errorf("%s: the yes names %s, which is not this ask's diff: nothing is pushed, the ask stays open", ask.ID, txt.Short12(sum))
		case !ask.Action.Whole:
			// No plugin was shown this diff whole, so none was offered its yes.
			return fmt.Errorf("%s: its diff does not go whole to a plugin, so its yes is not given there: zmina crew push %s in a terminal",
				ask.ID, ask.Action.Node)
		}

		// From here the yes is this ask's: it is spent, whatever the files say.
		act := *ask.Action
		run = &cli.ActionRun{ID: ask.ID, Via: via, Task: ask.Task, Act: act}

		set, why := a.ActionWhy(act)
		run.Set = set

		state, by := asks.ActionPushing, "plugin "+via
		if why != "" {
			state = "refused: " + why
		}

		ask.Action.Result = state

		closed, err := todoflow.CloseAction(store, ask, state, by, s)
		if err != nil {
			return err
		}

		// The owner's yes is what a crew-sync rule in shadow is compared with.
		if err := rulework.RuleSettled(s, closed, true); err != nil {
			return err
		}

		s.Log("hand", "crew-push", ask.Task, fmt.Sprintf("%s yes, owner via plugin %s: %s to %s, source %s, target %s, action %s", ask.ID, via,
			act.Crew, act.Node, txt.Short12(act.Source), txt.Short12(act.Target), txt.Short12(act.Sum)))

		if why == "" {
			return nil
		}

		// Spent without a try: what the owner said yes to is not what is here. A file changed here since is shown as it would go.
		run = nil

		if set.Raw != nil && crew.SumOf(set.Raw) != act.Source {
			diff, _ := todoflow.ActionDiff(act.Node, act.Crew, act.TargetFile, set.Raw)
			fmt.Fprint(a.Out, diff)
		}

		if err := todoflow.ActionDone(s, ask.ID, act, via, ask.Task, state); err != nil {
			return err
		}

		return shift.Partial(fmt.Errorf("%s: %s", ask.ID, state))
	})
	if err != nil || run == nil {
		return err
	}

	// The one try, outside the lock: the file checked above, based on the file there the owner saw replaced.
	result, diff := a.ActionPush(ctx, run)
	if diff != "" {
		fmt.Fprint(a.Out, diff)
	}

	err = a.WithState(func(s *shift.Shift) error {
		store := cli.AskStore(s.Crew)

		ask, err := store.Get(run.ID)
		if err != nil {
			return err
		}

		if ask.Action != nil {
			ask.Action.Result = result
		}

		ask.Answer = result
		if err := store.Put(ask); err != nil {
			return err
		}

		return todoflow.ActionDone(s, run.ID, run.Act, run.Via, run.Task, result)
	})
	if err != nil {
		return err
	}

	if !strings.HasPrefix(result, "pushed") {
		return fmt.Errorf("%s: %s", run.ID, result)
	}

	fmt.Fprintln(a.Out, run.ID+" · yes · "+result)

	return nil
}
