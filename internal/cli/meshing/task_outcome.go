package meshing

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewline"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/remotereq"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/taskproof"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
)

// What became of a task another node of the crew asked for goes back to the role that asked, as a typed outcome
// (mesh.KindTaskOutcome) on two tracks, each with revisions of its own: the task's result (result-ready, a revision each time
// the result changes) and its closure (done, parked, dropped; a task reopened and closed again is the closure's next
// revision). The node of the task (beta) fixes each revision in the request's record (remotereq) before it queues it, under an
// envelope id fixed by the request, the track and the revision, so a beat cut short queues the same one again. The node that
// asked (alpha) checks it against the request it sent (the crew it went to, the roles, the task made), keeps the newest revision
// of each track on the request's record and tells the role that asked once, in the same save as the line: a revision not newer
// than the one kept (a replay, or one overtaken on the way) changes nothing. The outcome never closes or changes a task on
// alpha. A role that asked and is gone from the crew, or placed on another node now, is not told: the record says why.

// outcomeTracks are the tracks of a task's outcome, in the order they are reported.
var outcomeTracks = []string{mesh.OutcomeResult, mesh.OutcomeClosure}

// taskGetter reads a task by id: the ledger's store, or the shift's view of it under the lock.
type taskGetter interface {
	Get(id string) (task.Task, error)
}

// requestTask is the task an answered request made, when it is still in the ledger and still the request's.
func requestTask(tasks taskGetter, r remotereq.Record) (task.Task, bool) {
	if r.Step != remotereq.Answered || r.Task == "" || r.Reason != "" {
		return task.Task{}, false
	}

	t, err := tasks.Get(r.Task)
	if err != nil || t.RemoteRequest == nil || t.RemoteRequest.ID != r.ID || t.RemoteRequest.From != r.From {
		return task.Task{}, false
	}

	return t, true
}

// outcomeNow is what t says now on track: its event and what it reports (of: the result's revision, or the closure's state
// and time); of is "" when it says nothing (no result yet; still active).
func outcomeNow(t task.Task, track string) (event, of string) {
	if track == mesh.OutcomeResult {
		if t.Result == nil || t.Result.Revision == "" {
			return "", ""
		}

		return "result-ready", t.Result.Revision
	}

	if t.State.Active() {
		return "", ""
	}

	at := t.Updated
	if t.Closed != nil && !t.Closed.At.IsZero() {
		at = t.Closed.At
	}

	return string(t.State), string(t.State) + "@" + at.UTC().Format(time.RFC3339Nano)
}

// outcomeDue reports whether r has an outcome to queue for t: one written and not queued, or a track that says something
// other than the last told.
func outcomeDue(r remotereq.Record, t task.Task) bool {
	for _, track := range outcomeTracks {
		last := r.Track(track)
		if last != nil && !last.Queued {
			return true
		}

		if _, of := outcomeNow(t, track); of != "" && (last == nil || last.Of != of) {
			return true
		}
	}

	return false
}

// resultSummary is the summary of t's result, else its first section that says something; "" when it has none or it does not
// read.
func resultSummary(stateDir string, t task.Task) string {
	if t.Result == nil {
		return ""
	}

	d, err := record.Load(stateDir, "result", taskproof.RecordTask(t, "result", t.Result.Revision), t.Result.Revision)
	if err != nil {
		return ""
	}

	if v := strings.TrimSpace(d.Values["summary"]); v != "" {
		return v
	}

	for _, sec := range d.Shape.Sections {
		if v := strings.TrimSpace(d.Values[sec.Name]); v != "" {
			return v
		}
	}

	return ""
}

// outcomeGist is the gist of event for t: for a closure the note it was closed with, else its result's summary, else its
// headline; for a result its summary.
func outcomeGist(stateDir string, t task.Task, event string) string {
	if event != "result-ready" && t.Closed != nil && strings.TrimSpace(t.Closed.Note) != "" {
		return mesh.ShortGist(t.Closed.Note)
	}

	if g := resultSummary(stateDir, t); g != "" || event == "result-ready" {
		return mesh.ShortGist(g)
	}

	return mesh.ShortGist(t.Headline())
}

// outcomeAnswer is the answer the closure of a request that waits on it carries (task new --wait, mesh.TaskRequest.Wait): the
// result of the task, or the note it was closed with, cut to what the outcome's body holds with where the rest is said. out is the
// outcome as it goes but for its answer, so that its own gist counts. "" for the result track and for a request that does not
// wait: they carry the gist alone.
func outcomeAnswer(s *shift.Shift, r remotereq.Record, t task.Task, track string, out mesh.TaskOutcome) string {
	var p mesh.TaskRequest
	if track != mesh.OutcomeClosure || json.Unmarshal(r.Payload, &p) != nil || !p.Wait {
		return ""
	}

	full, _ := taskproof.TaskAnswer(s.Crew.StateDir(), t)

	here := txt.IfEmpty(s.Crew.Here, s.Node)

	return clipAnswer(mesh.PlainText(full), out, func(left int) string {
		return fmt.Sprintf("\n[cut: %d more bytes; the whole one: zmina task show %s/%s --full]", left, here, t.ID)
	})
}

// clipAnswer is full as the outcome out carries it: whole when it fits mesh.AnswerMax and the body with out's own gist, else its
// head, cut between characters, with the line cut says after it (how much is left out and where the whole is). Whatever the
// gist, the closure goes: when not even that line fits there is no answer, and the gist says what the task was closed with.
func clipAnswer(full string, out mesh.TaskOutcome, cut func(left int) string) string {
	fits := func(answer string) bool {
		out.Answer = answer

		return len(answer) <= mesh.AnswerMax && mesh.AnswerFits(out)
	}

	if fits(full) {
		return full
	}

	for n := mesh.AnswerMax - 300; n > 0; n = n * 9 / 10 {
		head := full[:min(n, len(full))]
		for !utf8.ValidString(head) && head != "" {
			head = head[:len(head)-1]
		}

		if answer := head + cut(len(full)-len(head)); fits(answer) {
			return answer
		}
	}

	if answer := cut(len(full)); fits(answer) {
		return answer
	}

	return ""
}

// reportOutcomes queues what became of each task requests from other nodes made, under the state lock: on each track, a
// revision written and not queued yet is queued again; a track that says something new is written as the next revision, then
// queued. One request's failure is a line of its own, the others go on.
func (a *area) reportOutcomes(s *shift.Shift, store *remotereq.Store) []string {
	records, _, err := store.Scan()
	if err != nil {
		return []string{"task outcomes: " + err.Error()}
	}

	var (
		lines []string
		me    *mesh.Node
	)

	for _, r := range records {
		t, ok := requestTask(s.Tasks, r)
		if !ok || !outcomeDue(r, t) {
			continue
		}

		if me == nil {
			if me, err = localnode.Open(); err != nil {
				return append(lines, "task outcomes: "+err.Error())
			}
		}

		if err := reportOutcome(s, store, me, r, t); err != nil && !errors.Is(err, remotereq.ErrStale) {
			lines = append(lines, fmt.Sprintf("task outcome of %s for %s: %v", r.Task, r.From.String(), err))
		}
	}

	return lines
}

// reportOutcome queues r's outcomes for its task t, track by track: what the record holds unqueued first, as it was written;
// then, when the task says something new on the track, the next revision, written before it is queued.
func reportOutcome(s *shift.Shift, store *remotereq.Store, me *mesh.Node, r remotereq.Record, t task.Task) error {
	origin := mesh.Address{Node: r.From.Node, Crew: r.From.Crew}

	for _, track := range outcomeTracks {
		now := s.Now().UTC()

		if last := r.Track(track); last == nil || last.Queued {
			event, of := outcomeNow(t, track)
			if of == "" || (last != nil && last.Of == of) {
				continue
			}

			rev := 1
			if last != nil {
				rev = last.Revision + 1
			}

			gist := outcomeGist(s.Crew.StateDir(), t, event)
			answer := outcomeAnswer(s, r, t, track, mesh.TaskOutcome{TaskID: r.Task, Event: event, Revision: rev, Gist: gist})

			var err error
			if r, err = store.Report(r, track, remotereq.Outcome{Event: event, Revision: rev, Of: of, Gist: gist, Answer: answer, At: now},
				now); err != nil {
				return err
			}
		}

		o := *r.Track(track)

		if _, err := me.QueueOutcome(r.From.Crew, origin, r.ID, r.To, r.From.Role, mesh.TaskOutcome{TaskID: r.Task, Event: o.Event,
			Revision: o.Revision, Gist: o.Gist, Answer: o.Answer}, now); err != nil {
			return err
		}

		var err error
		if r, err = store.Queued(r, track, now); err != nil {
			return err
		}

		s.Log(t.Role, "task-across-outcome", t.ID, fmt.Sprintf("%s to %s@%s: %s, revision %d", r.ID, r.From.Role, r.From.Node,
			o.Event, o.Revision))
	}

	return nil
}

// heldRequest reports a request record kept past remotereq.Keep: its task is still in the ledger, whatever its state, since a
// closed task may be reopened and closed again, and that outcome goes back from this record.
func heldRequest(c *crew.Crew) func(remotereq.Record) bool {
	tasks := cli.TaskStore(c)

	return func(r remotereq.Record) bool {
		_, ok := requestTask(tasks, r)

		return ok
	}
}

// outcomesDue reports whether any task a request made has an outcome to queue, as the files were last saved: the look the
// beat takes before the lock.
func outcomesDue(c *crew.Crew, records []remotereq.Record) bool {
	tasks := cli.TaskStore(c)

	for _, r := range records {
		if t, ok := requestTask(tasks, r); ok && outcomeDue(r, t) {
			return true
		}
	}

	return false
}

// takeTaskOutcome records what became of a task a role of crew key asked of a role on another node, and tells that role. One
// for a request never sent from here is taken and dropped, said in the log; one that does not match its request, as out/ or
// kept/ holds it, is refused, with why.
func (a *area) takeTaskOutcome(key string, from mesh.Address, b mesh.CrewBody, sent time.Time) error {
	if from.Crew != key {
		return refusedf("an outcome from crew %s to crew %s: a task is asked only of a role of the same crew", from.Crew, key)
	}

	c, err := localnode.LocalCrew(key)
	if err != nil {
		return refusedf("no crew %s here", key)
	}

	var p mesh.TaskOutcome
	if err := json.Unmarshal(b.Payload, &p); err != nil {
		return refusedf("task-outcome payload: %v", err)
	}

	return a.Aimed(c.Path).WithState(func(s *shift.Shift) error {
		store := crewline.CrewLineStore(s.Crew)

		t, newer, err := store.ApplyOutcome(from.String(), b, p, sent, s.Now())

		switch {
		case errors.Is(err, message.ErrUnknownCrewLine):
			s.Log(b.ToRole, "task-outcome-unknown", "", fmt.Sprintf("%s %s %s, revision %d, for request %s: no record of it here",
				from.Node, p.TaskID, p.Event, p.Revision, b.Correlation))

			return nil
		case errors.Is(err, message.ErrBadCrewOutcome):
			return refusedf("%v", err)
		case err != nil:
			return err
		case !newer:
			return nil
		}

		s.Log(t.FromRole, "task-across-outcome", "", fmt.Sprintf("%s: %s %s %s, revision %d", t.RequestID, from.Node, p.TaskID,
			p.Event, p.Revision))

		// Told to the role that asked now when it can take it; else the next reconcile tells it.
		tellOutcomes(s, store)

		return nil
	})
}

// outcomePrefix opens the state marker of an outcome its role was told of: "crew/outcome/<request id>/<track>/<revision>".
// Kept in the same save as the line that tells it, so it is told once.
const outcomePrefix = shift.CrewPrefix + "outcome/"

// tellOutcomes tells each role here that asked a task of another node the newest outcome of each track it was not told yet.
// A role gone from the crew, or placed on another node now, is not told: the record says why, and the log. One whose queue is
// full is tried again by the next reconcile.
func tellOutcomes(s *shift.Shift, store message.CrewLineStore) {
	all, err := store.AllOut()
	if err != nil {
		return
	}

	now := s.Now()

	for _, t := range all {
		if !t.IsTask() {
			continue
		}

		for _, track := range outcomeTracks {
			o := t.Outcome(track)
			if o == nil || o.Undelivered != "" || now.Sub(o.Seen) > message.CrewLineKeep {
				continue
			}

			marker := fmt.Sprintf("%s%s/%s/%d", outcomePrefix, t.RequestID, track, o.Revision)
			if _, told := s.State.MessageStages[marker]; told {
				continue
			}

			node := mustAddr(t.To).Node
			fr, rerr := s.Role(t.FromRole)

			switch {
			case rerr != nil:
				o.Undelivered = t.FromRole + " is no role of this crew now"
			case !s.Crew.PlacedHere(fr):
				o.Undelivered = fmt.Sprintf("%s is placed on %s now", t.FromRole, s.Crew.WhereIs(fr))
			default:
				if _, err := s.QueueTrackedFrom(t.FromRole, outcomeText(node, *o), shift.Facts{From: t.ToRole + "@" + node}); err != nil {
					continue
				}
			}

			if o.Undelivered != "" {
				t.SetOutcome(track, *o)

				if err := store.SaveOut(t); err != nil {
					continue
				}

				s.Log(t.FromRole, "task-outcome-undelivered", "", fmt.Sprintf("%s: %s %s %s, revision %d: %s", t.RequestID, node,
					o.TaskID, o.Event, o.Revision, o.Undelivered))
			}

			s.MessageStage(marker, "told")
		}
	}
}

// outcomeWords say a task event as its line and message ls say it.
var outcomeWords = map[string]string{"result-ready": "result ready", "done": "done", "parked": "parked", "dropped": "dropped"}

// outcomeText is the line the role that asked is told: the node, the task there, what became of it and its gist
// ("beta T-1 done: the table is in the sheet").
func outcomeText(node string, o message.OutcomeSeen) string {
	head := fmt.Sprintf("%s %s %s", node, o.TaskID, outcomeWords[o.Event])

	gist := strings.Join(strings.Fields(tmux.Printable(o.Gist)), " ")
	if gist == "" {
		return head
	}

	return head + ": " + gist
}
