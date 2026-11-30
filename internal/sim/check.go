package sim

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// The invariants, by the names a violation is reported under.
const (
	InvLost         = "no queued line is lost"
	InvTwice        = "none is typed twice"
	InvHolder       = "no open task is left with no holder"
	InvContinuation = "a continuation owed is paid or still owed"
	InvBack         = "the state never goes back"
	InvOnePlace     = "one conversation runs in one place"
)

// dropEvents are the events with which the shift takes a line out of a role's queue on purpose, saying why. A line gone
// with none of them, and not delivered, is lost.
var dropEvents = []string{"go-on-retired", "task-packet-pruned", "dropped", "expired", "withdrawn", "retired",
	"queue-dropped", "pruned", "acked-queued"}

// checker reads what persists after each step (state.json, tasks/, events.jsonl) and what the world saw delivered, and
// checks the invariants against the world's own truth: the task files as they are without the faults, the processes up,
// the conversations and their turns.
type checker struct {
	e *Engine
	// prev is the last state that read, prevAt the world's time then.
	prev   *shift.State
	prevAt time.Time
	// evOff is how far events.jsonl was read.
	evOff int64
	// delivered counts the lines that carry an ack id, by role, conversation and text: one is delivered once.
	delivered map[string]int
	// goOn counts the go-on lines queued (events) and delivered, by role.
	goOnQueued, goOnTyped map[string]int
	// acked are the S-ids once waiting for an ack and since let go: none comes back.
	acked map[string]bool
	// closed are the tasks the truth saw closed: none opens again by itself.
	closed map[string]bool
	// reopened are the tasks a review's reject reopened (review-reopened), not yet seen open again.
	reopened map[string]bool
	// sids is the conversation each delivery went to, recorded by the world.
	lastTruth map[string]task.Task
}

func newChecker(e *Engine) *checker {
	return &checker{e: e, delivered: map[string]int{}, goOnQueued: map[string]int{}, goOnTyped: map[string]int{},
		acked: map[string]bool{}, closed: map[string]bool{}, reopened: map[string]bool{}, lastTruth: map[string]task.Task{}}
}

func (c *checker) start() {
	if st, err := shift.Read(c.e.cfg.Dir); err == nil {
		c.prev = st
	}
}

func (c *checker) hash() string { return takeSnapshot(c.e.cfg.Dir).hash() }

func (c *checker) tasksDir() string { return filepath.Join(c.e.cfg.Dir, "tasks") }

// truth is every task as its file is without the faults.
func (c *checker) truth() map[string]task.Task {
	out := map[string]task.Task{}

	entries, _ := os.ReadDir(c.tasksDir())
	for _, en := range entries {
		if !strings.HasPrefix(en.Name(), "T-") || !strings.HasSuffix(en.Name(), ".json") {
			continue
		}

		data, ok := c.e.fault.unbroken(filepath.Join(c.tasksDir(), en.Name()))
		if !ok {
			continue
		}

		var t task.Task
		if json.Unmarshal(data, &t) == nil && t.ID != "" {
			out[t.ID] = t
		}
	}

	c.lastTruth = out

	return out
}

// taskFiles are the paths of the task files: of the active tasks, and of all.
func (c *checker) taskFiles() (active, all []string) {
	for _, t := range c.sortedTruth() {
		path := filepath.Join(c.tasksDir(), t.ID+".json")
		all = append(all, path)

		if t.State.Active() {
			active = append(active, path)
		}
	}

	return active, all
}

func (c *checker) activeTasks() ([]task.Task, error) {
	var out []task.Task

	for _, t := range c.sortedTruth() {
		if t.State.Active() && t.Role != "" {
			out = append(out, t)
		}
	}

	return out, nil
}

func (c *checker) sortedTruth() []task.Task {
	m := c.truth()
	out := make([]task.Task, 0, len(m))

	for _, t := range m {
		out = append(out, t)
	}

	slices.SortFunc(out, func(a, b task.Task) int { return byID(a.ID, b.ID) })

	return out
}

// newEvents are the events written since the last step.
func (c *checker) newEvents() []events.Event {
	f, err := os.Open(filepath.Join(c.e.cfg.Dir, "events.jsonl"))
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	if _, err := f.Seek(c.evOff, 0); err != nil {
		return nil
	}

	var out []events.Event

	r := bufio.NewReader(f)

	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			break
		}

		c.evOff += int64(len(line))

		var ev events.Event
		if json.Unmarshal(line, &ev) == nil {
			out = append(out, ev)
		}
	}

	return out
}

// after checks a step.
func (c *checker) after(n int, st Step) *Violation {
	evs := c.newEvents()
	truth := c.truth()

	for _, ev := range evs {
		if ev.Event == "go-on" || ev.Event == "go-on-renewed" {
			c.goOnQueued[ev.Role]++
		}

		if ev.Event == "review-reopened" {
			c.reopened[ev.Task] = true
		}
	}

	if v := c.twice(st); v != "" {
		return &Violation{Step: n, Invariant: InvTwice, What: v}
	}

	if v := c.holders(truth); v != "" {
		return &Violation{Step: n, Invariant: InvHolder, What: v}
	}

	if v := c.onePlace(); v != "" {
		return &Violation{Step: n, Invariant: InvOnePlace, What: v}
	}

	cur, err := shift.Read(c.e.cfg.Dir)
	if err != nil {
		// A state that does not read (a fault cut it): nothing to compare until it reads again.
		return nil
	}

	prev, since := c.prev, c.prevAt
	c.prev, c.prevAt = cur, st.At

	if prev == nil {
		return nil
	}

	if v := c.lost(prev, cur, st, evs, since); v != "" {
		return &Violation{Step: n, Invariant: InvLost, What: v}
	}

	if v := c.continuation(prev, cur, st, evs, truth); v != "" {
		return &Violation{Step: n, Invariant: InvContinuation, What: v}
	}

	if v := c.back(prev, cur, truth); v != "" {
		return &Violation{Step: n, Invariant: InvBack, What: v}
	}

	return nil
}

// twice: a line that carries an ack id reaches one conversation once (a line said again says so, `still pending since`;
// one given back after its conversation ended goes to another); zmina's go-on line is delivered once for each time it was
// queued.
func (c *checker) twice(st Step) string {
	for _, d := range st.Typed {
		line := untag(d.Text)

		if strings.HasPrefix(line, "[zmina] go on: ") {
			c.goOnTyped[d.Role]++
			if c.goOnTyped[d.Role] > c.goOnQueued[d.Role] {
				return fmt.Sprintf("%s: the go-on line was typed %d times and queued %d: %q", d.Role, c.goOnTyped[d.Role],
					c.goOnQueued[d.Role], clip(line))
			}

			continue
		}

		if !strings.Contains(line, "(zmina S-") || strings.Contains(line, "still pending since") {
			continue
		}

		key := d.Role + "\x00" + d.Sid + "\x00" + line
		if c.delivered[key]++; c.delivered[key] > 1 {
			return fmt.Sprintf("%s: %q reached conversation %s %d times", d.Role, clip(line), d.Sid, c.delivered[key])
		}
	}

	return ""
}

// holders: an active task names a role of the crew.
func (c *checker) holders(truth map[string]task.Task) string {
	for _, t := range c.sortedTruthOf(truth) {
		if !t.State.Active() {
			continue
		}

		base, _, _ := strings.Cut(t.Role, "#")
		if t.Role == "" || c.e.seats[base] == nil && base != c.e.cfg.Dispatcher {
			return fmt.Sprintf("%s is %s and held by %q, no role of the crew", t.ID, t.State, t.Role)
		}
	}

	return ""
}

// onePlace: no two processes run one conversation (two claudes on one transcript write it in turn, and a line for it
// reaches either).
func (c *checker) onePlace() string {
	runs := map[string]string{}

	for _, name := range sortedKeys(c.e.world.panes) {
		p := c.e.world.panes[name]
		if !p.up {
			continue
		}

		if other, ok := runs[p.sid]; ok {
			return fmt.Sprintf("%s and %s both run conversation %s", other, name, p.sid)
		}

		runs[p.sid] = name
	}

	return ""
}

func (c *checker) sortedTruthOf(m map[string]task.Task) []task.Task {
	out := make([]task.Task, 0, len(m))
	for _, t := range m {
		out = append(out, t)
	}

	slices.SortFunc(out, func(a, b task.Task) int { return byID(a.ID, b.ID) })

	return out
}

// queued is a role's queue: the lines waiting and the failed ones.
func queued(rs *shift.RoleState) []string {
	out := slices.Clone(rs.Inbox)
	for _, f := range rs.Failed {
		out = append(out, f.Line)
	}

	return out
}

// lost: a line that left a role's queue was delivered to it, or taken out with an event that says why.
func (c *checker) lost(prev, cur *shift.State, st Step, evs []events.Event, since time.Time) string {
	for _, name := range sortedKeys(prev.Roles) {
		now, ok := cur.Roles[name]
		if !ok {
			// The role's state was archived (gone from the crew file): its queue with it, on purpose.
			continue
		}

		left := slices.Clone(queued(now))

		for _, line := range queued(prev.Roles[name]) {
			if i := slices.Index(left, line); i >= 0 {
				left = slices.Delete(left, i, i+1)

				continue
			}

			if delivered(st, name, line) || dropped(evs, name) || superseded(line, queued(now), st, name) ||
				c.closedOnCard(name, line, since) {
				continue
			}

			return fmt.Sprintf("%s: %q left the queue undelivered, with no event or card that says why", name, clip(line))
		}
	}

	return ""
}

// closedOnCard: the line's delivery card, its newest of the same words, was closed as dropped or failed since, saying why (a
// line taken out of a queue by trimInbox says so only there).
func (c *checker) closedOnCard(role, line string, since time.Time) bool {
	id := shift.CardID(role, line)
	cards := shift.ReadCards(crew.Layout{Dir: c.e.cfg.Dir}, role)

	for i := len(cards) - 1; i >= 0; i-- {
		if cards[i].ID != id {
			continue
		}

		cl := cards[i].Closed

		return cl != nil && (cl.How == shift.ClosedDropped || cl.How == shift.ClosedFailed) && cl.Why != "" && !cl.At.Before(since)
	}

	return false
}

// packetOf is the task a handoff packet's locator line is for ("" for any other line).
func packetOf(line string) string {
	rest, ok := strings.CutPrefix(line, "[zmina T-")
	if !ok {
		return ""
	}

	n, _, ok := strings.Cut(rest, "] Read handoff packet ")
	if !ok {
		return ""
	}

	return "T-" + n
}

// superseded: a task's packet locator replaced by a newer packet of the same task (a fresh start hands the task out
// anew), queued or delivered in the step.
func superseded(line string, now []string, st Step, role string) bool {
	id := packetOf(line)
	if id == "" {
		return false
	}

	if slices.ContainsFunc(now, func(l string) bool { return l != line && packetOf(l) == id }) {
		return true
	}

	return slices.ContainsFunc(st.Typed, func(d Delivery) bool { return d.Role == role && packetOf(untag(d.Text)) == id })
}

func delivered(st Step, role, line string) bool {
	head := []rune(flat(line))
	if len(head) > 80 {
		head = head[:80]
	}

	for _, d := range st.Typed {
		if d.Role == role && strings.Contains(flat(untag(d.Text)), string(head)) {
			return true
		}
	}

	return false
}

func dropped(evs []events.Event, role string) bool {
	return slices.ContainsFunc(evs, func(ev events.Event) bool {
		return ev.Role == role && slices.Contains(dropEvents, ev.Event)
	})
}

// owed is the go-on a role is owed as the state keeps it: the debt not yet queued, or the line in its queue.
func owed(rs *shift.RoleState) bool {
	if rs.GoOnDue != nil {
		return true
	}

	return slices.ContainsFunc(queued(rs), func(l string) bool { return strings.HasPrefix(l, "[zmina] go on: ") })
}

// continuation: a go-on owed (the debt, or the line queued) ends delivered, or on what the world establishes: the role
// down or going down, another conversation, a turn ended since, none of its tasks open on the role. Gone otherwise is the
// continuation lost. The same for the tracking of a go-on delivered (stalled): it ends with the dispatcher told, or on
// what the world establishes.
func (c *checker) continuation(prev, cur *shift.State, st Step, evs []events.Event, truth map[string]task.Task) string {
	w := c.e.world

	for _, name := range sortedKeys(prev.Roles) {
		was, now := prev.Roles[name], cur.Roles[name]
		if now == nil {
			continue
		}

		sid, up := w.up(name)
		going := !now.Downing.IsZero() || !now.Releasing.IsZero() || !was.Downing.IsZero() || !was.Releasing.IsZero()

		holds := func(ids []string) []string {
			var open []string

			for _, t := range c.sortedTruthOf(truth) {
				if t.State.Active() && t.Role == name && (ids == nil || slices.Contains(ids, t.ID)) {
					open = append(open, t.ID)
				}
			}

			return open
		}

		typedGoOn := slices.ContainsFunc(st.Typed, func(d Delivery) bool {
			return d.Role == name && strings.HasPrefix(untag(d.Text), "[zmina] go on: ")
		})

		if owed(was) && !owed(now) && !typedGoOn {
			session, since, why := "", time.Time{}, ""

			var ids []string

			if d := was.GoOnDue; d != nil {
				session, since, why = d.Session, d.Since, d.Why
			} else if g := was.GoOn; g != nil {
				session, since, why, ids = g.Session, g.At, g.Why, g.Tasks
			}

			if session == "" {
				session = sid
			}

			open := holds(ids)

			switch {
			case !up || going, session != sid, w.turnsAfter(sid, since) > 0, len(open) == 0:
			default:
				return fmt.Sprintf("%s: the go-on it was owed (%s) is gone, undelivered, while it is up in the same conversation %s, "+
					"no turn ended since %s and %s is open on it; events: %s", name, why, sid, since.Format(time.TimeOnly),
					strings.Join(open, ", "), eventList(evs, name))
			}
		}

		// The tracking of a go-on delivered: the dispatcher is told when it sat (stalled).
		if g := was.GoOn; g != nil && !owed(was) && now.GoOn == nil {
			stalled := slices.ContainsFunc(evs, func(ev events.Event) bool { return ev.Role == name && ev.Event == "stalled" })
			open := holds(g.Tasks)
			turns := w.turnsAfter(sid, g.At)

			switch {
			case stalled, !up || going, g.Session != "" && g.Session != sid, len(open) == 0, turns >= 2,
				!g.Turn.IsZero() && w.turnsAfter(sid, g.Turn) > 0:
			default:
				return fmt.Sprintf("%s: zmina stopped following the go-on line it delivered (%s) while it is up in the same "+
					"conversation %s, %d turns ended since and %s is open on it; events: %s", name, g.Why, sid, turns,
					strings.Join(open, ", "), eventList(evs, name))
			}
		}
	}

	return ""
}

// back: the ack numbers and the beat's time never go back, an ack let go never comes back, a closed task does not open
// by itself (a review's reject reopens it, with a review-reopened event).
func (c *checker) back(prev, cur *shift.State, truth map[string]task.Task) string {
	switch {
	case cur.AckSeq < prev.AckSeq:
		return fmt.Sprintf("ack_seq went from %d back to %d", prev.AckSeq, cur.AckSeq)
	case cur.LastTick.Before(prev.LastTick):
		return fmt.Sprintf("last_tick went from %s back to %s", prev.LastTick.Format(time.DateTime), cur.LastTick.Format(time.DateTime))
	}

	for id := range prev.Acks {
		if _, ok := cur.Acks[id]; !ok {
			c.acked[id] = true
		}
	}

	for _, id := range sortedKeys(cur.Acks) {
		if c.acked[id] {
			return fmt.Sprintf("%s was let go and waits for its ack again", id)
		}
	}

	for _, t := range c.sortedTruthOf(truth) {
		switch {
		case !t.State.Active():
			c.closed[t.ID] = true
		case c.closed[t.ID] && c.reopened[t.ID]:
			// A review rejected it: zmina reopened it, on purpose, and said so.
			delete(c.closed, t.ID)
			delete(c.reopened, t.ID)
		case c.closed[t.ID]:
			return fmt.Sprintf("%s was closed and is %s again", t.ID, t.State)
		}
	}

	return ""
}

func eventList(evs []events.Event, role string) string {
	var out []string

	for _, ev := range evs {
		if ev.Role == role {
			out = append(out, ev.Event+" "+clip(ev.Detail))
		}
	}

	if len(out) == 0 {
		return "none"
	}

	return strings.Join(out, "; ")
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}

	slices.Sort(out)

	return out
}

func flat(s string) string { return strings.Join(strings.Fields(s), " ") }

func clip(s string) string {
	s = flat(s)
	if r := []rune(s); len(r) > 140 {
		return string(r[:140]) + "…"
	}

	return s
}

// byID orders task ids by their number.
func byID(a, b string) int {
	n := func(id string) int {
		v, _ := strconv.Atoi(strings.TrimPrefix(id, "T-"))

		return v
	}

	return cmp.Compare(n(a), n(b))
}
