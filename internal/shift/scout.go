package shift

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/watch"
)

// ScoutMemoryMax bounds what a task carries of a scout's memory file: a memory is a short page, and a packet is read whole.
const ScoutMemoryMax = 16 << 10

// ScoutState is what zmina keeps of a scout beside its memory file (crew.Layout.ScoutState), out of state.json: when it was last
// resumed (the closes before that no longer count) and the last task of the pause it said, so a pause is said once.
type ScoutState struct {
	ResumedAt time.Time `json:"resumed_at,omitzero"`
	Told      string    `json:"told,omitempty"`
}

// ScoutView is how a scout stands, for watch ls.
type ScoutView struct {
	// Seat is the role the task: block names, empty when the routes pick.
	Seat   string `json:"seat,omitempty"`
	Memory string `json:"memory"`
	// Open is the scout's task that is active: no other is made while it is.
	Open string `json:"open,omitempty"`
	// Paused is set when its last PauseAfter tasks were closed with nothing; Empty are those tasks, newest first.
	Paused     bool     `json:"paused,omitempty"`
	Empty      []string `json:"empty,omitempty"`
	PauseAfter int      `json:"pause_after"`
}

// errScoutWaits is the refusal of a scout's news while it may make no task: retried on its next run.
var errScoutWaits = errors.New("the scout makes no task now")

// scoutTasks are the tasks the scout made, in the order of the ledger.
func scoutTasks(name string, all []task.Task) []task.Task {
	var out []task.Task

	for _, t := range all {
		if t.Scout != nil && t.Scout.Watch == name {
			out = append(out, t)
		}
	}

	return out
}

// scoutOpen is the scout's task that is still active, if any.
func scoutOpen(mine []task.Task) (task.Task, bool) {
	for _, t := range mine {
		if t.State.Active() {
			return t, true
		}
	}

	return task.Task{}, false
}

// scoutEmpty are the scout's tasks closed with nothing in a row, newest first, counted back from its newest close and only
// those closed after it was last resumed. A task someone dropped is one closed with nothing; one done ends the row; a parked one,
// or one zmina dropped itself as it was made (its worktree could not be made: it has no closure), is neither and is passed over.
func scoutEmpty(mine []task.Task, resumed time.Time) []string {
	closed := slices.DeleteFunc(slices.Clone(mine), func(t task.Task) bool { return t.State.Active() })
	slices.SortStableFunc(closed, func(a, b task.Task) int { return closedAt(b).Compare(closedAt(a)) })

	var empty []string

	for _, t := range closed {
		if !closedAt(t).After(resumed) {
			break
		}

		switch {
		case t.State == task.Dropped && t.Closed != nil:
			empty = append(empty, t.ID)
		case t.State == task.Done:
			return empty
		}
	}

	return empty
}

// readScoutState reads what is kept of a scout; a file that is missing or does not read is a scout never resumed nor said paused.
func (s *Shift) readScoutState(name string) ScoutState {
	var st ScoutState

	f, err := os.Open(s.Crew.Layout().ScoutState(name))
	if err != nil {
		return st
	}
	defer func() { _ = f.Close() }()

	raw, err := io.ReadAll(io.LimitReader(f, 1<<12))
	if err == nil {
		_ = json.Unmarshal(raw, &st)
	}

	return st
}

func (s *Shift) writeScoutState(name string, st ScoutState) error {
	path := s.Crew.Layout().ScoutState(name)
	if err := fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}

	return fsx.WriteFile(path, append(raw, '\n'), 0o600)
}

// scoutHolds says why a scout makes no task now, empty when it may: a task of its own is still active, or it is paused. A pause
// is said to the dispatcher once (the first time it is found), and logged.
func (s *Shift) scoutHolds(w *crew.Watch) string {
	mine := scoutTasks(w.Name, s.allTasks())
	if t, ok := scoutOpen(mine); ok {
		return t.ID + " of this scout is still " + string(t.State)
	}

	n := w.Task.PauseAfterN()
	if n == 0 {
		return ""
	}

	st := s.readScoutState(w.Name)

	empty := scoutEmpty(mine, st.ResumedAt)
	if len(empty) < n {
		return ""
	}

	// The pause is marked said only once its note is queued: one refused (the dispatcher's queue is full) is tried again the
	// next time the scout is looked at.
	if st.Told != empty[0] {
		why := PauseWhy(w.Name, empty[:n])

		if _, err := s.Note(w.Name, why, false); err != nil {
			s.log("watch:"+w.Name, "watch-failed", empty[0], "pause note: "+err.Error())

			return "paused"
		}

		st.Told = empty[0]
		if err := s.writeScoutState(w.Name, st); err != nil {
			s.log("watch:"+w.Name, "watch-failed", "", "scout state: "+err.Error())
		}

		s.log("watch:"+w.Name, "watch-paused", empty[0], why)
	}

	return "paused"
}

// PauseWhy is the line a pause is said with.
func PauseWhy(name string, empty []string) string {
	last := fmt.Sprintf("its last %d tasks were", len(empty))
	if len(empty) == 1 {
		last = "its last task was"
	}

	return fmt.Sprintf("paused: %s closed with nothing (%s); zmina watch resume %s runs it again", last, strings.Join(empty, ", "), name)
}

// ResumeScout runs a paused scout again: the closes before now no longer count.
func (s *Shift) ResumeScout(name string) (string, error) {
	w, err := s.Crew.Watch(name)
	if err != nil {
		return "", err
	}

	if w.Task == nil {
		return "", fmt.Errorf("watch %s is no scout (it has no task:)", name)
	}

	// Its pause is judged where it runs: what this node would write is read by no run.
	if !s.Crew.WatchHere(w) {
		return "", s.watchAway(w)
	}

	st := s.readScoutState(name)
	was := scoutEmpty(scoutTasks(name, s.allTasks()), st.ResumedAt)
	st.ResumedAt, st.Told = s.Now(), ""

	if err := s.writeScoutState(name, st); err != nil {
		return "", err
	}

	s.log("watch:"+name, "watch-resumed", "", fmt.Sprintf("%d empty closes in a row set aside", len(was)))

	if n := w.Task.PauseAfterN(); n > 0 && len(was) >= n {
		return name + ": resumed; its next run may make a task", nil
	}

	return name + ": was not paused; the closes so far no longer count", nil
}

// scoutView is how the scout stands, nil for a watch that is none.
func (s *Shift) scoutView(w *crew.Watch, all []task.Task) *ScoutView {
	if w.Task == nil {
		return nil
	}

	v := &ScoutView{Seat: w.Task.Role, Memory: w.Task.MemoryPath(), PauseAfter: w.Task.PauseAfterN()}
	mine := scoutTasks(w.Name, all)

	if t, ok := scoutOpen(mine); ok {
		v.Open = t.ID
	}

	v.Empty = scoutEmpty(mine, s.readScoutState(w.Name).ResumedAt)
	v.Paused = v.PauseAfter > 0 && len(v.Empty) >= v.PauseAfter

	return v
}

// ReadScoutMemory is what a task carries of the scout's memory file: its text, the head of it past ScoutMemoryMax (cut). A file
// not there yet is an empty memory.
func ReadScoutMemory(path string) (text string, cut bool, err error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}

	if err != nil {
		return "", false, err
	}
	defer func() { _ = f.Close() }()

	raw, err := io.ReadAll(io.LimitReader(f, ScoutMemoryMax+1))
	if err != nil {
		return "", false, err
	}

	if len(raw) > ScoutMemoryMax {
		return strings.ToValidUTF8(string(raw[:ScoutMemoryMax]), ""), true, nil
	}

	return string(raw), false, nil
}

// scoutQueue makes the task of a scout's news in place of the dispatcher's note: through ScoutTask, which the command layer
// sets. It returns the task's id. A scout that may make no task now refuses (the news is retried on its next run); one whose
// task could not be made notes the dispatcher instead, saying why, so the news reaches someone.
func (s *Shift) scoutQueue(w *crew.Watch, e watch.Event, made *string) (string, error) {
	if why := s.scoutHolds(w); why != "" {
		return "", fmt.Errorf("%w: %s", errScoutWaits, why)
	}

	if s.ScoutTask == nil {
		return s.scoutFallback(w, e, errors.New("this command makes no tasks"))
	}

	// A task that is on the ledger and active holds the news, whatever went wrong after it was made (a hand-out that failed is the
	// beat's to try again). One that is not (a worktree that could not be made leaves it dropped) holds nobody to it: the dispatcher
	// hears it, and the error names the task.
	t, err := s.ScoutTask(s, w, e)
	if err != nil && (t.ID == "" || !t.State.Active()) {
		return s.scoutFallback(w, e, err)
	}

	if err != nil {
		s.log("watch:"+w.Name, "scout-failed", t.ID, "key="+e.Key+" made, then: "+err.Error())
	}

	*made = t.ID
	s.log("watch:"+w.Name, "scout-task", t.ID, "key="+e.Key+" "+t.Role+" "+e.Text)

	return t.ID, nil
}

// scoutFallback notes the dispatcher of news its scout could not make a task of.
func (s *Shift) scoutFallback(w *crew.Watch, e watch.Event, why error) (string, error) {
	s.log("watch:"+w.Name, "scout-failed", "", "key="+e.Key+" "+why.Error())

	note, _, err := s.note(w.Name, e.Text+" (scout: no task made: "+watch.OneLine(why.Error())+")", false, false)

	return note, err
}

// ScoutRule is what the packet of a task a scout made says on top: the memory it carries, writing it back, and how to close a
// task that found nothing, which counts toward the scout's pause.
const ScoutRule = "This task was made by scout %s (a watch of the crew file): its gate found the news in the asked text. " +
	"task.scout.text is the scout's memory as it was when the task was made%s; read it before you start. Before you close the " +
	"task, rewrite %s with what the next run should know: what you checked, what you ruled out, what to look at first next " +
	"time; keep it short. Found nothing worth doing: close it with zmina --crew %s task drop %s --note \"<why>\"%s.\n"

// scoutRule is ScoutRule for a task a scout made, nothing for any other.
func (s *Shift) scoutRule(t task.Task) string {
	if t.Scout == nil {
		return ""
	}

	cut, empty := "", ""
	if t.Scout.Cut {
		cut = fmt.Sprintf(" (its first %d bytes: the file is longer)", ScoutMemoryMax)
	} else if t.Scout.Text == "" {
		cut = " (empty: this is its first task, or nothing was written yet)"
	}

	if w, err := s.Crew.Watch(t.Scout.Watch); err == nil && w.Task != nil && w.Task.PauseAfterN() > 0 {
		empty = fmt.Sprintf("; %d such closes in a row pause the scout", w.Task.PauseAfterN())
	}

	return fmt.Sprintf(ScoutRule, t.Scout.Watch, cut, shellWord(t.Scout.Memory), shellWord(s.Crew.Path), t.ID, empty)
}

// SourceRule is what the packet of a task a source brought says on top: that what it ends with goes out of the crew.
const SourceRule = "This task came from outside the crew, through the source %s, and goes back there: its state, its result (every " +
	"section), the note it is closed with, its url and refs are sent to it once it is done, and people outside the crew read them. " +
	"Write nothing there that they may not know: no secret, no other task or client of the crew, no path of this machine.\n"

// sourceRule is SourceRule for a task a source brought, nothing for any other.
func sourceRule(t task.Task) string {
	if t.Source == nil {
		return ""
	}

	return fmt.Sprintf(SourceRule, t.Source.Plugin)
}
