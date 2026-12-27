package todoflow

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// DecidedKeep is how long a decided item stays on the list: an older one is not shown, and the next todo decided
// closes it (ExpireDecided).
const DecidedKeep = 7 * 24 * time.Hour

// parkedRef is a parked item named in a text.
var parkedRef = regexp.MustCompile(`\bL-[0-9]+\b`)

// LaterStates is the state of every parked item that reads, by id.
func LaterStates(c *crew.Crew) map[string]later.Item {
	items, _, _ := laterStore(c).Scan()

	out := make(map[string]later.Item, len(items))
	for _, it := range items {
		out[it.ID] = it
	}

	return out
}

// TwinClosed says how the parked items an open check names (its title, else its text: a reminder about L-26) were closed,
// when every one of them was, or "" while one is open, does not read or the check names none: the check stood for them,
// and is over with them.
func TwinClosed(a asks.Ask, parked map[string]later.Item) string {
	if a.Kind != asks.Check || !a.Open() {
		return ""
	}

	refs := parkedRef.FindAllString(cmp.Or(a.Title, a.Text), -1)
	if len(refs) == 0 {
		return ""
	}

	var how []string

	for _, id := range slices.Compact(slices.Sorted(slices.Values(refs))) {
		it, ok := parked[id]
		if !ok || it.Open() {
			return ""
		}

		how = append(how, id+" "+later.StateText(it))
	}

	return strings.Join(how, ", ")
}

// CloseTwins closes each open check whose parked items are all closed (TwinClosed): done, by zmina, with how they
// closed in the answer, one twin-closed event for each. The caller holds the state lock.
func CloseTwins(s *shift.Shift) {
	store := askStore(s.Crew)
	all, _, _ := store.Scan()
	parked := LaterStates(s.Crew)

	for _, a := range all {
		how := TwinClosed(a, parked)
		if how == "" {
			continue
		}

		if _, err := store.Close(a.ID, asks.Done, how+"; zmina closed it", s.Now()); err == nil {
			s.Log(a.Role, "twin-closed", a.Task, a.ID+": "+how)
		}
	}
}

// StaleLessonQuestion reports whether an ask is a lessons run's questions as an earlier build put them on the owner's
// todo: made by the ticker, a check, with that title. The questions are the dispatcher's now.
func StaleLessonQuestion(a asks.Ask) bool {
	return a.Open() && a.By == "ticker" && a.Kind == asks.Check && a.Title == lesson.QuestionsTitle
}

// MoveLessonQuestions hands each such todo to the dispatcher, its questions whole in the note, and closes it as done
// by zmina with why in the answer; the plugins told of it hear it closed. One whose note could not be queued stays, for
// the next beat. The caller holds the state lock.
func MoveLessonQuestions(s *shift.Shift) {
	store := askStore(s.Crew)
	all, _, _ := store.Scan()

	for _, a := range all {
		if !StaleLessonQuestion(a) {
			continue
		}

		if _, err := s.Note("ticker", lesson.QuestionsNote(a.ID+", from the owner's todo: "+a.Text), false); err != nil {
			continue
		}

		if _, err := store.Close(a.ID, asks.Done, lesson.QuestionsMoved, s.Now()); err != nil {
			continue
		}

		s.Log("ticker", "lessons-asked", "", a.ID+": "+lesson.QuestionsMoved)
	}
}

// Lapses reports whether an ask lapses when it is left unanswered: an open decision or check written as a look, not a
// reminder that rang (the owner set it himself), in a crew with an ask_shelf. An unclassed ask (from an older zmina, or
// one zmina made itself) never does: it may be what must not be taken by default. Nor does a decision with an Until: its
// own time decides (PassUntil), never the shelf.
func Lapses(a asks.Ask, c *crew.Crew) bool {
	return a.Open() && (a.Kind == asks.Decision || a.Kind == asks.Check) && a.Looks() && a.By != "alarm" &&
		!untilGoverned(a) && c.AskShelfD() > 0
}

// Lapsed reports whether an ask that lapses has waited past the crew's ask_shelf since it became a look.
func Lapsed(a asks.Ask, c *crew.Crew, now time.Time) bool {
	return Lapses(a, c) && now.Sub(a.ShelfStart()) >= c.AskShelfD()
}

// LapseOwed reports whether a closed ask still owes what its lapse did: a task to settle or a note to tell.
func LapseOwed(a asks.Ask) bool { return a.Lapse != nil }

// SettleLapses does what each lapsed ask still owes: its waiting task settled (answered for a recommendation taken, set
// aside otherwise; a task gone, or no longer waiting, has nothing to settle) and the dispatcher's note queued. What is done
// is marked in the ask's file, the rest stays for the next beat; once both are done the mark goes. A note is marked only
// once state.json holds it (tellLapse); one the dispatcher has but the ask did not mark is marked the next beat, not
// queued again. The caller holds the state lock.
func SettleLapses(s *shift.Shift) {
	store := askStore(s.Crew)
	all, _, _ := store.Scan()
	tasks := taskStore(s.Crew)

	for _, a := range all {
		if !LapseOwed(a) {
			continue
		}

		l := *a.Lapse
		if !l.TaskDone {
			l.TaskDone = settleLapsedTask(s, tasks, l)
		}

		if !l.NoteDone {
			l.NoteDone = tellLapse(s, a.ID, l)
		}

		if l.Asker != "" && !l.AskerDone {
			l.AskerDone = tellLapsedAsker(s, a, l)
		}

		if l == *a.Lapse {
			continue
		}

		a.Lapse = &l
		if l.TaskDone && l.NoteDone && (l.Asker == "" || l.AskerDone) {
			a.Lapse = nil
		}

		if err := store.Put(a); err != nil {
			s.Log("zmina", "lapse-failed", l.Task, a.ID+": "+err.Error())
		}
	}
}

// tellLapse queues a lapsed ask's note for the dispatcher and reports whether it is told: committed in state.json, so
// the ask's file may stop owing it. A note queued in memory only is not told: a state that then fails to save, or a
// crash before it does, would lose it with the debt already cleared. A note the dispatcher already has (it waits in his
// queue, or was delivered and waits for his ack) is told: one committed before a crash kept its mark from the ask's file
// is not queued twice.
func tellLapse(s *shift.Shift, id string, l asks.Lapse) bool {
	if s.Noted("zmina", l.Note) {
		return lapseSaved(s, l.Task, id)
	}

	if _, err := s.Note("zmina", l.Note, false); err != nil {
		s.Log("zmina", "lapse-note-waits", l.Task, id+": "+err.Error())

		return false
	}

	return lapseSaved(s, l.Task, id)
}

// lapseSaved saves the state a lapse's line was queued in and reports whether it is saved: a line queued in memory only is
// not told yet.
func lapseSaved(s *shift.Shift, taskID, id string) bool {
	if s.Flush == nil {
		return false
	}

	if err := s.Flush(); err != nil {
		s.Log("zmina", "lapse-note-waits", taskID, id+": the line is not saved yet: "+err.Error())

		return false
	}

	return true
}

// tellLapsedAsker queues a lapse's line for the role that asked (tellLapse for the dispatcher's note) and reports whether
// it is told: saved in state.json, queued now or there already (queued, or delivered and waiting for its ack), or the role
// is gone from the crew file.
func tellLapsedAsker(s *shift.Shift, a asks.Ask, l asks.Lapse) bool {
	if _, err := s.Role(l.Asker); err != nil {
		return true
	}

	if slices.ContainsFunc(s.State.Role(l.Asker).Inbox, func(v string) bool { return strings.HasPrefix(v, l.Line) }) {
		return lapseSaved(s, l.Task, a.ID)
	}

	for _, k := range s.State.Acks {
		if k.Role == l.Asker && k.Text == l.Line {
			return lapseSaved(s, l.Task, a.ID)
		}
	}

	if !QueueAsker(s, l.Asker, a, l.Line) {
		return false
	}

	return lapseSaved(s, l.Task, a.ID)
}

// untilGoverned reports whether an ask's own time (todo add --until) decides what becomes of it unanswered, not the
// shelf: a decision, not a crew push, with an Until. A check and an ask with no Until are not.
func untilGoverned(a asks.Ask) bool {
	return a.Kind == asks.Decision && a.Action == nil && !a.Until.IsZero()
}

// UntilPassed reports whether an open decision is past the time its asker gave and the beat has not acted on it yet: at
// Until or after, never before.
func UntilPassed(a asks.Ask, now time.Time) bool {
	return a.Open() && untilGoverned(a) && a.Passed.IsZero() && !now.Before(a.Until)
}

// RecordPassed records the recommendation a passed ask takes as a decided item of the role that asked, taken by lapse:
// the owner reads it on his list and answers it to redo it. One made already for this ask (a close that did not write
// after it), known by the ask's id in its text whatever day it is now, is not made again.
func RecordPassed(s *shift.Shift, store *asks.Store, all []asks.Ask, a asks.Ask, when string) error {
	head := "Took " + a.ID + "'s recommendation «"
	if slices.ContainsFunc(all, func(d asks.Ask) bool {
		return d.Kind == asks.Decided && d.By == "zmina" && strings.HasPrefix(d.Text, head)
	}) {
		return nil
	}

	text := head + a.Rec + "», unanswered " + when + ": " + a.Text

	role := a.Role
	if role == "" {
		role = a.By
	}

	d, err := store.Add(asks.Ask{Kind: asks.Decided, Text: text, Title: a.Title, Project: a.Project, Task: a.Task, Role: role,
		By: "zmina", Reason: "the owner did not answer by its time (todo add --until): taken by lapse, not by the owner"}, s.Now())
	if err != nil {
		return err
	}

	s.Log(d.Role, "decided", d.Task, d.ID+": "+d.Text)

	return nil
}

// settleLapsedTask settles the waiting task a lapsed ask was about; it reports whether nothing of it is left to do.
func settleLapsedTask(s *shift.Shift, tasks *task.Store, l asks.Lapse) bool {
	if l.Task == "" {
		return true
	}

	t, err := tasks.Get(l.Task)
	if err != nil {
		if _, statErr := os.Stat(filepath.Join(tasks.Dir, task.Normalize(l.Task)+".json")); errors.Is(statErr, os.ErrNotExist) {
			return true // the task is gone: nothing to settle
		}

		s.Log("zmina", "lapse-failed", l.Task, err.Error())

		return false
	}

	if t.State != task.Waiting || t.Answered.After(t.Updated) || t.Ignored.After(t.Updated) {
		return true
	}

	if l.Yes {
		t.Answered = s.Now()
	} else {
		t.Ignored = s.Now()
	}

	t.AnsweredBy = "zmina (lapsed)"
	if err := tasks.Put(t); err != nil {
		s.Log("zmina", "lapse-failed", l.Task, err.Error())

		return false
	}

	return true
}

// CheckedOff reports whether a decided item is kept off the owner's list (todo ls, its JSON, the page, what plugins and pushes
// read of it) because the crew's checker (checker: in the crew file) compared it with its source and found that it holds: it was
// the role's to take, and its reason is so. One the checker found wrong, or could not check, shows as any decided item, its
// verdict beside it; todo ls --all shows them all. A crew with no checker hides none.
func CheckedOff(c *crew.Crew, a asks.Ask) bool {
	return a.Kind == asks.Decided && a.Open() && a.Checked != nil && a.Checked.Verdict == asks.FactsHold && c.CheckerIs(a.Checked.By)
}

// DecidedExpired reports whether a decided item is past DecidedKeep and still open: the list no longer shows it.
func DecidedExpired(it asks.Ask, now time.Time) bool {
	return it.Kind == asks.Decided && it.Open() && now.Sub(it.Created) > DecidedKeep
}

// ExpireDecided closes the decided items still open past DecidedKeep, which the list stopped showing: they would stay
// open for good. zmina closes them itself (state ignored, no closer) and the log says which. The caller holds the state
// lock; an item that cannot be closed stays as it is, for the next time.
func ExpireDecided(s *shift.Shift) {
	store := askStore(s.Crew)
	all, _, _ := store.Scan()

	var expired []string

	for _, a := range all {
		if !DecidedExpired(a, s.Now()) {
			continue
		}

		if _, err := store.CloseBy(a.ID, asks.Ignored, "", "", s.Now()); err == nil {
			expired = append(expired, a.ID)
		}
	}

	if len(expired) > 0 {
		s.Log("", "decided-expired", "", strings.Join(expired, " "))
	}
}

// AnsweredBy is who an answer is recorded as coming from: the owner (his hand or the cockpit), a plugin he answered
// through, or the role that recorded what he said in chat; and, entered from a session of another crew, which one
// ("owner, entered by dispatcher of crew default").
func AnsweredBy(s *shift.Shift, from, via string) string {
	by := "role " + from

	switch {
	case via != "":
		by = "plugin " + via
	case from == "hand" || from == "ui":
		by = "owner"
	}

	if s != nil && s.Entered != "" {
		by += ", entered by " + s.Entered
	}

	return by
}

// AskerOf is the role that asked an ask, to be told what became of it, "" when none is: the asker is the owner, the
// dispatcher (its note says it), from (the one recording the answer), a role the crew file no longer has, one placed on
// another node or moving there.
func AskerOf(s *shift.Shift, ask asks.Ask, from string) string {
	asker := ask.Role
	if asker == "" {
		asker = ask.By
	}

	// An asker known by an old name (was:) is the role it stands for now: the one running, to be told.
	asker = s.Crew.Canonical(asker)

	base, _, _ := strings.Cut(asker, "#")
	if asker == "" || asker == "hand" || asker == "ui" || base == s.Crew.Dispatcher || asker == from {
		return ""
	}

	if _, err := s.Role(asker); err != nil || s.PlacedAway(asker) != "" || s.MovingLine(asker) != "" {
		return ""
	}

	return asker
}

// AskerAway is the role that asked an ask and the <node>/<crew> the crew file places it on, when that is another node: the answer
// is recorded where the ask lives, and is not carried from here (a line across goes from a role, as itself). "", "" when the asker
// is none AskerOf would tell for another reason, or is placed here.
func AskerAway(s *shift.Shift, ask asks.Ask, from string) (asker, where string) {
	asker = ask.Role
	if asker == "" {
		asker = ask.By
	}

	asker = s.Crew.Canonical(asker)

	base, _, _ := strings.Cut(asker, "#")
	if asker == "" || asker == "hand" || asker == "ui" || base == s.Crew.Dispatcher || asker == from {
		return "", ""
	}

	r, err := s.Role(asker)
	if err != nil || s.PlacedAway(asker) == "" || s.MovingLine(asker) != "" {
		return "", ""
	}

	if where = s.Crew.RoleTell(r); where == "" {
		return "", ""
	}

	return asker, where
}

// AskerUp reports whether the role that asked is up, as send sees it: a line for one that is not would wait for a start
// nobody makes, so the dispatcher sends it instead.
func AskerUp(s *shift.Shift, asker string) bool {
	pane, err := s.Tmux.Probe(asker)

	return err == nil && pane.State == tmux.Up
}

// QueueAsker queues line for the role that asked ask, about the ask's task, waiting for its ack; it reports whether it is
// queued (a full queue is logged).
func QueueAsker(s *shift.Shift, asker string, ask asks.Ask, line string) bool {
	if _, err := s.QueueTrackedFrom(asker, line, shift.Facts{From: "zmina", Task: ask.Task}); err != nil {
		s.Log(asker, "not-told", ask.Task, ask.ID+": not queued for the role that asked: "+err.Error())

		return false
	}

	return true
}

// MarkTaskAnswered marks the waiting task an answered ask or task is about as answered: its turn is the dispatcher's now, and it
// leaves the todo until it changes. A failure is partial: the ask is closed and the dispatcher's note queued, which are kept.
func MarkTaskAnswered(s *shift.Shift, id, from, via string) error {
	tid := TaskOf(s, id)
	if tid == "" {
		return nil
	}

	store := taskStore(s.Crew)
	if t, err := store.Get(tid); err == nil && t.State == task.Waiting {
		t.Answered, t.AnsweredBy = s.Now(), AnsweredBy(s, from, via)
		if err := store.Put(t); err != nil {
			return shift.Partial(err)
		}
	}

	return nil
}

// TaskOf is the task an ask or a task id is about, for the log.
func TaskOf(s *shift.Shift, id string) string {
	if strings.HasPrefix(id, "T-") {
		return id
	}

	if ask, err := askStore(s.Crew).Get(id); err == nil {
		return ask.Task
	}

	return ""
}
