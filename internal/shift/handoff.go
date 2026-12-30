package shift

import (
	"errors"
	"fmt"
	"github.com/iamnikolie/zmina/internal/handoff"
	plaintext "github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// TaskPacket renders current task state and the assigned role's reporting shape.
func (s *Shift) TaskPacket(name string, t task.Task) (handoff.Packet, error) {
	r, err := s.Role(name)
	if err != nil {
		return handoff.Packet{}, err
	}
	shape := s.Crew.HandoffFor(r)
	t.Delivery = nil // Receipt metadata must not recursively change the packet identity.
	t.Late = nil     // Nor do the reports sessions made late: they are no part of what the next session is handed.
	brief, briefRule := s.briefRule(t)
	instructions := briefRule + fmt.Sprintf("Read repository instructions. Run zmina --crew %s task show %s and confirm this task is still assigned to %s; use the latest note before working.\n", shellWord(s.Crew.Path), t.ID, name) + shape.Request("checkpoint or result") + criteriaRule(t) + marksRule(t) + fmt.Sprintf(ReportRule, shellWord(s.Crew.Path), t.ID)
	if s.reviewApplies(t) {
		instructions += fmt.Sprintf(ReviewCloseRule, shellWord(s.Crew.Path), t.ID)
	}
	instructions += branchReviewRule(s.Crew.Path, t)
	instructions += s.worksRule(t)
	instructions += s.reviewChecksRule(t)
	instructions += s.scoutRule(t)
	instructions += sourceRule(t)
	return handoff.Packet{Brief: brief, Version: 1, Role: name, Task: t, Shape: shape, Instructions: instructions}, nil
}

// packetBody is the id of a task's packet with its checkpoint left out, and the time it changed with it (task.Delivery.Body).
// The conversations that worked on it are left out too: the beat keeps them as it sees the sessions work, without a change of
// the task (Updated stays), and the session the packet went to is one of them by the time it accepts.
func (s *Shift) packetBody(name string, t task.Task) (string, error) {
	t.Checkpoint, t.CheckpointTaskUpdated, t.HandoffIncomplete, t.Updated = nil, time.Time{}, false, time.Time{}
	t.Conversations = nil

	// That the seat was told of an addition is no change of the task; the addition itself, in its text, is one.
	if t.Source != nil {
		src := *t.Source
		src.Unsaid = false
		t.Source = &src
	}

	p, err := s.TaskPacket(name, t)
	if err != nil {
		return "", err
	}

	return handoff.ID(p)
}

// packetCurrent reports whether a task's delivery still hands the task as it stands: nothing changed since, or only its
// checkpoint did. A checkpoint is the worker's own note (the fresh session of a rotation may save one before it accepts the
// packet it was handed), and makes no packet stale; any other change does, and a refreshed packet is due.
func (s *Shift) packetCurrent(t task.Task, d *task.Delivery) bool {
	if t.Updated.Equal(d.TaskUpdated) {
		return true
	}

	if d.Body == "" {
		return false
	}

	body, err := s.packetBody(d.Role, t)

	return err == nil && body == d.Body
}

// worksRule tells the seat of a step of a work what the work is and how a step ends: with its handoff, the result saved
// before the close. A task of no work gets nothing, so its packet is the one it always had.
func (s *Shift) worksRule(t task.Task) string {
	if len(t.Works) == 0 || t.Review != nil || t.Verify != nil {
		return ""
	}

	var named []string

	store := &work.Store{Dir: s.Crew.Layout().Works()}

	for _, ref := range t.Works {
		if w, err := store.Get(ref); err == nil {
			named = append(named, fmt.Sprintf("%s %q (done when: %s%s)", w.ID, w.Title, w.DoneWhen, s.doneChecks(w)))
		} else {
			named = append(named, ref)
		}
	}

	return fmt.Sprintf(WorksRule, strings.Join(named, "; "), shellWord(s.Crew.Path), t.ID, t.Works[0])
}

// doneChecks is a work's done check as zmina split it into requirements (plain.Check), each with how it is checked; ""
// until they are made, or once the done check changed since.
func (s *Shift) doneChecks(w work.Work) string {
	checks := plaintext.In(s.Crew.StateDir()).ChecksFor(w.ID, w.DoneWhen)
	if len(checks) == 0 {
		return ""
	}

	var b strings.Builder

	b.WriteString("; line by line:")

	for i, c := range checks {
		fmt.Fprintf(&b, " %d) %s", i+1, c.EARS)

		if c.How != "" {
			fmt.Fprintf(&b, " [checked by: %s]", c.How)
		}
	}

	return b.String()
}

// reviewChecksRule gives a review or a check of one the done check of the work its step belongs to, line by line, to
// hold the step to; nothing until zmina split the done check, or for a task of no work.
func (s *Shift) reviewChecksRule(t task.Task) string {
	if len(t.Works) == 0 || t.Review == nil && t.Verify == nil {
		return ""
	}

	store := &work.Store{Dir: s.Crew.Layout().Works()}

	var named []string

	for _, ref := range t.Works {
		if w, err := store.Get(ref); err == nil {
			if c := s.doneChecks(w); c != "" {
				named = append(named, fmt.Sprintf("%s %q%s", w.ID, w.Title, c))
			}
		}
	}

	if len(named) == 0 {
		return ""
	}

	return "The step is part of the work " + strings.Join(named, "; ") + ". Say which of these lines the change meets and which it does not.\n"
}

// WorksRule is what the seat of a step of a work is told: the work, that the step closes with its result, and where a
// follow-up and a new outcome go.
const WorksRule = "This task is a step of the work %s. It closes only with your handoff: save the result (zmina --crew %s task " +
	"result %s --file <json>), then close it. A task you file for this work is a step of it by itself; an outcome the owner " +
	"did not ask for yet is a work of its own, a part of this one when it serves it (zmina work new --parent %s …). Nothing goes " +
	"outside (sent, published, paid) without the owner's yes: ask him (zmina todo add --decide --work …), then record it (zmina " +
	"work out … --yes <A-n>).\n"

// criteriaRule is the part of a packet's instructions that says what done means, when the task has criteria; a task
// without them gets nothing, so its packet is the one it always had.
func criteriaRule(t task.Task) string {
	if len(t.Criteria) == 0 {
		return ""
	}

	var b strings.Builder

	b.WriteString("Done means every criterion below holds; in your result say for each whether it holds and how you checked.\n")

	for i, c := range t.Criteria {
		fmt.Fprintf(&b, "%d. %s\n", i+1, c)
	}

	return b.String()
}

// branchReviewRule tells the seat of a review of a whole branch what it reviews and how it closes it; any other task gets nothing,
// so its packet is the one it always had.
func branchReviewRule(crewPath string, t task.Task) string {
	r := t.Review
	if r == nil || r.Branch == "" {
		return ""
	}

	return fmt.Sprintf(BranchReviewRule, r.Branch, r.Head, shellWord(crewPath), t.ID)
}

// BranchReviewRule is what the seat of a review of a whole branch is told: the review is of the head zmina read when it was filed,
// and it is closed with a verdict like any review.
const BranchReviewRule = "This is a review of the whole branch %s at %s, the head it had when the review was filed: review that " +
	"commit, nothing after it. Close it with zmina --crew %s task done %s --verdict accept|reject (a reject says what is wrong: " +
	"--note or a saved result). If the branch moves before the close, the review does not count for the head it has then.\n"

// marksRule is the part of a packet's instructions that points at zmina's marks on the task's latest checkpoint and result,
// when they have some: what zmina checked of the worker's words when they were saved. A task whose records have none gets
// nothing, so its packet is the one it always had.
func marksRule(t task.Task) string {
	var where []string

	if t.Checkpoint != nil && len(t.Checkpoint.Marks) > 0 {
		where = append(where, "task.checkpoint.marks")
	}

	if t.Result != nil && len(t.Result.Marks) > 0 {
		where = append(where, "task.result.marks")
	}

	if len(where) == 0 {
		return ""
	}

	return "zmina's marks on what was reported before (" + strings.Join(where, ", ") + "): checked is what zmina saw itself " +
		"(git, the file system), refuted what it found otherwise; claimed and not-addressed are only the words of who wrote it, " +
		"so start from those.\n"
}

// ReviewCloseRule is what a worker is told on top of ReportRule when the crew has its finished work reviewed (auto_review): the
// review starts when the task is closed, and the dispatcher hears of the result then.
const ReviewCloseRule = "Then close the task: zmina --crew %s task done %s. This crew has a finished task reviewed when it is " +
	"closed, and the dispatcher hears of the result then.\n"

// ReportRule is how a worker reports a finished task: the result goes to the ledger, which tells the dispatcher
// the gist and the command that shows it. A message of the worker's own on top is the same news twice, each with
// its own ack, and a whole report sent as a message sits in the dispatcher's context on every turn after it.
const ReportRule = "When done, save it with zmina --crew %s task result %s --file <json>: that tells the dispatcher, " +
	"with the gist and the command that shows it. Send the dispatcher no message of your own about the result: " +
	"it would hear it twice.\n"

// HandTask queues only a packet locator, never the task's body.
func (s *Shift) HandTask(name string, t task.Task) (string, error) {
	h, err := s.prepareHand(name, t, false)
	if err != nil {
		return "", err
	}

	if h.queue {
		if err := s.QueueFrom(name, h.line, Facts{Task: t.ID}); err != nil {
			return "", err
		}
	}

	return h.path, nil
}

// packetFile writes a task's packet (a file named by its content: the same task state is the same file) and returns its path,
// its id and the line that locates it, which is what the role is handed.
func (s *Shift) packetFile(name string, t task.Task) (path, id, line string, err error) {
	// A task filed before this seat became a pass is still readable, but cannot be handed back to it.
	if why := s.Crew.TakesNoTask(name); why != "" {
		return "", "", "", errors.New(why)
	}

	p, err := s.TaskPacket(name, t)
	if err != nil {
		return "", "", "", err
	}

	path, err = handoff.Write(s.Crew.StateDir(), p)
	if err != nil {
		return "", "", "", err
	}

	id = strings.TrimSuffix(filepath.Base(path), ".json")
	line = fmt.Sprintf("[zmina %s] Read handoff packet %q; before work run: zmina --crew %s task accept %s --handoff %s --role %s", t.ID, path, shellWord(s.Crew.Path), t.ID, id, shellWord(name))

	return path, id, line, nil
}

// packetHand is a task's hand-out as far as it can be made before its line is queued: the packet's file, the line that
// locates it, whether that line is yet to be queued (not when it waits already, or the role has it), and the task's
// delivery as it was before.
type packetHand struct {
	path, line string
	queue      bool
	before     *task.Delivery
}

// prepareHand does everything of HandTask but queue the line: the packet is written, the task's delivery is renewed
// when it has to be, and a line it replaces is taken out of every queue. fresh says the role is about to start a new
// session (a restart hands out before it starts it): the delivery is then renewed whatever the role's last start, which is
// of the session that is going, says. A delivery that is renewed is the task's next hand-out (task.Delivery.Gen). The line is
// the caller's to queue; HandTask puts it at the end of the queue, a restart at the head.
func (s *Shift) prepareHand(name string, t task.Task, fresh bool) (packetHand, error) {
	path, id, line, err := s.packetFile(name, t)
	if err != nil {
		return packetHand{}, err
	}
	current, err := s.Tasks.Get(t.ID)
	if err != nil {
		return packetHand{}, err
	}

	h := packetHand{path: path, line: line}
	if current.Delivery != nil {
		before := *current.Delivery
		h.before = &before
	}

	// The role started since the delivery was handed to a session of its own: the one it was queued or sent for is gone.
	// A delivery that was sent is judged by when it was sent (a submission after the start belongs to this session); one
	// that never was, by when it was queued. A restart queues its hand-out before it starts the role, so only the
	// former stays right for the whole life of the fresh session.
	renew := fresh
	if d := current.Delivery; d != nil {
		since := d.QueuedAt
		if !d.SentAt.IsZero() {
			since = d.SentAt
		}

		renew = renew || s.State.Role(name).Started.After(since)
	}

	if current.Delivery != nil && current.Delivery.ID == id && !current.Delivery.AcceptedAt.IsZero() {
		live := s.session(name)
		if !renew && live != nil && live.SessionID == current.Delivery.Session {
			return h, nil
		}
		renew = true
	}
	if renew || current.Delivery == nil || current.Delivery.ID != id || current.Delivery.Role != name {
		r, _ := s.Role(name)
		runtime, home := s.runtimeScope(r)
		// A new delivery is a new hand-out, one more than the last: whatever session held that one is a late reporter from
		// here on (ledger.Current). It is the session the line is submitted to that holds this one (submittedTask); until then
		// the role's live session does.
		body, err := s.packetBody(name, t)
		if err != nil {
			return packetHand{}, err
		}
		current.Delivery = &task.Delivery{ID: id, Role: name, Runtime: runtime, Home: home, Line: line, TaskUpdated: current.Updated,
			Body: body, QueuedAt: s.Now().UTC(), Gen: current.NextGen()}
		if err := s.Tasks.Put(current); err != nil {
			return packetHand{}, err
		}
	}

	// A restart takes the lines this replaces out once the role has started (replacePackets): a start that fails goes
	// back to the old conversation, and the lines that waited for it are still what they were.
	if !fresh {
		s.replacePackets(t.ID, line)
	}

	// A line already on its way to the role (posted and not yet seen, typed and not yet landed) is not queued again,
	// unless the role started since: a command that delivers at once (DeliverTo) takes it out of the queue long
	// before the beat would have, and the packet must not reach the same session twice. Only a session that lives
	// has a line on its way: what a dead one was typed is dropped when it is settled, so it is queued for the next.
	h.queue = !slices.Contains(s.State.Role(name).Inbox, line) && (renew || !s.onItsWay(name, line))

	return h, nil
}

// replacePackets takes the lines of older packets of a task, whoever's queue they wait in, out of the queues: the packet
// whose line is given is the newer one.
func (s *Shift) replacePackets(id, line string) {
	prefix := "[zmina " + id + "] Read handoff packet "

	for holder, rs := range s.State.Roles {
		head := ""
		if len(rs.Inbox) > 0 {
			head = rs.Inbox[0]
		}

		s.trimInbox(holder, func(old string) bool { return strings.HasPrefix(old, prefix) && old != line }, ClosedDropped,
			"a newer packet for the task replaces it")

		// The failed tries counted were the old first line's: the line that is first now starts with none.
		if head != "" && (len(rs.Inbox) == 0 || rs.Inbox[0] != head) {
			rs.clearTries()
		}
	}
}

// onItsWay reports whether a line was posted or typed to the role's live conversation and has not yet been seen or
// landed there. A role with no live session has nothing on its way, and neither does a post made to a conversation
// that is no longer the role's (cleared since).
func (s *Shift) onItsWay(name, line string) bool {
	sess := s.session(name)
	if sess == nil {
		return false
	}

	rs := s.State.Role(name)

	return rs.Sent != nil && rs.Sent.Line == line ||
		slices.ContainsFunc(rs.Posted, func(p Posted) bool { return p.Line == line && p.Session == sess.SessionID })
}

// HandedOut reports whether a task's delivery is known to have reached its role: it was submitted or accepted, its line
// waits in the role's queue or among the lines that failed there, it is on its way (typed, posted), or a card of the role
// says the line was taken or closed. A delivery is written before its line is queued (prepareHand), so one with none of these was cut
// short between the two (a crash, a queue that refused the line, a state that did not save): its task is still to be handed,
// and HandTask hands it again without a second line. st is the state as it was saved or as the pass holds it; cards the role's.
func HandedOut(st *State, cards []Card, d *task.Delivery) bool {
	if d == nil {
		return false
	}

	if !d.SentAt.IsZero() || !d.AcceptedAt.IsZero() {
		return true
	}

	if st != nil {
		rs := st.Role(d.Role)
		if slices.Contains(rs.Inbox, d.Line) || rs.Sent != nil && rs.Sent.Line == d.Line ||
			slices.ContainsFunc(rs.Posted, func(p Posted) bool { return p.Line == d.Line }) ||
			slices.ContainsFunc(rs.Failed, func(f Failed) bool { return f.Line == d.Line }) {
			return true
		}
	}

	// A line typed to a role with no session to bind it to leaves no SentAt and, once it landed, nothing in the state; one
	// taken out of the queue by hand (zmina queue drop) leaves nothing there either. Its card says it was taken or closed: a
	// pass that typed or closed it held the queue the line was in. A card only written is no proof: the cards are written
	// just before the state, which may then fail to save.
	return slices.ContainsFunc(CardsOf(cards, d.Role, d.Line), func(c Card) bool { return c.Accepted != nil || c.Closed != nil })
}

// HandedOut is HandedOut on the state this pass holds and the role's cards as it has them, those not yet written included.
func (s *Shift) HandedOut(t task.Task) bool {
	var cards []Card
	if t.Delivery != nil {
		if rc := s.cardsOf(t.Delivery.Role); rc != nil {
			cards = rc.cards
		}
	}

	return HandedOut(s.State, cards, t.Delivery)
}

func shellWord(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }

// TaskDropped is what dropping a task does to the seat it was handed to: was is the task as it was before, t as the drop left
// it, and nothing is done unless it went from active to dropped, so a seat is told of one drop once. The lines of its packet
// that still wait, in any queue or among the failed ones, are taken out: a seat that never had it does not begin on work that
// was called off (a reopen hands it again). A seat that has it (the line was submitted to it, it accepted it, or the line is
// on its way to its live conversation) and is up on that conversation still is told so, as a line it acks, with who dropped
// it and why: it stops at its own pace, nothing interrupts its turn. told is the seat told, "" when none was.
func (s *Shift) TaskDropped(was, t task.Task) (told string, err error) {
	if !was.State.Active() || t.State != task.Dropped {
		return "", nil
	}

	prefix := "[zmina " + t.ID + "] Read handoff packet "
	packet := func(line string) bool { return strings.HasPrefix(line, prefix) }

	for holder, rs := range s.State.Roles {
		head, queued, failed := "", len(rs.Inbox), len(rs.Failed)
		if len(rs.Inbox) > 0 {
			head = rs.Inbox[0]
		}

		s.trimInbox(holder, packet, ClosedDropped, "its task was dropped before the seat had it")
		s.trimFailed(holder, func(f Failed) bool { return f.onlyPackets(packet) }, ClosedDropped, "its task was dropped")

		// The failed tries counted were the old first line's: the line that is first now starts with none.
		if head != "" && (len(rs.Inbox) == 0 || rs.Inbox[0] != head) {
			rs.clearTries()
		}

		if len(rs.Inbox) != queued || len(rs.Failed) != failed {
			s.log(holder, "withdrawn", t.ID, "the packet of a dropped task, taken out before the seat had it")
		}
	}

	// A seat that dropped the task itself knows.
	d := was.Delivery
	if !s.hasTask(d) || t.Closed != nil && t.Closed.By == d.Role {
		return "", nil
	}

	if _, err := s.Role(d.Role); err != nil {
		return "", fmt.Errorf("%s was not told %s is dropped: %w", d.Role, t.ID, err)
	}

	// Past a full queue too (inboxMax): it is the one line that stops work called off, one for each drop, and nothing would
	// tell it again once the queue has room.
	line, _ := s.trackLine(d.Role, DroppedLine(t))
	s.enqueue(d.Role, line, Facts{From: "zmina", Task: t.ID})
	s.log(d.Role, "queued", "", line)

	return d.Role, nil
}

// hasTask reports whether the seat of hand-out d is up and has it: the line was submitted to it, it accepted it, or the
// line is on its way.
func (s *Shift) hasTask(d *task.Delivery) bool {
	if d == nil || d.Role == "" || !s.State.Role(d.Role).Up {
		return false
	}

	if d.SentAt.IsZero() && d.AcceptedAt.IsZero() && !s.onItsWay(d.Role, d.Line) {
		return false
	}

	// A seat that runs another conversation now (it went down after the task and started on another) has nothing of it.
	live := s.session(d.Role)

	return live == nil || d.Session == "" || live.SessionID == d.Session
}

// TaskMoved tells the seat that has a task given to another role to stop: both would work in the one worktree. was is the
// task before the change, t after it. Nothing is said to a seat that gave the task away itself, never had it, or does not
// run any more (it died, and the task goes on elsewhere). told is the seat told, "" when none was.
func (s *Shift) TaskMoved(was, t task.Task) (told string, err error) {
	d := was.Delivery
	if !was.State.Active() || !t.State.Active() || was.Role == t.Role || !s.hasTask(d) || d.Role == t.Role || d.Role == s.By {
		return "", nil
	}

	if _, err := s.Role(d.Role); err != nil {
		return "", fmt.Errorf("%s was not told %s is %s's now: %w", d.Role, t.ID, t.Role, err)
	}

	if !s.has(d.Role) {
		return "", nil
	}

	// Past a full queue too, as a drop is.
	line, _ := s.trackLine(d.Role, MovedLine(t, s.By))
	s.enqueue(d.Role, line, Facts{From: "zmina", Task: t.ID})
	s.log(d.Role, "queued", "", line)

	return d.Role, nil
}

// MovedLine is the line that tells the seat that had task t that it is another role's now, given by by.
func MovedLine(t task.Task, by string) string {
	line := "[zmina] " + t.ID + " is " + t.Role + "'s now"
	if by != "" {
		line += ", given by " + by
	}

	return line + ". Stop work on it at a safe point, commit nothing more and leave its worktree as it is: " + t.Role +
		" works there. zmina task done and task result on it are refused from you."
}

// DroppedLine is the line that tells the seat holding task t that t was dropped: who dropped it and why, what to do now, and
// that a reopen hands it again.
func DroppedLine(t task.Task) string {
	by, why := "", ""
	if c := t.Closed; c != nil {
		by, why = c.By, c.Note
	}

	line := "[zmina] " + t.ID + " is dropped"
	if by != "" {
		line += " by " + by
	}

	if why != "" {
		line += ": " + why
	}

	return line + ". Stop work on it at a safe point and leave its worktree as it is; zmina task done and task result on it " +
		"are refused. If it should go on, the owner reopens it (zmina task set " + t.ID + " open) and it is handed to you again."
}
