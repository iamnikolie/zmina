package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// A crew push asked of the owner: a role asks with todo add --action crew-push <node> and nothing else; zmina reads the file
// there itself (as crew pull does), and keeps in the ask the node, the crew, both sums, the file there, the diff and the sum
// that binds them to the ask. The owner's yes comes through a plugin the crew file allows the action, and names that sum; zmina
// checks every field again against the files, and runs the push once, based on the file there that the owner saw replaced.

// actionFlags are the flags of todo add that put a role's words in an ask: an action ask is zmina's own words only.
var actionFlags = []string{"kind", "rec", "option", "reason", "title", "blocks", "security", "decide", "until"}

// actionDiff is the difference an action ask shows: the file on the node against this node's, made plain as crew push prints it.
// Its names are the ask's own, so the same files always give the same diff. whole says it is the whole difference as the files
// hold it, and fits a plugin's event: diffed line by line (not the note that the two are too different), both files valid UTF-8
// with no character that making it plain drops or a terminal would act on, no session tag in it, at most plugin.DiffMax
// characters. Only a whole diff is offered a plugin's yes.
func actionDiff(node, key string, there, here []byte) (diff string, whole bool) {
	raw, lineByLine := crew.UnifiedDiffWhole(there, here, node+"/"+key+" crew.yaml", "this node's crew.yaml")
	diff = mesh.PlainText(raw)

	whole = lineByLine && diff != "" && faithful(there) && faithful(here) && diff == raw && shift.MaskTags(diff) == diff &&
		utf8.RuneCountInString(diff) <= plugin.DiffMax

	return diff, whole
}

// faithful reports whether a file shows as it is: valid UTF-8, and nothing in it that making it plain would drop or change.
func faithful(raw []byte) bool {
	return utf8.Valid(raw) && mesh.PlainText(string(raw)) == string(raw)
}

// pushSetup is what a push from an ask sends and through what: this node, the crew's key there, this node's file.
type pushSetup struct {
	me  *mesh.Node
	key string
	raw []byte
}

// actionSetup checks what crew push checks before it sends anything, for a push to target: the owner's node, a node of this
// crew's nodes: that is not this one and has said crew_sync, a file within the cap that loads for every node, and the crew's key.
func (a *app) actionSetup(target string) (pushSetup, error) {
	cr, err := a.loadCrew()
	if err != nil {
		return pushSetup{}, err
	}

	me, err := openNode()
	if err != nil {
		return pushSetup{}, err
	}

	if !me.HoldsOwnerKey() {
		return pushSetup{}, errors.New("a crew push is signed with owner.key, which only the owner's node holds: it is asked and run there")
	}

	switch {
	case !cr.Spread():
		return pushSetup{}, errors.New("this crew's file declares no nodes:, so there is nothing to push")
	case target == me.Name:
		return pushSetup{}, fmt.Errorf("%s is this node", target)
	case !cr.HasNode(target):
		return pushSetup{}, fmt.Errorf("%s is not one of nodes: (%s)", target, strings.Join(cr.NodeNames(), ", "))
	}

	if why := crewSyncRefusal(peerOf(me, target)); why != "" {
		return pushSetup{}, errors.New(why)
	}

	raw, err := os.ReadFile(cr.Path)
	if err != nil {
		return pushSetup{}, fmt.Errorf("crew: %w", err)
	}

	if len(raw) > mesh.CrewFileMax {
		return pushSetup{}, fmt.Errorf("the crew file is %d bytes: a push carries at most %d", len(raw), mesh.CrewFileMax)
	}

	key, err := a.pushKey()
	if err != nil {
		return pushSetup{}, err
	}

	if _, err := crew.CheckPushed(filepath.Dir(cr.Path), raw, target); err != nil {
		return pushSetup{}, fmt.Errorf("this crew's file is not sent: %w", err)
	}

	return pushSetup{me: me, key: key, raw: raw}, nil
}

// meshTransport is how this node reaches a peer: ssh, or the test's pipes.
func (a *app) meshTransport() mesh.Transport {
	if a.pushTransport != nil {
		return a.pushTransport
	}

	return mesh.Exec{}
}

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

	set, err := a.actionSetup(target)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, peerActTimeout)
	defer cancel()

	// A request based on no file: the node writes nothing and answers with the file it holds.
	res, err := set.me.CrewPut(ctx, a.meshTransport(), target, mesh.TerminalRequest{Crew: set.key, Payload: set.raw, Base: pullBase})

	var conflict *mesh.CrewConflict

	switch {
	case errors.As(err, &conflict):
	case err != nil:
		return fmt.Errorf("%s: %w; nothing is asked (an ask never makes a crew there)", target, err)
	case res.Status == mesh.PutSame && res.Sum == crew.SumOf(set.raw):
		return fmt.Errorf("%s holds this node's file already (%s): nothing to push", target, short12(res.Sum))
	default:
		return fmt.Errorf("%s answered %q (%s) to a request based on no file: nothing is asked; zmina node ls shows what it tells", target,
			res.Status, short12(res.Sum))
	}

	switch {
	case conflict.Have == "":
		return fmt.Errorf("%s has no crew %s: an ask never makes one (zmina crew push %s --create is the owner's, in a terminal)", target,
			set.key, target)
	case conflict.Current == nil:
		return fmt.Errorf("%s's file is too big to show (over %d bytes): nothing is asked", target, mesh.CrewFileMax)
	case crew.SumOf(conflict.Current) != conflict.Have:
		return fmt.Errorf("%s sent a file that is not the one it names (%s): nothing is asked", target, short12(conflict.Have))
	}

	diff, whole := actionDiff(target, set.key, conflict.Current, set.raw)
	act := asks.Action{Kind: asks.ActionCrewPush, Node: target, Crew: set.key, Source: crew.SumOf(set.raw), Target: conflict.Have,
		TargetFile: conflict.Current, Diff: diff, Whole: whole}

	return a.withState(func(s *shift.Shift) error {
		ask.By = s.By
		if ask.Role == "" {
			ask.Role = ask.By
		}

		if ask.Task != "" {
			ask.Task = task.Normalize(ask.Task)
		}

		ask.Kind, ask.Title = asks.Decision, "crew push "+target
		ask.Text = fmt.Sprintf("Push this crew's file (%s) to %s: the file there (%s) is replaced by this node's (%s). The diff is what "+
			"%s gets; a yes runs the push once.", act.Crew, target, short12(act.Target), short12(act.Source), target)
		ask.Action = &act

		var ruleSaid string
		if typed {
			ruleSaid = rulework.RuleCrewSyncAsk(s.Crew, &ask)
		}

		store := askStore(s.Crew)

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
			target, short12(act.Source), short12(act.Target), short12(act.Sum)))
		fmt.Fprintln(a.out, added.ID)

		if ruleSaid != "" {
			fmt.Fprintln(a.err, "zmina:", ruleSaid)
		}

		return nil
	})
}

// actionPushing is the result of an action whose yes is being run; actionInFlight is how long it may stand so before a plugin
// is told of the ask as it stands (a push that never came back: its process was killed).
const (
	actionPushing  = "pushing"
	actionInFlight = 3 * peerActTimeout
)

// actionRun is a yes the checks let through: the ask, its action, and what to send.
type actionRun struct {
	id, via, task string
	act           asks.Action
	set           pushSetup
}

// actionYes is the owner's yes to an action ask, given through plugin voice with the sum it was shown (todo yes --by <plugin>
// --action-sum <sum>). A yes that is not this ask's (no plugin, a plugin not allowed the action, a role, another sum, an ask
// answered already) is refused and leaves the ask as it is. One that is spends the ask, whatever comes of it: the files are
// checked against every field of it, and the push is tried once, outside the state lock, based on the file there the owner
// saw replaced; then the result is written on the ask, in the event log and to the dispatcher.
func (a *app) actionYes(ctx context.Context, id, voice, sum string) error {
	var run *actionRun

	err := a.withState(func(s *shift.Shift) error {
		via, err := a.pluginVoice(s, voice)
		if err != nil {
			return err
		}

		// A role, a Codex session a seat owns or not, is never the owner's yes.
		if s.By != "hand" {
			return fmt.Errorf("a yes to a crew push is the owner's, through a plugin; a role (%s) does not give it%s", s.By, codexThreadWords(s.By))
		}

		// Nor is a Codex session another crew of the node could own: the crew this yes reads is the caller's pick (--crew), and the
		// push it runs is signed with the node's owner key.
		if err := a.ownerHandIn(s, "a yes to a crew push"); err != nil {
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

		store := askStore(s.Crew)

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
				via, short12(sum)))

			return fmt.Errorf("%s: the yes names %s, which is not this ask's diff: nothing is pushed, the ask stays open", ask.ID, short12(sum))
		case !ask.Action.Whole:
			// No plugin was shown this diff whole, so none was offered its yes.
			return fmt.Errorf("%s: its diff does not go whole to a plugin, so its yes is not given there: zmina crew push %s in a terminal",
				ask.ID, ask.Action.Node)
		}

		// From here the yes is this ask's: it is spent, whatever the files say.
		act := *ask.Action
		run = &actionRun{id: ask.ID, via: via, task: ask.Task, act: act}

		set, why := a.actionWhy(act)
		run.set = set

		state, by := actionPushing, "plugin "+via
		if why != "" {
			state = "refused: " + why
		}

		ask.Action.Result = state

		closed, err := closeAction(store, ask, state, by, s)
		if err != nil {
			return err
		}

		// The owner's yes is what a crew-sync rule in shadow is compared with.
		if err := ruleSettled(s, closed, true); err != nil {
			return err
		}

		s.Log("hand", "crew-push", ask.Task, fmt.Sprintf("%s yes, owner via plugin %s: %s to %s, source %s, target %s, action %s", ask.ID, via,
			act.Crew, act.Node, short12(act.Source), short12(act.Target), short12(act.Sum)))

		if why == "" {
			return nil
		}

		// Spent without a try: what the owner said yes to is not what is here. A file changed here since is shown as it would go.
		run = nil

		if set.raw != nil && crew.SumOf(set.raw) != act.Source {
			diff, _ := actionDiff(act.Node, act.Crew, act.TargetFile, set.raw)
			fmt.Fprint(a.out, diff)
		}

		if err := actionDone(s, ask.ID, act, via, ask.Task, state); err != nil {
			return err
		}

		return shift.Partial(fmt.Errorf("%s: %s", ask.ID, state))
	})
	if err != nil || run == nil {
		return err
	}

	// The one try, outside the lock: the file checked above, based on the file there the owner saw replaced.
	result, diff := a.actionPush(ctx, run)
	if diff != "" {
		fmt.Fprint(a.out, diff)
	}

	err = a.withState(func(s *shift.Shift) error {
		store := askStore(s.Crew)

		ask, err := store.Get(run.id)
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

		return actionDone(s, run.id, run.act, run.via, run.task, result)
	})
	if err != nil {
		return err
	}

	if !strings.HasPrefix(result, "pushed") {
		return fmt.Errorf("%s: %s", run.id, result)
	}

	fmt.Fprintln(a.out, run.id+" · yes · "+result)

	return nil
}

// actionWhy is what a yes to the crew push act is run with, and why it cannot be run ("" when it can): what crew push checks before
// it sends (actionSetup), then the ask's files against this node's now: the crew, this node's file the one the yes was given to, the
// target file the one of its sum, the diff the one of the files and whole.
func (a *app) actionWhy(act asks.Action) (pushSetup, string) {
	set, err := a.actionSetup(act.Node)

	switch {
	case err != nil:
		return set, err.Error()
	case set.key != act.Crew:
		return set, fmt.Sprintf("the ask is for crew %s, this is %s", act.Crew, set.key)
	case crew.SumOf(set.raw) != act.Source:
		return set, fmt.Sprintf("drift: this node's file is %s now, not %s the yes was given to", short12(crew.SumOf(set.raw)),
			short12(act.Source))
	case crew.SumOf(act.TargetFile) != act.Target:
		return set, "the ask does not hold together: its target file is not the one of its sum"
	}

	switch diff, whole := actionDiff(act.Node, act.Crew, act.TargetFile, set.raw); {
	case diff != act.Diff:
		return set, "the ask does not hold together: its diff is not the one of its files"
	case !whole:
		return set, "the diff of its files is not whole (too different to show line by line, a character it could not show, or too " +
			"long): zmina crew push " + act.Node + " in a terminal"
	}

	return set, ""
}

// closeAction closes an action ask as yes, with what came of it.
func closeAction(store *asks.Store, ask asks.Ask, answer, by string, s *shift.Shift) (asks.Ask, error) {
	act := ask.Action

	closed, err := store.CloseBy(ask.ID, asks.Yes, answer, by, s.Now())
	if err != nil {
		return closed, err
	}

	closed.Action = act

	return closed, store.Put(closed)
}

// actionPush sends the file once and says how it ended: pushed, refused (the file there is not the one the owner saw replaced:
// nothing written, with the difference against the file there now), or failed.
func (a *app) actionPush(ctx context.Context, run *actionRun) (result, diff string) {
	ctx, cancel := context.WithTimeout(ctx, peerActTimeout)
	defer cancel()

	act, set := run.act, run.set

	res, err := set.me.CrewPut(ctx, a.meshTransport(), act.Node, mesh.TerminalRequest{Crew: act.Crew, Payload: set.raw, Base: act.Target})

	var conflict *mesh.CrewConflict

	switch {
	case errors.As(err, &conflict):
		if conflict.Current != nil {
			diff, _ = actionDiff(act.Node, act.Crew, conflict.Current, set.raw)
		}

		return fmt.Sprintf("refused: drift: %s's file is %s now, not %s the yes was given to; nothing was written", act.Node,
			short12(orNone(conflict.Have)), short12(act.Target)), diff
	case err != nil:
		return "failed: " + mesh.Plain(err.Error()), ""
	case res.Sum != crew.SumOf(set.raw):
		return fmt.Sprintf("failed: %s answers that it holds %s after the push, which is not the file sent (%s)", act.Node, short12(res.Sum),
			short12(crew.SumOf(set.raw))), ""
	}

	for _, w := range res.Warnings {
		fmt.Fprintf(a.err, "zmina: warning: %s: %s\n", act.Node, mesh.Plain(w))
	}

	if err := set.me.MarkPushed(act.Node, act.Crew, res.Sum); err != nil {
		fmt.Fprintf(a.err, "zmina: warning: the sum of the file now on %s could not be kept (%v): the next push to it asks for --base\n", act.Node, err)
	}

	return pushedLine(act.Node, act.Crew, res), ""
}

// actionDone is the trail of a yes to an action: the event, the dispatcher's note (a refusal says how to ask again, with the
// diff as it is now), the task it is about marked answered.
func actionDone(s *shift.Shift, id string, act asks.Action, via, taskID, result string) error {
	s.Log("hand", "crew-push", taskID, fmt.Sprintf("%s %s", id, result))

	note := fmt.Sprintf("%s · yes: crew push %s: %s", id, act.Node, result)
	if !strings.HasPrefix(result, "pushed") {
		note += "; a new ask shows the diff as it is now: zmina todo add --action crew-push " + act.Node
	}

	note += " (answered through plugin " + via + ")"

	if _, err := s.Note("hand", note, false); err != nil {
		return err
	}

	if err := markTaskAnswered(s, id, "hand", via); err != nil {
		return err
	}

	s.Deliver()

	return nil
}
