// Package task is the shift's work ledger: one JSON file per task under tasks/ next to the crew file, so who holds
// what survives a compaction or a restart of the dispatcher. The files are plain on purpose — other tools read them.
package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/record"
)

// State is where a task is.
type State string

const (
	// Open tasks are handed to their role and in work.
	Open State = "open"
	// Waiting tasks wait for the owner's answer; the role stays up.
	Waiting State = "waiting"
	// Done tasks are finished.
	Done State = "done"
	// Dropped tasks were given up.
	Dropped State = "dropped"
	// Parked tasks were moved to the later list when their role was released; Task.Later names the item.
	Parked State = "parked"
)

// States lists every state, in order.
var States = []State{Open, Waiting, Done, Dropped, Parked}

// Known reports whether the state is one zmina knows.
func (s State) Known() bool { return slices.Contains(States, s) || s.legacyWaiting() }

// legacyWaiting reports the first name Waiting had, waiting-<owner>: it is still read and accepted as Waiting.
func (s State) legacyWaiting() bool {
	return strings.HasPrefix(string(s), string(Waiting)+"-") && len(s) > 8
}

// Active reports whether the task still holds its role: open, waiting for the owner, or a state this zmina does not
// know — an unknown state is taken as active, so a scheduled run never starts over work it cannot read.
func (s State) Active() bool { return s != Done && s != Dropped && s != Parked }

func (s State) normalize() State {
	if s.legacyWaiting() {
		return Waiting
	}

	return s
}

// ParseState checks a state name.
func ParseState(s string) (State, error) {
	if State(s).legacyWaiting() {
		return Waiting, nil
	}

	if State(s) == Parked {
		return "", errors.New("a task is parked with zmina task park, which also puts it on the later list")
	}

	for _, st := range States {
		if string(st) == s {
			return st, nil
		}
	}

	return "", fmt.Errorf("state %q: one of open, waiting, done, dropped", s)
}

// Task is one piece of work handed to a role.
type Task struct {
	// TakenFrom is the durable claim on a parked execution's later item.
	TakenFrom string `json:"taken_from,omitempty"`
	// Execution preserves an enrolled task's original stream across later take.
	Execution string `json:"execution,omitempty"`
	// CheckpointTaskUpdated binds explicit checkpoint validation to this task snapshot.
	CheckpointTaskUpdated time.Time      `json:"checkpoint_task_updated,omitempty"`
	HandoffIncomplete     bool           `json:"handoff_incomplete,omitempty"`
	Delivery              *Delivery      `json:"delivery,omitempty"`
	Conversations         []Conversation `json:"conversations,omitempty"`
	Result                *record.Ref    `json:"result,omitempty"`
	Checkpoint            *record.Ref    `json:"checkpoint,omitempty"`
	ID                    string         `json:"id"`
	Role                  string         `json:"role"`
	// Asked is what was asked, in the owner's words where they gave them.
	Asked string `json:"asked"`
	State State  `json:"state"`
	// Repo is the repository the work is in, when there is one.
	Repo string `json:"repo,omitempty"`
	// Worktree, Branch and Base are set when the task works in its own git worktree.
	Worktree string `json:"worktree,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Base     string `json:"base,omitempty"`
	// Fork is the commit the worktree was made at, kept so that a branch merged into its base can be told from one
	// nothing was committed on; empty for a task made before it was kept.
	Fork string `json:"fork,omitempty"`
	Note string `json:"note,omitempty"`
	// Brief is the task's working brief, recorded when a checkpoint is saved while the file is there (crew.Layout.Brief): the
	// file a fresh session reads with the checkpoint instead of the big documents. Empty: none yet.
	Brief string `json:"brief,omitempty"`
	// On is who a waiting task waits on when it is not the owner: a role of the crew or a person; it is off the
	// owner's todo then.
	On string `json:"on,omitempty"`
	// Title is the work in one short plain sentence, in the owner's language; Project the project or product it is
	// for (default: the repo's directory name); URL the live thing to look at.
	Title   string `json:"title,omitempty"`
	Project string `json:"project,omitempty"`
	URL     string `json:"url,omitempty"`
	// Refs are the keys of the things the work is about (an MR, an issue, a question, a chat thread), so that what comes
	// later of one finds the task that holds it (Holder, zmina task for). See CleanRefs. An older zmina drops them from a
	// file it rewrites.
	Refs []string `json:"refs,omitempty"`
	By   string   `json:"by,omitempty"`
	// Schedule is the key of the schedule a task of By "schedule" is a run of: its role and the schedule as the run read it
	// (shift.ScheduleKey). The next run of the same key supersedes a run still open. Empty on other tasks, and on a run
	// recorded before it was kept.
	Schedule string `json:"schedule,omitempty"`
	// ScheduleRun identifies this run across a retry of the beat that created it.
	ScheduleRun string    `json:"schedule_run,omitempty"`
	Created     time.Time `json:"created"`
	Updated     time.Time `json:"updated"`
	// Answered is when the owner last answered the task from the todo (zmina todo, the ui page); a waiting task
	// answered since its last change waits on the dispatcher, not on the owner.
	Answered time.Time `json:"answered,omitzero"`
	// Ignored is when the owner set the waiting task aside on the todo; it stays off the todo until the task
	// changes, and the task itself is left as it is.
	Ignored time.Time `json:"ignored,omitzero"`
	// AnsweredBy is who made the newer of those two marks: owner, plugin <name>, role <name>; empty on a task marked
	// before this was kept.
	AnsweredBy string `json:"answered_by,omitempty"`
	// Later is the later item a parked task became.
	Later string `json:"later,omitempty"`
	// Sweep is the parked items (L-<n>, oldest first) a sweep of the parked list handed this task for a verdict each
	// (zmina later sweep); a task that has some is a sweep, and closing it as done waits on zmina later swept.
	Sweep []string `json:"sweep,omitempty"`
	// Scout is set on a task a scout made (a watch with task:): which, its memory file and what that said when the task was made.
	Scout *Scout `json:"scout,omitempty"`
	// Source is set on a task made of an item a source brought (a plugin with source:): which plugin, and the item's id there. It is
	// the item's key: one that has a task is never filed again.
	Source *Source `json:"source,omitempty"`
	// Class is what the task is worth against its plan's pace (urgent, normal, background); empty: its default (ClassOf).
	Class Class `json:"class,omitempty"`
	// Paced is set while the task waits for its plan's pace: made while its class waited, it was not handed; it is waiting on
	// PacedOn, and goes once its class goes again. nil: it never waited so, or it went.
	Paced *Paced `json:"paced,omitempty"`
	// Budget is what the task may cost, in API-equivalent dollars, before the ticker tells the dispatcher; 0: none.
	Budget float64 `json:"budget,omitempty"`
	// Closed is who closed the task, when, and with what note; nil while it is active, or closed by a zmina that
	// did not keep it.
	Closed *Closure `json:"closed,omitempty"`
	// Route is what the crew file's routes said when the task was made, when the crew has routes (zmina route).
	Route *Route `json:"route,omitempty"`
	// Review is set on a task zmina made to review another (the crew file's auto_review): which, which round, and the verdict
	// its reviewer closed it with. A task that has it is closed as done only with a verdict.
	Review *Review `json:"review,omitempty"`
	// Verify is set on a task zmina made to verify the findings of a review that rejected (auto_review's verify): which
	// review, the findings, and the verdict on each its verifier closed it with. A task that has it is closed as done only
	// with a verdict on every finding.
	Verify *Verify `json:"verify,omitempty"`
	// Criteria is what must be true for the task to count as finished, one statement each; the handoff packet
	// carries them and the worker's result says for each whether it holds. Empty: the worker decides.
	Criteria []string `json:"criteria,omitempty"`
	// CriteriaBy is who set the criteria as they stand (a role, "hand" for the owner, "scout <watch>" for a scout's from the
	// crew file); empty on criteria set before it was kept. task show and zmina doctor tell the task's own role from a judge.
	CriteriaBy string `json:"criteria_by,omitempty"`
	// Check is the command closing the task as done runs, set by the owner or the dispatcher; nil: the crew file's
	// done_check, when it has one and the task has a worktree. See donecheck.
	Check *donecheck.Spec `json:"check,omitempty"`
	// CheckBy is who set the task's own check (Check), as CriteriaBy; empty on a check set before it was kept.
	CheckBy string `json:"check_by,omitempty"`
	// CheckEnv is the last run of the check that could not run for the environment it met (exit 126 or 127, a shell that
	// did not start, the check's env_fault_rc): the work was not judged and the task stays open. It is kept so that the
	// dispatcher is told once for each cause; closing the task or changing its check takes it away.
	CheckEnv *donecheck.Result `json:"check_env,omitempty"`
	// CheckEnvTold are the causes (donecheck.Result.Fault) of the faults the dispatcher was told of for this task, the last
	// CheckEnvToldMax of them, newest last: a cause is told once, wherever it comes back, and the task keeps no more than
	// that. It is set only after the note was queued and the state saved.
	CheckEnvTold []string `json:"check_env_told,omitempty"`
	// Late is the reports that sessions made on the task after it was handed to another, newest last: what was kept
	// of each and what was refused. They change nothing else of the task, and its handoff packet does not carry them.
	Late []Late `json:"late,omitempty"`
	// Origin is where the task came from when it was moved with its role from another node (zmina move): <node>/T-<n>, the
	// task there. A task made here has none. It is more than provenance: a take that was cut short finds the tasks it made by it
	// (with the role, the move's id in the note and an active state) to take them away again, so an older zmina that rewrites the
	// file and drops it leaves such a task where it is (zmina task drop closes it).
	Origin string `json:"origin,omitempty"`
	// RemoteRequest is set on a task another node of the crew asked for (zmina task new to a role placed here): the request, who
	// asked, and the sum of what was asked. It is apart from Origin, which only a move sets. A task that has it is not moved
	// (zmina move refuses it), and an older zmina that rewrites the file drops it: every node of a placed crew runs a build that
	// keeps it before any task crosses.
	RemoteRequest *RemoteRequest `json:"remote_request,omitempty"`
	// AfterMerge is the check the ticker runs a while after the task's branch is merged (zmina task after-merge); nil: none.
	AfterMerge *AfterMerge `json:"after_merge,omitempty"`
	// AfterMergeOf is the task whose check after merge failed and made this one.
	AfterMergeOf string `json:"after_merge_of,omitempty"`
	// Loop is what the crew's merge loop did with the task (see Loop); nil: it never took it.
	Loop *Loop `json:"loop,omitempty"`
	// StateAt is when the task's state last changed (ledger.Set); zero on a task whose state has not changed since it was kept.
	// A close its filer asked for from another node and wrote before then is late, and refused (FarClose).
	StateAt time.Time `json:"state_at,omitzero"`
	// FarCloses are the closes, drops and reopens the task's filer asked for from another node (zmina task done <node>/T-n), the
	// last FarClosesMax of them, oldest first: each is taken once, by its request, and a copy of one taken comes to what it came
	// to the first time. A close as done that waits on the task's check is kept here until the ticker has run it.
	FarCloses []FarClose `json:"far_closes,omitempty"`
	// Works are the works (outcomes the owner receives, see internal/work) this task is a step of: W-<n> of this crew, or
	// <crew>/W-<n> and <node>/<crew>/W-<n> of another. Empty: a task of no work. An older zmina drops it from a file it rewrites.
	Works []string `json:"works,omitempty"`
	// Landed is the task's work put into an integration branch (a batch of work that reaches main as one); nil: never landed so.
	// It is what tells zmina which tasks a batch is made of; the role's words (a note, a commit message) never do.
	Landed *Landed `json:"landed,omitempty"`
	// Landing is a landing under way: written before the branch moves and cleared once Landed records it. One left behind (the
	// record failed after the move) is finished by the next zmina task land from the same HEAD while the branch is at its Commit.
	// While the branch holds its Commit it holds a batch whose base..head holds it, and no land writes over it; one whose branch
	// does not hold it never moved, and the task's next land writes over it.
	Landing *Landed `json:"landing,omitempty"`
	// Reached is where the task's work reached its main line (the base it goes onto, past a base that is another task's
	// branch), written when zmina saw it there; nil: not seen yet. It says where the work it saw went: a reopen clears it, and
	// the check after merge counts it only while the branch's head is its head or one before it, else looks again and writes the
	// new landing over it. The check after merge reads it rather than ancestry, which a rebase or a branch stacked on another
	// loses. An older zmina drops it from a task file it rewrites.
	Reached *Reached `json:"reached,omitempty"`
}

// How zmina knew the work reached its line (Reached.How).
const (
	// ReachedMerge: the task's head is in the line (a merge or a fast-forward).
	ReachedMerge = "merge"
	// ReachedPatch: every commit of the task's own (not a merge) has a commit of equal patch in the line (git cherry): a
	// rebase, a cherry-pick, a branch stacked on another task's.
	ReachedPatch = "patch"
	// ReachedBatch: the task landed in an integration branch (Landed), and the batch its accept record names was taken into
	// the line.
	ReachedBatch = "batch"
	// ReachedHand: the lander said so (zmina task reached), for a landing git cannot show (a squash).
	ReachedHand = "hand"
)

// Reached is where a task's work reached its main line: the line (Into), the line's commit zmina read when it saw the work there
// (Commit, which holds it), the task's head that reached it (Head), how zmina knew (How), with a batch landing the integration
// branch (Batch) and the accept item that took it (Ask), who recorded it and when.
type Reached struct {
	Into   string    `json:"into"`
	Commit string    `json:"commit"`
	Head   string    `json:"head,omitempty"`
	How    string    `json:"how"`
	Batch  string    `json:"batch,omitempty"`
	Ask    string    `json:"ask,omitempty"`
	By     string    `json:"by,omitempty"`
	At     time.Time `json:"at,omitzero"`
}

// Landed is a landing of a task's work into an integration branch: the branch (Into), the commit the branch was set to (Commit) and
// the commit it pointed at before (Prev), with when. An older zmina drops it from a task file it rewrites.
type Landed struct {
	Into   string    `json:"into"`
	Commit string    `json:"commit"`
	Prev   string    `json:"prev,omitempty"`
	At     time.Time `json:"at,omitzero"`
}

// FarClosesMax is how many closes asked from another node a task keeps; the event log has them all.
const FarClosesMax = 20

// Outcomes of a close asked from another node (FarClose.Outcome).
const (
	// FarPending is a close as done taken and waiting for the task's check, which the ticker runs.
	FarPending = "pending"
	// FarApplied is a close the ledger took: the task was changed by it.
	FarApplied = "applied"
	// FarRefused is a close taken and then refused (Why): its check failed, or the task changed while it waited.
	FarRefused = "refused"
)

// FarClose is a close, drop or reopen of a task asked by its filer on another node: the request (its id is the same on every copy
// the writer's node sends), who asked (role@node), as what, with which note, when it was written there (the signed envelope's
// time) and taken here, and what came of it. The envelope it came in, its writer's crew and the role it was written to (To) are
// what the ticker answers a refusal with.
type FarClose struct {
	Request  string    `json:"request"`
	Envelope string    `json:"envelope,omitempty"`
	By       string    `json:"by"`
	Crew     string    `json:"crew,omitempty"`
	To       string    `json:"to,omitempty"`
	State    State     `json:"state"`
	Note     string    `json:"note,omitempty"`
	Sent     time.Time `json:"sent"`
	At       time.Time `json:"at"`
	Outcome  string    `json:"outcome"`
	Why      string    `json:"why,omitempty"`
	// Taken is the task as a close as done found it when it was kept to wait on its check (Bound): a change of its state, its
	// role or its hand-out since supersedes the close (Superseded). nil on a close that never waited, or kept before it was.
	Taken *FarTaken `json:"taken,omitempty"`
}

// FarTaken is what a close as done that waits on its check is bound to: the task's state and when it last changed, its role and
// its hand-out (Delivery.Gen, 0 for none) when the close was kept.
type FarTaken struct {
	State   State     `json:"state"`
	StateAt time.Time `json:"state_at,omitzero"`
	Role    string    `json:"role"`
	Gen     int       `json:"gen,omitempty"`
}

// Bound is what a close as done kept now to wait on the task's check is bound to (FarClose.Taken).
func (t Task) Bound() *FarTaken {
	return &FarTaken{State: t.State, StateAt: t.StateAt, Role: t.Role, Gen: t.handOut()}
}

// handOut is the task's hand-out, 0 for a task never handed out.
func (t Task) handOut() int {
	if t.Delivery == nil {
		return 0
	}

	return t.Delivery.Gen
}

// Superseded says why close f, kept to wait on the task's check, no longer holds, "" when it still does: the task's state
// changed since it was kept (closed, dropped, set waiting or open again, even back to what it was), it was given to another
// role, or handed out again. Nothing else supersedes it: a note, a title, the check or the criteria changed, a commit in its
// worktree, an answer on the todo; the check the ticker runs and the close itself judge the task as it is then. A close kept
// before it was bound (no Taken) is superseded only by a change of state after it was kept.
func (t Task) Superseded(f FarClose) string {
	b := f.Taken
	if b == nil {
		if !f.At.IsZero() && t.StateAt.After(f.At) {
			return fmt.Sprintf("the task became %s here at %s, after this close was taken: nothing changed; look at the task again",
				t.State, stampOf(t.StateAt))
		}

		return ""
	}

	switch {
	case t.State != b.State || !t.StateAt.Equal(b.StateAt):
		return fmt.Sprintf("the task became %s here at %s, after this close was taken (it was %s then): nothing changed; look at "+
			"the task again", t.State, stampOf(t.StateAt), b.State)
	case t.Role != b.Role:
		return fmt.Sprintf("the task was given to %s here after this close was taken (it was %s's then): nothing changed; look at "+
			"the task again", t.Role, b.Role)
	case t.handOut() != b.Gen:
		return fmt.Sprintf("the task was handed out again here after this close was taken (hand-out %d, it was %d then): nothing "+
			"changed; look at the task again", t.handOut(), b.Gen)
	}

	return ""
}

// stampOf is a time as a refusal says it.
func stampOf(at time.Time) string { return at.UTC().Format(time.RFC3339) }

// FarClose is the close asked from another node under request id, and whether the task has it.
func (t Task) FarClose(id string) (FarClose, bool) {
	for _, f := range t.FarCloses {
		if f.Request == id {
			return f, true
		}
	}

	return FarClose{}, false
}

// PendingFarClose is the close as done that waits on the task's check, if one does: only the newest close can.
func (t Task) PendingFarClose() (FarClose, bool) {
	if n := len(t.FarCloses); n > 0 && t.FarCloses[n-1].Outcome == FarPending {
		return t.FarCloses[n-1], true
	}

	return FarClose{}, false
}

// KeepFarClose puts f in the task's closes asked from another node: in the place of the one of its request, else last, where it
// overtakes a close as done that still waits on its check (the newest request holds); the oldest go past FarClosesMax.
func (t *Task) KeepFarClose(f FarClose) {
	for i := range t.FarCloses {
		if t.FarCloses[i].Request == f.Request {
			t.FarCloses[i] = f

			return
		}
	}

	for i := range t.FarCloses {
		if old := &t.FarCloses[i]; old.Outcome == FarPending {
			old.Outcome, old.Why = FarRefused, "overtaken by "+f.Request+", which came after it"
		}
	}

	t.FarCloses = append(t.FarCloses, f)
	if n := len(t.FarCloses); n > FarClosesMax {
		t.FarCloses = slices.Clone(t.FarCloses[n-FarClosesMax:])
	}
}

// CheckEnvToldMax is how many causes of an environment fault a task remembers having told.
const CheckEnvToldMax = 8

// LateMax is how many late reports a task keeps; the older ones go, the event log has them all.
const LateMax = 20

// Late is a report on a task from a session that did not hold it any more: a result or a checkpoint kept as a revision
// of the record that is not the task's, or a close or change that was refused (What), by whom, from which conversation,
// and the hand-out that was current then.
type Late struct {
	At       time.Time `json:"at"`
	What     string    `json:"what"`
	Revision string    `json:"revision,omitempty"`
	By       string    `json:"by"`
	Session  string    `json:"session,omitempty"`
	Gen      int       `json:"gen"`
	// Other says the caller's role is not the task's: it never held it. Taken says the revision was saved as the task's own
	// since, by the session that holds it: it is not late any more.
	Other bool `json:"other,omitempty"`
	Taken bool `json:"taken,omitempty"`
}

// Same reports whether l is the report o already says: one caller on one hand-out doing one thing, a revision of a
// record being the same record. A repeat of it is not told again.
func (l Late) Same(o Late) bool {
	return l.What == o.What && l.Revision == o.Revision && l.By == o.By && l.Session == o.Session && l.Gen == o.Gen
}

// LateRevision reports whether the revision of a record of kind (result or checkpoint) was kept as a late report and has not
// become the task's since: it is a revision on disk that is no session's of the hand-out the task is in.
func (t Task) LateRevision(kind, revision string) bool {
	ref := t.Result
	if kind == "checkpoint" {
		ref = t.Checkpoint
	}

	if ref != nil && ref.Revision == revision {
		return false
	}

	return slices.ContainsFunc(t.Late, func(l Late) bool { return l.What == kind && l.Revision == revision && !l.Taken })
}

// TakeLate marks the late reports of the revision of a record of kind as taken: a session that holds the task saved the same
// content, which is the task's now. It reports whether there was one.
func (t *Task) TakeLate(kind, revision string) bool {
	taken := false

	for i := range t.Late {
		if l := &t.Late[i]; l.What == kind && l.Revision == revision && !l.Taken {
			l.Taken, taken = true, true
		}
	}

	return taken
}

// NextGen is the number of the hand-out a new delivery of the task is: one over the last delivery, and over the
// generation of the result, the checkpoint, the closing and the late reports it kept, so that a number a rolled-back
// delivery gave up, or a late report was told for, is not given again to another session's.
func (t Task) NextGen() int {
	n := 0
	if t.Delivery != nil {
		n = t.Delivery.Gen
	}

	for _, l := range t.Late {
		n = max(n, l.Gen)
	}

	for _, r := range []*record.Ref{t.Result, t.Checkpoint} {
		if r != nil {
			n = max(n, r.Gen)
		}
	}

	if t.Closed != nil {
		n = max(n, t.Closed.Gen)
	}

	return n + 1
}

// CleanCriteria checks a list of criteria as given on the command line: each is one non-empty line, its edges
// trimmed. An empty list stays empty.
func CleanCriteria(values []string) ([]string, error) {
	var out []string

	for _, v := range values {
		v = strings.TrimSpace(v)

		switch {
		case v == "":
			return nil, errors.New("a criterion is not empty")
		case strings.ContainsAny(v, "\r\n"):
			return nil, fmt.Errorf("criterion %q: one line each", clipRunes(v, 40))
		}

		out = append(out, v)
	}

	return out, nil
}

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}

	return s
}

// Route is the crew file's routes' answer for a task: the rule that answered (its number, 0 or 2 to 6, and name) and
// why. When the task went to another seat than the one the routes named, Said is that seat and Override why it was
// picked by hand (task new --because; empty when none was given).
type Route struct {
	Rule     int    `json:"rule"`
	Name     string `json:"name,omitempty"`
	Why      string `json:"why,omitempty"`
	Said     string `json:"said,omitempty"`
	Override string `json:"override,omitempty"`
}

// RemoteRequest is what a task another node asked for keeps of the request: its id (stable across the sender's retries), the
// role that asked, as the signed envelope and the body named it, and the SHA-256 of the request's payload, hex.
type RemoteRequest struct {
	ID            string     `json:"id"`
	From          RemoteFrom `json:"from"`
	PayloadSHA256 string     `json:"payload_sha256"`
}

// RemoteFrom is the role that asked for a task from another node: the node and crew of the signed envelope, the role of the body.
type RemoteFrom struct {
	Node string `json:"node"`
	Crew string `json:"crew"`
	Role string `json:"role"`
}

// String is node/crew/role.
func (f RemoteFrom) String() string { return f.Node + "/" + f.Crew + "/" + f.Role }

// Scout is what a task a scout made keeps of it: the watch, the memory file its seat writes back before it closes the task, and
// what that file said when the task was made (Text, the head of it when Cut).
type Scout struct {
	Watch  string `json:"watch"`
	Memory string `json:"memory"`
	Text   string `json:"text,omitempty"`
	Cut    bool   `json:"cut,omitempty"`
}

// Source is the item of a source a task was made of: the plugin, the item's id at the source, and the revision of it the crew has.
type Source struct {
	Plugin string `json:"plugin"`
	ID     string `json:"id"`
	Rev    string `json:"rev,omitempty"`
	// Messages is the ids of the messages taken from it, oldest first: each is taken once.
	Messages []string `json:"messages,omitempty"`
	// Unsaid is an edit or a message in the task's text that its seat was not told of yet.
	Unsaid bool `json:"unsaid,omitempty"`
}

// Closure is how a task was closed: by whom (a role, "hand" for the owner), when, as what, and the note it was
// closed with.
type Closure struct {
	By    string    `json:"by"`
	At    time.Time `json:"at"`
	State State     `json:"state"`
	Note  string    `json:"note,omitempty"`
	// Gen is the hand-out the task was closed under (Delivery.Gen); Unbound says the closing session showed no
	// identity to tie it to that hand-out (ledger.Current): it was taken for the role's on its name alone.
	Gen     int  `json:"gen,omitempty"`
	Unbound bool `json:"unbound,omitempty"`
	// Check is the check that ran, and passed, before the task was closed as done: what it ran, at which commit, and
	// the tail of its output. It says that command exited 0 there, not that the work is right.
	Check *donecheck.Result `json:"check,omitempty"`
	// CheckBy is who had set the task's own check that ran (Check, from the task), as the task kept it when it was closed: the
	// task's CheckBy may change after the close, and what ran was set by whoever set it then. Empty for the crew file's check, and
	// on a closure written before it was kept.
	CheckBy string `json:"check_by,omitempty"`
	// CheckRole is the task's role when it was closed with its own check (CheckBy's task, whose author it judged): a role set
	// on the task after the close did not do the work that check ran on.
	CheckRole string `json:"check_role,omitempty"`
	// Unchecked is set when the task had a check and was closed without it, by force.
	Unchecked *Unchecked `json:"unchecked,omitempty"`
	// Review is set when a role closed the task as done under the crew file's auto_review: its review is due, and zmina makes
	// the review task from it. It is written with the closing, so a crash after the close leaves it to be found.
	Review *ReviewDue `json:"review,omitempty"`
}

// The verdicts a reviewer closes a review task with.
const (
	VerdictAccept = "accept"
	VerdictReject = "reject"
)

// Review says a task is a review of task Of, in round Round of that task's reviews, and what its reviewer decided: Verdict
// is accept or reject, empty while the review is open and when it was closed without one (by force).
type Review struct {
	Of      string `json:"of"`
	Round   int    `json:"round"`
	Verdict string `json:"verdict,omitempty"`
	// Head is the commit of the work's worktree this review is of, when it was known: an accepted head is not reviewed again.
	Head string `json:"head,omitempty"`
	// Branch is set on a review of a whole branch (an integration branch of landed tasks) rather than of one task: the branch's
	// name. Head is then that branch's head when the review was filed; the review is of that head only.
	Branch string `json:"branch,omitempty"`
	// Verify is what became of the findings of a reject under auto_review's verify; nil without it.
	Verify *ReviewVerify `json:"verify,omitempty"`
	// Depth is what auto_review's sample decided for a round-1 review: DepthLight (its author trusted, one round) or DepthDeep
	// (drawn for a deep check, the crew's rounds); empty when the sample did not decide it.
	Depth string `json:"depth,omitempty"`
}

// The depths of a round-1 review under auto_review's sample.
const (
	DepthLight = "light"
	DepthDeep  = "deep"
)

// Passes reports whether the review lets the work's head through: it accepted, or it rejected and its verify held back every
// finding (VerifyPass), which counts as an accept everywhere a head is judged: the merge loop and a close at the same head.
func (r *Review) Passes() bool {
	return r != nil && (r.Verdict == VerdictAccept || r.Verdict == VerdictReject && r.Verify != nil && r.Verify.Outcome == VerifyPass)
}

// VerifyWait is how long a reject waits for its verify task to be closed with verdicts; then its findings go unverified.
const VerifyWait = time.Hour

// The verdicts a verifier gives a finding. Only a confirmed one reaches the author.
const (
	FindingConfirmed   = "confirmed"
	FindingUnconfirmed = "unconfirmed"
	FindingCosmetic    = "cosmetic"
	FindingFixed       = "fixed"
)

// FindingVerdicts are the verdicts a finding takes, in the order they are told.
var FindingVerdicts = []string{FindingConfirmed, FindingUnconfirmed, FindingCosmetic, FindingFixed}

// The outcomes of a verified reject.
const (
	// VerifyPass: every finding was held back; the review does not reject.
	VerifyPass = "pass"
	// VerifyReopen: some were confirmed; the task is reopened with those alone.
	VerifyReopen = "reopen"
	// VerifyUnverified: the findings could not be verified; they went to the author as the reviewer wrote them.
	VerifyUnverified = "unverified"
)

// The classes a reviewer marks a finding with ([security] after its severity): a finding so marked reaches the author whatever its
// verdict.
const (
	ClassSecurity = "security"
	ClassDataLoss = "data-loss"
	ClassBuild    = "build"
)

// KeptNoEvidence is why a finding the verifier did not confirm was sent all the same: its verdict named nothing at the head that
// shows it, and it counts as confirmed.
const KeptNoEvidence = "no-evidence"

// Finding is one finding of a review, as the reviewer wrote it: its id (F1), its class when the reviewer marked one (security,
// data-loss, build), and its text.
type Finding struct {
	ID    string `json:"id"`
	Class string `json:"class,omitempty"`
	Text  string `json:"text"`
}

// KeptFinding is a finding the verifier did not confirm that went to the author all the same, and why: its class
// (ClassSecurity, …), or KeptNoEvidence.
type KeptFinding struct {
	ID      string `json:"id"`
	Verdict string `json:"verdict"`
	Why     string `json:"why,omitempty"`
	Because string `json:"because"`
}

// FindingVerdict is a verifier's verdict on one finding, and why.
type FindingVerdict struct {
	ID      string `json:"id"`
	Verdict string `json:"verdict"`
	Why     string `json:"why,omitempty"`
}

// Verify says a task verifies the findings of review Of, of task Task in round Round, against the worktree at Head.
// Verdicts is empty until its verifier closes it.
type Verify struct {
	Of       string           `json:"of"`
	Task     string           `json:"task"`
	Round    int              `json:"round"`
	Head     string           `json:"head,omitempty"`
	Findings []Finding        `json:"findings"`
	Verdicts []FindingVerdict `json:"verdicts,omitempty"`
	// Family is how the verifier's model family stands to the reviewer's: other, or same when the crew had no seat of another
	// free to verify.
	Family string `json:"family,omitempty"`
}

// ReviewVerify is what the loop did with the findings of a reject: the verify task (empty when none was made), the outcome
// once there is one (empty while the verify is under way), why they were not verified, the ids that went to the author and
// the verdicts of those held back. Findings is how many the review had (0 when they could not be split). Kept are the ones
// sent although the verifier did not confirm them (a class the reviewer marked, or a verdict that named no evidence); Family is
// the verifier's family against the reviewer's (task.Verify.Family).
type ReviewVerify struct {
	Task     string           `json:"task,omitempty"`
	Outcome  string           `json:"outcome,omitempty"`
	Why      string           `json:"why,omitempty"`
	Findings int              `json:"findings,omitempty"`
	Sent     []string         `json:"sent,omitempty"`
	Held     []FindingVerdict `json:"held,omitempty"`
	Kept     []KeptFinding    `json:"kept,omitempty"`
	Family   string           `json:"family,omitempty"`
}

// ReviewDue says the review of a closed task is due: which round, and the review task once zmina made it.
type ReviewDue struct {
	Round int    `json:"round"`
	Task  string `json:"task,omitempty"`
	// Head is the commit of the worktree the close made the review due at.
	Head string `json:"head,omitempty"`
}

// Unchecked says who closed a task past its check, and which check it was.
type Unchecked struct {
	By  string `json:"by"`
	Run string `json:"run"`
}

// titleMax is how much of the asked text stands in for a missing title.
const titleMax = 80

// Headline is the task's title, else the start of what was asked.
func (t Task) Headline() string {
	if t.Title != "" {
		return t.Title
	}

	r := []rune(strings.Join(strings.Fields(t.Asked), " "))
	if len(r) <= titleMax {
		return string(r)
	}

	return string(r[:titleMax-1]) + "…"
}

// Status is the task's state, with whom a waiting task waits on when not the owner ("waiting on dev2") and the
// item a parked one became ("parked L-15").
func (t Task) Status() string {
	if t.State == Waiting && t.On != "" {
		return string(t.State) + " on " + t.On
	}

	if t.State == Parked && t.Later != "" {
		return string(t.State) + " " + t.Later
	}

	return string(t.State)
}

// Where is the task's project, else its repository's directory name.
func (t Task) Where() string {
	if t.Project != "" || t.Repo == "" {
		return t.Project
	}

	return filepath.Base(t.Repo)
}

var (
	idRe   = regexp.MustCompile(`^T-([0-9]+)$`)
	fileRe = regexp.MustCompile(`^T-([0-9]+)\.json$`)
)

// ErrExists is returned when a new task's file is already there.
var ErrExists = errors.New("task file already exists")

// Store keeps the tasks of one crew. Callers hold zmina's state lock while they write.
type Store struct {
	// BeforeAdd applies the admission policy under the caller's lock, once a new ID is known.
	BeforeAdd func(Task) error
	Dir       string
	// Rename, when set, is the name a task's role is now (a role's old name, was:, is the role): a task of an old name
	// is read as the role's, and saved so when it is written next. Nil: every task reads as it is.
	Rename func(role string) string
}

// renamed is t with its role, its hand-out's and its conversations' under Rename: a conversation kept under an old name
// is the role's, for a start to continue it.
func (s *Store) renamed(t Task) Task {
	if s.Rename == nil {
		return t
	}

	t.Role = s.Rename(t.Role)

	if t.Delivery != nil && t.Delivery.Role != "" {
		d := *t.Delivery
		d.Role = s.Rename(d.Role)
		t.Delivery = &d
	}

	if slices.ContainsFunc(t.Conversations, func(c Conversation) bool { return s.Rename(c.Role) != c.Role }) {
		convs := slices.Clone(t.Conversations)
		for i := range convs {
			convs[i].Role = s.Rename(convs[i].Role)
		}

		t.Conversations = convs
	}

	return t
}

// Add gives t the next id — above every T-<n>.json in the directory, readable or not, so a damaged file is never
// written over — fills its times and state, and writes it. It never replaces an existing file.
func (s *Store) Add(t Task, now time.Time) (Task, error) { return s.AddFunc(t, now, nil) }

// AddFunc is Add with a last word: fill, when given, changes the task once it has its id and times and before it is
// written, for a text that names its own task. The file is written once, whole.
func (s *Store) AddFunc(t Task, now time.Time, fill func(*Task)) (Task, error) {
	n, err := s.highest()
	if err != nil {
		return t, err
	}

	t.ID = "T-" + strconv.Itoa(n+1)
	if t.State == "" {
		t.State = Open
	}

	t.Created, t.Updated = now, now

	if fill != nil {
		fill(&t)
	}

	return t, s.write(t, true)
}

// AddAt writes t under the id it was given, which a caller reserved before (a request from another node keeps the id it
// reserved, so a step cut short makes the same task again). It fills the times and the state as Add does, and never
// replaces an existing file: a taken id is ErrExists.
func (s *Store) AddAt(t Task, now time.Time) (Task, error) {
	t.ID = Normalize(t.ID)
	if t.State == "" {
		t.State = Open
	}

	t.Created, t.Updated = now, now

	return t, s.write(t, true)
}

// Highest is the largest task number among the files in the directory, readable or not; 0 for none. A caller that scans
// the tasks takes it first, and later reads only what came after (After).
func (s *Store) Highest() (int, error) { return s.highest() }

// After reads the tasks numbered above n, which a scan that saw Highest n did not: they are how a decision made on that scan
// is checked again without reading every task. It names the files that do not read, as ScanFiles does.
func (s *Store) After(n int) (tasks []Task, unreadable map[string]string, err error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}

	if err != nil {
		return nil, nil, fmt.Errorf("task: %w", err)
	}

	for _, e := range entries {
		m := fileRe.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}

		if v, _ := strconv.Atoi(m[1]); v <= n {
			continue
		}

		t, err := readTask(filepath.Join(s.Dir, e.Name()))
		t = s.renamed(t)
		if err != nil {
			if unreadable == nil {
				unreadable = map[string]string{}
			}

			unreadable[e.Name()] = err.Error()

			continue
		}

		tasks = append(tasks, t)
	}

	sort.Slice(tasks, func(i, j int) bool { return num(tasks[i].ID) < num(tasks[j].ID) })

	return tasks, unreadable, nil
}

// ScanFiles reads every readable task, oldest first, and names (by file name, with why) each file that does not read: one pass
// for a caller that needs both.
func (s *Store) ScanFiles() (tasks []Task, unreadable map[string]string, err error) {
	tasks, _, unreadable, err = s.scan()

	return tasks, unreadable, err
}

// highest is the largest task number among the files in the directory.
func (s *Store) highest() (int, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("task: %w", err)
	}

	n := 0

	for _, e := range entries {
		if m := fileRe.FindStringSubmatch(e.Name()); m != nil {
			if v, _ := strconv.Atoi(m[1]); v > n {
				n = v
			}
		}
	}

	return n, nil
}

// Put writes a task over its file.
func (s *Store) Put(t Task) error { return s.write(t, false) }

func (s *Store) write(t Task, fresh bool) error {
	if !idRe.MatchString(t.ID) {
		return fmt.Errorf("task: bad id %q", t.ID)
	}

	if err := fsx.MkdirAll(s.Dir, 0o700); err != nil {
		return fmt.Errorf("task: %w", err)
	}

	raw, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}

	path := filepath.Join(s.Dir, t.ID+".json")

	if fresh {
		if s.BeforeAdd != nil {
			// A retried remote reservation can already have committed on an
			// earlier day. Preserve AddAt's ordinary ErrExists recovery path.
			if _, err := os.Lstat(path); err == nil {
				return fmt.Errorf("task %s: %w", t.ID, ErrExists)
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if err := s.BeforeAdd(t); err != nil {
				return err
			}
		}
		// A new task takes its name with its content, and only when the name is free.
		if err := fsx.CreateFile(path, raw, 0o600); err != nil {
			if errors.Is(err, os.ErrExist) {
				return fmt.Errorf("task %s: %w", t.ID, ErrExists)
			}

			return fmt.Errorf("task: %w", err)
		}

		return nil
	}

	if err := fsx.WriteFile(path, raw, 0o600); err != nil {
		return fmt.Errorf("task: %w", err)
	}

	return nil
}

// Remove deletes a task's file.
func (s *Store) Remove(id string) error {
	return os.Remove(filepath.Join(s.Dir, Normalize(id)+".json"))
}

// ErrNotFound is a task the ledger has no file of (Get): errors.Is tells it from a file that does not read.
var ErrNotFound = errors.New("no such task")

// notFound is Get's "no task T-n", which is ErrNotFound.
type notFound string

func (e notFound) Error() string { return "no task " + string(e) }

func (notFound) Is(target error) bool { return target == ErrNotFound }

// Get reads one task; the id is matched case-insensitively and "14" means T-14.
func (s *Store) Get(id string) (Task, error) {
	id = Normalize(id)
	if !idRe.MatchString(id) {
		// Only T-<n>: an id never names a path outside the ledger.
		return Task{}, notFound(id)
	}

	t, err := readTask(filepath.Join(s.Dir, id+".json"))
	t = s.renamed(t)
	if errors.Is(err, os.ErrNotExist) {
		return t, notFound(id)
	}

	return t, err
}

func readTask(path string) (Task, error) {
	var t Task

	raw, err := os.ReadFile(path)
	if err != nil {
		return t, err
	}

	name := strings.TrimSuffix(filepath.Base(path), ".json")

	if err := json.Unmarshal(raw, &t); err != nil {
		return t, fmt.Errorf("task %s: %w", name, err)
	}

	if t.ID != name {
		return t, fmt.Errorf("task %s: the file says it is %q", name, t.ID)
	}

	t.State = t.State.normalize()

	return t, nil
}

// Scan reads every task, oldest first, and says what it could not read: damaged files, a file whose id does not
// match its name, a state this zmina does not know.
func (s *Store) Scan() (tasks []Task, problems []string, err error) {
	tasks, problems, _, err = s.scan()

	return tasks, problems, err
}

// Unreadable names each task file that does not read (by its file name) with why. Such a task is in no list: not
// active, not holding its role; the ticker tells the dispatcher and doctor names it.
func (s *Store) Unreadable() (map[string]string, error) {
	_, _, bad, err := s.scan()

	return bad, err
}

func (s *Store) scan() (tasks []Task, problems []string, unreadable map[string]string, err error) {
	defer scanned(time.Now())

	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil, nil
	}

	if err != nil {
		return nil, nil, nil, fmt.Errorf("task: %w", err)
	}

	for _, e := range entries {
		if !fileRe.MatchString(e.Name()) {
			continue
		}

		t, err := readTask(filepath.Join(s.Dir, e.Name()))
		t = s.renamed(t)
		if err != nil {
			problems = append(problems, err.Error())

			if unreadable == nil {
				unreadable = map[string]string{}
			}

			unreadable[e.Name()] = err.Error()

			continue
		}

		if !t.State.Known() {
			problems = append(problems, fmt.Sprintf("task %s: unknown state %q, counted as active", t.ID, t.State))
		}

		tasks = append(tasks, t)
	}

	sort.Slice(tasks, func(i, j int) bool { return num(tasks[i].ID) < num(tasks[j].ID) })

	return tasks, problems, unreadable, nil
}

// All reads every readable task, oldest first.
func (s *Store) All() ([]Task, error) {
	tasks, _, err := s.Scan()

	return tasks, err
}

// Active is every task still holding its role.
func (s *Store) Active() []Task {
	all, _ := s.All()

	var out []Task

	for _, t := range all {
		if t.State.Active() {
			out = append(out, t)
		}
	}

	return out
}

// ValidID says id is a task's id as the store keeps it: T-<n>, and so never a path.
func ValidID(id string) bool { return idRe.MatchString(id) }

// Normalize turns 14, t-14 and T-14 into T-14.
func Normalize(id string) string {
	id = strings.ToUpper(strings.TrimSpace(id))
	if _, err := strconv.Atoi(id); err == nil {
		return "T-" + id
	}

	return id
}

// Num is the number of a task id: 12 for T-12, 0 for what is no task id.
func Num(id string) int { return num(id) }

func num(id string) int {
	v, _ := strconv.Atoi(strings.TrimPrefix(id, "T-"))

	return v
}

// RecordSources is where t's records of kind (result or checkpoint) are kept: under t itself, and under the task its
// current one was carried from (later take), when there is one.
func (t Task) RecordSources(kind string) []string {
	ref := t.Result
	if kind == "checkpoint" {
		ref = t.Checkpoint
	}
	if ref != nil && ref.Task != "" && ref.Task != t.ID {
		return []string{t.ID, ref.Task}
	}
	return []string{t.ID}
}
