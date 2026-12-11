package todoanswer

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/rulework"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/work"
)

// yesShown checks that a yes takes the recommendation that was shown: a yes that names its sum (--rec-sum) is refused when
// the ask's recommendation is another now (edited since it was shown), and a plugin's yes must name one, so a button
// sent before an edit never approves what replaced it. A yes typed by hand, or given on the page, sees the ask as it is.
// Checked under the state lock, with the close that follows.
func yesShown(ask asks.Ask, action, via, recSum string) error {
	if action != "yes" || ask.Kind == asks.Decided {
		return nil
	}

	if recSum == "" {
		if via != "" {
			return fmt.Errorf("%s: this yes does not say which recommendation it was shown (a card from an older zmina): answer it again from what is shown now", ask.ID)
		}

		return nil
	}

	if asks.RecSum(ask.Rec) != strings.ToLower(strings.TrimSpace(recSum)) {
		return fmt.Errorf("%s: the recommendation changed since it was shown; it is now: %s", ask.ID, txt.Clip(ask.Rec, 200))
	}

	return nil
}

// AnswerTodo closes an ask (yes, done, answer, park) or answers a waiting task (answer, park), and queues the
// answer for the dispatcher as a note from `from` — "A-3 · yes: <rec>", "T-62 · <words>", "A-4 · later" — unless
// `from` is the dispatcher itself. A decided ask is the owner's to read: when he closes it with yes, done, ignore or park
// (in a terminal, on the page, through a plugin) nothing is queued (reviewed, fine), and an answer queues "A-5 · redo:
// <words> — decided: <text>" (he disagrees: the dispatcher acts on it). A role that closes one records what the owner
// said, as for any ask: the dispatcher is told. The role that asked an ask that is not a decided one is given the answer too
// (tellAsker), and the dispatcher's note says so; when that role is not up, it is not, and the note says the dispatcher sends it. via is the plugin the owner answered through, when he did: the note says so. The first
// answer wins: an item that is closed or answered already is refused, whoever answers. The caller holds the state lock. It
// returns the line to print.
func AnswerTodo(s *shift.Shift, from, via, action, id, words, recSum string) (string, error) {
	id = asks.Normalize(id)
	if action == "answer" && strings.TrimSpace(words) == "" {
		return "", errors.New("an answer needs words")
	}

	var (
		a   answerStep
		err error
	)

	switch {
	case strings.HasPrefix(id, "A-"):
		a, err = answerAsk(s, from, via, action, id, words, recSum)
	case strings.HasPrefix(id, "T-"):
		a, err = answerTask(s, from, via, action, id, words)
	case strings.HasPrefix(id, "L-"):
		a, err = answerLater(s, from, action, id)
	default:
		return "", fmt.Errorf("%s: not an ask (A-n), a waiting task (T-n) or a parked item (L-n)", id)
	}

	if a.stop {
		return a.line, err
	}

	if err != nil {
		return "", err
	}

	return finishAnswer(s, from, via, action, a)
}

// answerStep is what one family's branch of AnswerTodo worked out for the steps they share: the item's id and the note for
// the dispatcher, or the line to print when the branch finished the answer itself (stop).
type answerStep struct {
	id, note string
	// reviewed is a decided ask the owner read and found fine (or parked): nothing is queued. decided is any answer to
	// a decided ask, which is no answer to the task it is about.
	reviewed, decided bool
	// told is the role that asked, given the answer as well (tellAsker); "" when none was. down is the role that asked when
	// it is not up: it is not given the answer, the dispatcher sends it (its send starts the seat). woke says told was down and
	// the answer started it on its task (wakeAsker).
	told, down string
	woke       bool
	// away is the role that asked when the crew file places it on another node, and where (<node>/<crew>): not told from here,
	// and the answer says so with the command that reaches it.
	away, awayAt string
	// stop says the branch is done: line is what AnswerTodo returns, and nothing after the branch runs.
	stop bool
	line string
}

// answerAsk is AnswerTodo for an ask (A-n): who may answer it, the checks, the close, and the note. A question addressed to a
// lead is answered by LeadAnswer, which stops the answer there.
func answerAsk(s *shift.Shift, from, via, action, id, words, recSum string) (answerStep, error) {
	store := askStore(s.Crew)

	ask, err := store.Get(id)
	if err != nil {
		return answerStep{}, err
	}

	// A question addressed to a role (a worker's, to its lead) is that role's to answer, or the owner's own.
	lead, err := todoflow.AddressedAnswer(ask, s.Crew.Canonical(from), via)
	if err != nil {
		return answerStep{}, err
	}

	if lead {
		line, err := LeadAnswer(s, from, action, ask, words, recSum)

		return answerStep{line: line, stop: true}, err
	}

	st := map[string]asks.State{"yes": asks.Yes, "done": asks.Done, "answer": asks.Answered,
		"park": asks.Parked, "ignore": asks.Ignored}[action]
	decided := ask.Kind == asks.Decided
	reviewed := decided && action != "answer" && (from == "hand" || from == "ui" || via != "")

	wasAgreed, err := askAnswerable(ask, action, via, recSum, decided)
	if err != nil {
		return answerStep{}, err
	}

	// The works a question about stuck works lists are dropped before it closes: a close lost after them asks again, and the
	// works dropped already are passed over.
	dropped, err := dropStuck(s, ask, from, via, action, words)
	if err != nil {
		return answerStep{}, err
	}

	if ask, err = closeAsk(s, store, ask, from, via, st, words, wasAgreed); err != nil {
		return answerStep{}, err
	}

	note, chosen, err := askNote(s, ask, from, action, words, decided)
	if err != nil {
		return answerStep{}, err
	}

	if len(dropped) > 0 {
		note += " (zmina dropped " + strings.Join(dropped, ", ") + ")"
	}

	var (
		told, down string
		woke       bool
	)

	if decided {
		note += " — decided: " + txt.Clip(ask.Text, 120)
	} else {
		note += " — " + txt.Clip(ask.Text, 120)
		told, down, woke = tellAsker(s, ask, from, via, action, chosen)
	}

	step := answerStep{id: ask.ID, note: note, reviewed: reviewed, decided: decided, told: told, down: down, woke: woke}
	if !decided && told == "" && down == "" {
		step.away, step.awayAt = todoflow.AskerAway(s, ask, from)
	}

	return step, nil
}

// askAnswerable checks the answer against the ask before anything is written: a crew push is not answered with a yes here, a yes
// needs a recommendation, it takes the one that was shown, and an ask closed already is refused. It returns the verdict of the
// rule that took the item, as it stood before the close.
func askAnswerable(ask asks.Ask, action, via, recSum string, decided bool) (wasAgreed string, err error) {
	// A crew push's yes runs it: it is the owner's through a plugin allowed it, with the sum of the diff it showed (actionYes),
	// never a yes on the page, in a terminal or from a role.
	if action == "yes" && ask.Action != nil {
		return "", fmt.Errorf("%s is a crew push: its yes is the owner's, through a plugin the crew file allows it, with the sum "+
			"of the diff it showed; in a terminal, zmina crew push %s does it yourself", ask.ID, ask.Action.Node)
	}

	if action == "yes" && ask.Rec == "" && !decided {
		return "", fmt.Errorf("%s has no recommendation to say yes to: answer it", ask.ID)
	}

	if err := yesShown(ask, action, via, recSum); err != nil {
		return "", err
	}

	if ask.Rule != nil {
		wasAgreed = ask.Rule.Agreed
	}

	// The first answer wins: an item closed already is refused before anything is written, its kind's demotion too.
	if err := ask.Answerable(); err != nil {
		return "", err
	}

	return wasAgreed, nil
}

// closeAsk closes the ask as the owner answered it, and returns it as closed: his answer in words to an item a rule took
// demotes its kind first, and a close that changed the rule's verdict on it is settled after.
func closeAsk(s *shift.Shift, store *asks.Store, ask asks.Ask, from, via string, st asks.State, words, wasAgreed string) (asks.Ask, error) {
	// His answer in words to an item a rule took demotes its kind before the item closes: a close that stops halfway leaves
	// the kind demoted, never his answer without it.
	if st == asks.Answered {
		if err := rulework.RuleDemote(s, ask, todoflow.AnsweredBy(s, from, via), words); err != nil {
			return ask, err
		}
	}

	var err error
	if ask, err = store.CloseBy(ask.ID, st, words, todoflow.AnsweredBy(s, from, via), s.Now()); err != nil {
		return ask, err
	}

	// His answer is compared with a shadow rule's verdict; a decided item he found fine was compared already.
	if ask.Rule != nil && ask.Rule.Agreed != wasAgreed {
		if err := rulework.RuleSettled(s, ask, true); err != nil {
			return ask, err
		}
	}

	return ask, nil
}

// askNote writes the dispatcher's note for the closed ask, up to its text: what the owner chose, and a rule's demotion on a
// redo. It returns, too, what the role that asked is told the owner chose: his words, or where a park put it.
func askNote(s *shift.Shift, ask asks.Ask, from, action, words string, decided bool) (note, chosen string, err error) {
	// What the role that asked is told the owner chose: his words, or where a park put it.
	chosen = words

	switch action {
	case "yes":
		note = ask.ID + " · yes"
		if ask.Rec != "" {
			note += ": " + ask.Rec
		}
	case "done":
		note = ask.ID + " · done"
	case "answer":
		note = ask.ID + " · " + words
		if decided {
			note = ask.ID + " · redo: " + words
		}
	case "ignore":
		note = ask.ID + " · ignored"
	case "park":
		it, err := laterStore(s.Crew).Add(later.Item{Text: ask.Text, Note: "from " + ask.ID, By: from}, s.Now())
		if err != nil {
			return "", "", err
		}

		note = ask.ID + " · later (" + it.ID + ")"
		chosen = it.ID
	}

	// A redo of an item a rule took demotes its kind to shadow at once.
	demoted, err := rulework.RuleRedone(s, ask, words)
	if err != nil {
		return "", "", err
	}

	note += demoted

	return note, chosen, nil
}

// answerTask is AnswerTodo for a waiting task (T-n): answer, park or ignore it. An ignore marks the task off the todo
// before the answer is queued.
func answerTask(s *shift.Shift, from, via, action, id, words string) (answerStep, error) {
	t, err := taskStore(s.Crew).Get(id)
	if err != nil {
		return answerStep{}, err
	}

	// The first answer wins over a plugin's: a waiting task the owner has answered, or set aside, since it last changed
	// waits on him no more, and a late tap on a phone does not answer it again. At the keyboard a follow-up answer, or one
	// after he set it aside, is his to give as it always was.
	if via != "" && t.State == task.Waiting && (action == "answer" || action == "park" || action == "ignore") &&
		(t.Answered.After(t.Updated) || t.Ignored.After(t.Updated)) {
		return answerStep{}, fmt.Errorf("%s is already answered (a plugin's answer is its first: answer it in a terminal to say more)", t.ID)
	}

	var note string

	switch action {
	case "answer":
		note = t.ID + " · " + words
	case "park":
		note = t.ID + " · later"
	case "ignore":
		// Off the todo only: the task itself stays as it is.
		t.Ignored, t.AnsweredBy = s.Now(), todoflow.AnsweredBy(s, from, via)
		if err := taskStore(s.Crew).Put(t); err != nil {
			return answerStep{}, err
		}

		note = t.ID + " · ignored"
	default:
		return answerStep{}, fmt.Errorf("%s is a task: answer, park or ignore it", t.ID)
	}

	return answerStep{id: t.ID, note: note}, nil
}

// answerLater is AnswerTodo for a parked item (L-n): bring it back, drop it, finish it, or park it again. Parking it again
// stops the answer there: nothing is queued for the dispatcher.
func answerLater(s *shift.Shift, from, action, id string) (answerStep, error) {
	store := laterStore(s.Crew)

	it, err := store.Get(id)
	if err != nil {
		return answerStep{}, err
	}

	var note string

	switch action {
	case "back":
		// The dispatcher brings it back: it takes the item into a task (zmina later take) or asks.
		if !it.Open() {
			return answerStep{}, fmt.Errorf("%s is already %s", it.ID, it.State)
		}

		// Off the todo: the turn is the dispatcher's.
		if !it.Back.IsZero() {
			it.Back = time.Time{}
			if err := store.Put(it); err != nil {
				return answerStep{}, err
			}
		}

		note = it.ID + " · bring back — " + txt.Clip(it.Text, 120)
	case "drop", "done":
		st := map[string]later.State{"drop": later.Dropped, "done": later.Done}[action]
		if it, err = store.Close(it.ID, st, "", s.Now()); err != nil {
			return answerStep{}, err
		}

		note = it.ID + " · " + string(st) + " — " + txt.Clip(it.Text, 120)
	case "park":
		// Back on the parked list, off the todo; nothing for the dispatcher to do.
		if !it.Open() {
			return answerStep{}, fmt.Errorf("%s is already %s", it.ID, it.State)
		}

		it.Back = time.Time{}
		if err := store.Put(it); err != nil {
			return answerStep{}, err
		}

		s.Log(from, "later", it.ID, "parked again")

		return answerStep{line: it.ID + " · parked again", stop: true}, nil
	default:
		return answerStep{}, fmt.Errorf("%s is parked: bring it back, park it again, or drop it", it.ID)
	}

	return answerStep{id: it.ID, note: note}, nil
}

// finishAnswer is the end AnswerTodo's families share: the note says how the owner answered and who was told, it is queued
// for the dispatcher (unless it is the one answering, or the ask was only reviewed), the task's turn passes to the dispatcher,
// and the answer is logged. It returns the line to print.
func finishAnswer(s *shift.Shift, from, via, action string, a answerStep) (string, error) {
	id, note := a.id, a.note

	switch {
	case via != "":
		// Through a plugin: the owner's own answer, given on his phone or wherever the plugin reaches him.
		note += " (answered through plugin " + via + ")"
	case from != "hand" && from != "ui" && s.By != "hand" && s.By != "ui":
		// A role that records what the owner said in chat says so: the answer is his words relayed, not his own click.
		note += " (the owner's answer in chat, recorded by " + from + ")"
	}

	// The role that asked has the answer already: the dispatcher need not pass it on.
	// A role that asked and is not up has nothing yet: the dispatcher sends it the answer, and its send starts the seat.
	var toldSay string

	switch {
	case a.told != "" && a.woke:
		note += "; " + a.told + ", who asked, was down: started on its task and told"
		toldSay = "; " + a.told + " was down: started it, told"
	case a.told != "":
		note += "; " + a.told + ", who asked, is told"
		toldSay = "; told " + a.told
	case a.down != "":
		note += "; " + a.down + ", who asked, is down: send it the answer"
		toldSay = "; " + a.down + " is down: not told"
	case a.away != "":
		// Never silent: the asker runs on another node, and the answer is not carried there from this one.
		note += "; " + a.away + ", who asked, is placed on " + a.awayAt + ": not told from this node"
		toldSay = "; " + a.away + " is placed on " + a.awayAt + ": not told from this node (zmina attach " + a.awayAt + " " + a.away + ")"
	}

	// The note is how the dispatcher hears an answer given elsewhere; one it records itself it has already.
	role, _, _ := strings.Cut(from, "#")
	self := role == s.Crew.Dispatcher

	// The answer is written already: its note is queued past a full queue, never refused (OwnerNote).
	if !self && !a.reviewed {
		if _, err := s.OwnerNote(from, note); err != nil {
			return "", err
		}
	}

	// The task's turn is the dispatcher's now: it leaves the todo until the task changes. A decided item is not the
	// task's question, so it leaves the task as it is.
	if !a.decided {
		if err := todoflow.MarkTaskAnswered(s, id, from, via); err != nil {
			return "", err
		}
	}

	s.Log(from, "answered", todoflow.TaskOf(s, id), note)

	// An answer given in a terminal says the owner is at the machine, which holds a plugin's pushes for a while.
	if from == "hand" && via == "" {
		touchOwner(s)
	}

	if self {
		return id + " · " + action + " · recorded" + toldSay, nil
	}

	if a.reviewed {
		if action == "park" {
			return id + " · park · parked, nothing queued", nil
		}

		return id + " · " + action + " · reviewed, nothing queued", nil
	}

	// The answer goes to the dispatcher now when it can take it, else with the beat.
	s.Deliver()

	return id + " · " + action + " · queued for the dispatcher" + toldSay, nil
}

// tellAsker queues the owner's answer to an ask for the role that asked it, as a line that waits for its ack and is about the ask's
// task (send --when-idle --task), so that nobody passes it on by hand. It returns the role told, "" when none was: the asker is the
// owner, the dispatcher (its note is the answer), the one recording the answer, a role the crew file no longer has, one placed on
// another node or moving there, or its queue is full (logged). An asker that is not up (as send sees it: never started, released,
// put down) is started on the ask's task first when the crew file says reconcile: assign and the task is its own and open or
// waiting (wakeAsker): woke says so, and the line goes to it as to one that was up. Otherwise it is not told and nothing is queued
// for it: it is returned as down, for the dispatcher to send it the answer, whose send starts the seat. The ask is closed before
// this, and stays so whatever happens here. words is the owner's text for an answer, the parked item's id for a park.
func tellAsker(s *shift.Shift, ask asks.Ask, from, via, action, words string) (told, down string, woke bool) {
	asker := todoflow.AskerOf(s, ask, from)
	if asker == "" {
		return "", "", false
	}

	var chose string

	switch action {
	case "yes":
		chose = "yes, your recommendation «" + todoflow.Quoted(ask.Rec, todoflow.TurnAnswerMax) + "»"
	case "done":
		chose = "done"
	case "answer":
		chose = "«" + todoflow.Quoted(words, todoflow.TurnAnswerMax) + "»"
	case "park":
		chose = "parked for later as " + words
	case "ignore":
		chose = "set aside"
	default:
		return "", "", false
	}

	if !todoflow.AskerUp(s, asker) {
		if !wakeAsker(s, ask, asker, via) {
			return "", asker, false
		}

		woke = true
	}

	switch {
	case via != "":
		chose += ", through plugin " + via
	case from == "ui":
		chose += ", on the page"
	case from == "hand":
		chose += ", in a terminal"
	default:
		chose += ", said in chat and recorded by " + from
	}

	line := "[zmina] The owner answered your " + ask.ID + " («" + todoflow.Quoted(ask.Text, todoflow.TurnHeadMax) + "»): " + chose +
		". It is recorded in the ledger (zmina log)."

	if !todoflow.QueueAsker(s, asker, ask, line) {
		return "", "", false
	}

	return asker, "", woke
}

// wakeAsker starts the role that asked, down when the owner answered, on the ask's task, so that the answer reaches it without the
// dispatcher passing it on: with reconcile: assign, for an answer the owner gave himself (in a terminal, on the page, through a
// plugin) or the dispatcher recorded (who may start seats, as its send does), when the ask is about a task the asker holds and that
// is open or waiting on this answer. A parked or closed task is not worked on for an answer, and a role recording what the owner
// said starts no seat (seats would start one another). The start is task new's (shift.StartOnTask: its worktree, its conversation,
// its packet handed), refused for the same reasons (put down by hand, asleep, broken, holding other work); a refusal is logged and
// leaves the asker down. It reports whether the asker is up on the task now.
func wakeAsker(s *shift.Shift, ask asks.Ask, asker, via string) bool {
	if !s.Crew.Reconcile.Assign || ask.Task == "" || s.Tasks == nil {
		return false
	}

	switch by, _, _ := strings.Cut(s.By, "#"); {
	case via != "", s.By == "hand", s.By == "ui", by != "" && by == s.Crew.Dispatcher:
	default:
		return false
	}

	t, err := s.Tasks.Get(ask.Task)
	if err != nil || s.Crew.Canonical(t.Role) != asker || (t.State != task.Open && t.State != task.Waiting) {
		return false
	}

	started, why := s.StartOnTask(t)

	switch {
	case started && why != "":
		s.Log(asker, "answer-started", t.ID, "up for the owner's answer to "+ask.ID+" (reconcile: assign); its packet was not handed: "+why)
	case started:
		s.Log(asker, "answer-started", t.ID, "up for the owner's answer to "+ask.ID+" (reconcile: assign)")
	default:
		s.Log(asker, "answer-refused", t.ID, "the owner's answer to "+ask.ID+" did not start it: "+why)
	}

	return started
}

// touchOwner notes that the owner answered in a terminal just now, for the crews that have plugins to hold a push by.
func touchOwner(s *shift.Shift) {
	// A role that says --from hand is no owner at the machine: it could hold the owner's pushes for as long as it liked.
	if len(s.Crew.Plugins) == 0 || os.Getenv("ZMINA_ROLE") != "" {
		return
	}

	now := s.Now()
	_ = plugin.UpdateOwner(s.Crew.Layout().PluginOwner(), now, func(o *plugin.Owner) { o.Active = now })
}

// dropStuck drops the works a question about stuck works lists (asks.Ask.Stuck) that the answer drops (work.StuckDrops): his
// words, or the recommendation a yes takes, which keeps them all. A work closed already is passed over, so a retry is harmless.
// It returns the works it dropped.
func dropStuck(s *shift.Shift, ask asks.Ask, from, via, action, words string) ([]string, error) {
	answer := map[string]string{"answer": words, "yes": ask.Rec}[action]
	if len(ask.Stuck) == 0 || answer == "" {
		return nil, nil
	}

	store := workStore(s.Crew)
	by := todoflow.AnsweredBy(s, from, via)

	var dropped []string

	for _, id := range work.StuckDrops(ask.Stuck, answer) {
		w, err := store.Get(id)
		if err != nil || !w.State.Open() {
			continue
		}

		if _, err := store.Close(id, work.Dropped, by, "stuck, dropped by the answer to "+ask.ID, s.Now()); err != nil {
			return dropped, err
		}

		s.Log("", "work", id, "dropped: stuck, by the answer to "+ask.ID)

		dropped = append(dropped, id)
	}

	return dropped, nil
}
