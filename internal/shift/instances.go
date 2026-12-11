package shift

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/task"
)

// instanced reports whether the crew file gives the role of name (an instance's base) the instances: key.
func (s *Shift) instanced(name string) bool {
	base, _, _ := SplitInstance(name)
	r, ok := s.Crew.Roles[base]

	return ok && r.Instances > 0
}

// IsUp reports whether the seat's claude runs now; a probe that fails counts as not running.
func (s *Shift) IsUp(name string) bool { return s.has(s.Crew.Canonical(name)) }

// InstancesOf is how many seats the crew file gives a role, the role itself counted: 1 for a role without instances: and for the
// dispatcher, which has no copies. name is the role or one of its copies.
func (s *Shift) InstancesOf(name string) int {
	base, _, _ := SplitInstance(s.Crew.Canonical(name))

	r, ok := s.Crew.Roles[base]
	if !ok || r.Instances < 1 || base == s.Crew.Dispatcher {
		return 1
	}

	return min(r.Instances, crew.MaxInstance)
}

// CopyName is the seat of copy n of a role: the role itself for 1, role#n above it.
func CopyName(role string, n int) string {
	if n <= 1 {
		return role
	}

	return role + "#" + strconv.Itoa(n)
}

// NextCopy is the seat one more session of a role starts: the lowest copy number from 1 to instances whose seat is not up (copy 1 is
// the role itself). With none free, seat is empty and why says so in plain words.
func NextCopy(role string, instances int, up func(seat string) bool) (seat, why string) {
	instances = max(1, min(instances, crew.MaxInstance))

	for n := 1; n <= instances; n++ {
		if name := CopyName(role, n); !up(name) {
			return name, ""
		}
	}

	if instances == 1 {
		return "", role + " is already up"
	}

	return "", fmt.Sprintf("all %d copies of %s are up", instances, role)
}

// Spent is every seat of a role with instances: that is up and holds no active task handed to this session, but has closed
// one since it started, or holds one queued at it (a task reopened while it ran another conversation), by name, with that
// task: the newest closed, else the one queued. Its conversation is no place for that task or the next, so the beat puts
// it down (downSpent), and work given to it meanwhile is only queued (it holds the task, not handed): it starts in a session
// of its own once the seat is down (startNext). Nil for a crew with no such role up.
func (s *Shift) Spent() map[string]string {
	return s.spent(func() ([]task.Task, error) { return s.Tasks.All() })
}

// spent is Spent from the ledger read gives: nil when it gives an error.
func (s *Shift) spent(read func() ([]task.Task, error)) map[string]string {
	if s.Tasks == nil {
		return nil
	}

	since := map[string]time.Time{}
	conv := map[string]string{}

	for name, rs := range s.State.Roles {
		if rs.Up && !rs.Started.IsZero() && s.instanced(name) {
			since[name], conv[name] = rs.Started, rs.LastSession
		}
	}

	if len(since) == 0 {
		return nil
	}

	all, err := read()
	if err != nil {
		return nil
	}

	handed := map[string]bool{}
	queued := map[string]string{}
	closed := map[string]string{}
	at := map[string]time.Time{}

	for _, t := range all {
		started, ok := since[t.Role]
		if !ok {
			continue
		}

		if t.State.Active() {
			if onThisSession(t, started, conv[t.Role]) {
				handed[t.Role] = true
			} else if t.State == task.Open && queued[t.Role] == "" {
				queued[t.Role] = t.ID
			}

			continue
		}

		end := t.Updated
		if t.Closed != nil {
			end = t.Closed.At
		}

		if !end.Before(started) && !end.Before(at[t.Role]) {
			closed[t.Role], at[t.Role] = t.ID, end
		}
	}

	out := map[string]string{}

	for name := range since {
		if handed[name] {
			continue
		}

		if id := cmp.Or(closed[name], queued[name]); id != "" {
			out[name] = id
		}
	}

	return out
}

// onThisSession reports whether task t, held by an instance that started at started on the conversation conv, is this
// session's: handed to it since it started, or its conversation is the task's own (resumed on it).
func onThisSession(t task.Task, started time.Time, conv string) bool {
	if d := t.Delivery; d != nil && d.Role == t.Role && (!d.QueuedAt.Before(started) || conv != "" && d.Session == conv) {
		return true
	}

	return conv != "" && slices.ContainsFunc(t.Conversations, func(c task.Conversation) bool { return c.Session == conv })
}

// downSpent puts down a spent seat (Spent: id is the task it closed) once it sits at its empty input line with nothing queued
// for it and no terminal attached, with no idle wait: its next task goes to a fresh instance, never into this conversation.
// The down is zmina's own, so the seat is not held: a task given to it later starts it again. It returns a line for the log.
func (s *Shift) downSpent(name string, r *crew.Role, id string, now time.Time) string {
	rs := s.State.Role(name)

	if id == "" || r.Instances == 0 || !rs.Up || len(rs.Inbox) > 0 || !rs.RestartAsked.IsZero() || !rs.Downing.IsZero() ||
		!rs.Releasing.IsZero() || !s.ready(name, now) || !s.landed(name, now) {
		return ""
	}

	if draft, _, ok, err := s.Tmux.Input(name); err != nil || !ok || draft != "" {
		return ""
	}

	if attached, err := s.Tmux.Attached(name); err != nil || attached {
		return ""
	}

	if _, err := s.BeginDown(name, DownOptions{}); err != nil {
		return name + ": down after " + id + ": " + err.Error()
	}

	rs.Held = false
	s.Released = append(s.Released, name)
	rs.Pending = &PendingDown{Kind: pendingRelease, Claim: rs.Downing}

	why := "down after " + id + ": its next task goes to a fresh instance (instances: " + strconv.Itoa(r.Instances) + ")"
	if s.holds(name, id) {
		why = "down to start " + id + ", queued at it, in a session of its own (instances: " + strconv.Itoa(r.Instances) + ")"
	}
	s.log(name, "instance-down", id, why)

	return name + ": " + why
}

// keepsInstance reports whether an instance that ended keeps its state: one of a role with instances: that still holds an
// active task, so that the beat starts it again on it (wantedUp) and zmina ls shows it down holding it. Any other instance
// is forgotten once down.
func (s *Shift) keepsInstance(name string) bool {
	if s.Tasks == nil || !s.instanced(name) {
		return false
	}

	for _, t := range s.Tasks.Active() {
		if t.Role == name {
			return true
		}
	}

	return false
}

// sessionTask is the one task of those an instance holds (all) that its session works: the one handed to it last (the one it
// was working), else the open one of the most valuable class, the oldest of it, queued at it while it was busy. The rest wait for sessions of their own: no packet,
// no delivery.
func sessionTask(name string, all []task.Task) (task.Task, bool) {
	var (
		handed task.Task
		at     time.Time
		open   []task.Task
	)

	for _, t := range all {
		if d := t.Delivery; d != nil && d.Role == name && (handed.ID == "" || d.QueuedAt.After(at)) {
			handed, at = t, d.QueuedAt
		}

		if t.State == task.Open {
			open = append(open, t)
		}
	}

	if handed.ID != "" {
		return handed, true
	}

	if len(open) == 0 {
		return task.Task{}, false
	}

	// The most valuable class first, then the oldest.
	slices.SortStableFunc(open, func(a, b task.Task) int {
		return cmp.Or(a.ClassOf().Rank()-b.ClassOf().Rank(), a.Created.Compare(b.Created))
	})

	return open[0], true
}

// handedBefore reports, for an instance that is up, whether a task's delivery to it is older than a hand-out of a task its
// session was handed and has closed since (ledger, onThisSession): its session moved on from that delivery, and the task,
// reopened for it, waits for a session of its own. A closed hand-out of another conversation, before this start, is history
// the session never had: it pushes out no task, so a session resumed on an older task's conversation keeps that task, and
// the active task is asked neither its conversation nor when it was handed, so it keeps it after a clear too.
func (s *Shift) handedBefore(name string, ledger []task.Task) func(task.Task) bool {
	var last time.Time

	rs := s.State.Role(name)

	for _, t := range ledger {
		if d := t.Delivery; d != nil && t.Role == name && d.Role == name && !t.State.Active() && d.QueuedAt.After(last) &&
			onThisSession(t, rs.Started, rs.LastSession) {
			last = d.QueuedAt
		}
	}

	return func(t task.Task) bool {
		return rs.Up && t.Delivery != nil && t.Delivery.Role == name && t.Delivery.QueuedAt.Before(last)
	}
}

// nextTask is the task an instance that is down starts on: the one its session holds (sessionTask), when it is open.
func (s *Shift) nextTask(name string) (task.Task, bool) {
	held := s.heldTasks(name)
	if len(held) == 0 || held[0].State != task.Open {
		return task.Task{}, false
	}

	return held[0], true
}

// startTask starts the instance name on task t with start (s.start or upFor), in the task's worktree and on its conversation
// (TaskStart: a fresh one for a task never worked), and hands it the task: one task to a session.
func (s *Shift) startTask(name string, t task.Task, start func(string, UpOptions) error) (how string, err error) {
	if t.Worktree != "" && !dirExists(t.Worktree) {
		return "", errors.New("its worktree " + t.Worktree + " is gone")
	}

	opts, how, err := s.TaskStart(name, t, false, false)
	if err == nil {
		err = start(name, opts)
	}

	if err != nil {
		return "", err
	}

	if _, err := s.HandTask(name, t); err != nil {
		return how, fmt.Errorf("started, %s not handed: %w", t.ID, err)
	}

	return how, nil
}

// startNext starts an instance that went down after its task on the next task queued at it (nextTask), with reconcile: assign.
// Without the key, or with something in the way (StartBlock), it stays down holding the task: reconcile: restart starts it on a
// later beat, and the dispatcher is told of a task it has not taken with the command that starts it (unstarted). It returns a
// line for the log, "" when it did nothing.
func (s *Shift) startNext(name string) string {
	if !s.Crew.Reconcile.Assign || !s.instanced(name) {
		return ""
	}

	t, ok := s.nextTask(name)
	if !ok {
		return ""
	}

	if why := s.StartBlock(name, s.Now()); why != "" {
		return name + ": holds " + t.ID + ", not started on it: " + why
	}

	how, err := s.startTask(name, t, s.upFor)
	if err != nil {
		s.log(name, "instance-next", t.ID, startReason(err))

		return name + ": " + t.ID + ": " + startReason(err)
	}

	s.log(name, "instance-next", t.ID, "a fresh instance on "+t.ID+" ("+how+")")

	return name + ": started on " + t.ID + ", queued at it (" + how + ")"
}

// holds reports whether the role holds the active task of id.
func (s *Shift) holds(name, id string) bool {
	return slices.ContainsFunc(s.allHeld(name), func(t task.Task) bool { return t.ID == id })
}

// QueuedTask is an open task queued at an instance of a role with instances: behind another task that instance holds, and
// since when it waits there: its creation, or its last change of state (a reopen) when later.
type QueuedTask struct {
	Task     task.Task
	Instance string
	Since    time.Time
}

// Queued is every open task queued at a busy instance of the role base (one with instances:): an instance that holds more
// than one active task works one in its session (sessionTask) and the rest wait for sessions of their own, each Since it came
// to its instance. The most valuable class first (task.Class), the oldest first within it.
func (s *Shift) Queued(base string) []QueuedTask {
	if r, ok := s.Crew.Roles[base]; !ok || r.Instances == 0 || s.Tasks == nil {
		return nil
	}

	held := map[string][]task.Task{}

	for _, t := range s.Tasks.Active() {
		if b, _, _ := SplitInstance(t.Role); b == base {
			held[t.Role] = append(held[t.Role], t)
		}
	}

	var out []QueuedTask

	for name, all := range held {
		if len(all) < 2 {
			continue
		}

		session := s.sessionHeld(name, all, nil)

		for _, t := range all {
			if t.State != task.Open || slices.ContainsFunc(session, func(x task.Task) bool { return x.ID == t.ID }) {
				continue
			}

			// It waits at this instance since it came to it: made, its state last changed, or handed to this instance (a task
			// moved here from another role waits since then, not since it was made).
			since := t.Created
			if t.StateAt.After(since) {
				since = t.StateAt
			}

			if d := t.Delivery; d != nil && d.Role == t.Role && d.QueuedAt.After(since) {
				since = d.QueuedAt
			}

			out = append(out, QueuedTask{Task: t, Instance: name, Since: since})
		}
	}

	slices.SortFunc(out, func(a, b QueuedTask) int {
		return cmp.Or(a.Task.ClassOf().Rank()-b.Task.ClassOf().Rank(), a.Since.Compare(b.Since), cmp.Compare(a.Task.ID, b.Task.ID))
	})

	return out
}
