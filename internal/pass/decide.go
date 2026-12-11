package pass

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/plain"
	"github.com/iamnikolie/zmina/internal/word"
)

// Window is how long the steps taken about one role count toward its ladder when the crew file says nothing (dispatch:
// limits: window): a stall longer than this starts again from the first step.
const Window = crew.DefaultDispatchWindow

// OwnerMax is how many questions the pass may put to the owner a day when the crew file says nothing.
const OwnerMax = crew.DefaultOwnerQuestions

// Ops are what a run may ask the pass to do.
const (
	OpTell     = "tell"     // a line to a role, queued for when it can take it: a nudge, an answer, a go-on
	OpRestart  = "restart"  // end and start a role on its resume policy
	OpReassign = "reassign" // hand a task to another role
	OpTask     = "task"     // file a task, the routes picking the role, or a role named
	OpOwner    = "owner"    // put a question to the owner
	OpNone     = "none"
)

// Action is one thing a run asks for.
type Action struct {
	Op string `json:"op"`
	// Role is who the line, the restart or the new task goes to; for reassign the role the task goes to.
	Role string `json:"role"`
	// Subject is the role a step is about: the one told, restarted, or the one a reassigned task is taken from.
	Subject string `json:"subject"`
	Task    string `json:"task"`
	Text    string `json:"text"`
	Title   string `json:"title"`
	Project string `json:"project"`
	Kind    string `json:"kind"`
	Why     string `json:"why"`
	// Options, Rec and Decide are an owner question's: the answers he can pick, the one recommended (one of them), and
	// whether it is a decide (cannot be taken back: it reaches him at once and is never taken by default).
	Options []string `json:"options"`
	Rec     string   `json:"rec"`
	Decide  bool     `json:"decide"`
}

// Answer is a run's whole answer.
type Answer struct {
	Summary string   `json:"summary"`
	Actions []Action `json:"actions"`
}

// Schema is the answer's JSON schema.
const Schema = `{"type":"object","additionalProperties":false,"required":["summary","actions"],"properties":{` +
	`"summary":{"type":"string"},` +
	`"actions":{"type":"array","maxItems":12,"items":{"type":"object","additionalProperties":false,"required":["op","why"],"properties":{` +
	`"op":{"type":"string","enum":["tell","restart","reassign","task","owner","none"]},` +
	`"role":{"type":"string"},"subject":{"type":"string"},"task":{"type":"string"},"text":{"type":"string"},` +
	`"title":{"type":"string"},"project":{"type":"string"},"kind":{"type":"string"},"why":{"type":"string"},` +
	`"options":{"type":"array","maxItems":4,"items":{"type":"string"}},"rec":{"type":"string"},"decide":{"type":"boolean"}}}}}}`

// Result is what one batch came to.
type Result struct {
	At      time.Time
	Batch   string
	Summary string
	Done    []string
	Refused []string
	Acked   []string
	Cost    float64
	Err     error
	// Retry says the batch was not answered and is to be given again (it is not acked): no run, a crew that did not read,
	// the day's budget spent, every step broken.
	Retry bool
	// Owner is how many questions it put to the owner; Steps the ladder's steps it took, a seat and an op each; Deferred
	// the lines it left for home, standing in: the steps about a seat on another node it could not take.
	Owner    int
	Steps    [][2]string
	Deferred []string
}

// String is the result as the seat's console shows it.
func (r Result) String() string {
	var b strings.Builder

	if r.Batch != "" {
		fmt.Fprintf(&b, "\n%s ─ batch\n%s\n", r.At.Format("15:04:05"), indent(clip(r.Batch, 1200)))
	} else {
		fmt.Fprintf(&b, "\n%s ─ home\n", r.At.Format("15:04:05"))
	}

	if r.Summary != "" {
		fmt.Fprintf(&b, "  = %s\n", r.Summary)
	}

	for _, d := range r.Done {
		fmt.Fprintf(&b, "  ✓ %s\n", d)
	}

	for _, d := range r.Refused {
		fmt.Fprintf(&b, "  ✗ %s\n", d)
	}

	if len(r.Acked) > 0 {
		fmt.Fprintf(&b, "  acked %s\n", strings.Join(r.Acked, " "))
	}

	if r.Err != nil {
		fmt.Fprintf(&b, "  ! %v\n", r.Err)
	}

	fmt.Fprintf(&b, "  $%.3f\n", r.Cost)

	return b.String()
}

// Said is the run in one line, for the role's status line: its account, else what stopped it, else that nothing came of it.
func (r Result) Said() string {
	switch {
	case r.Summary != "":
		return strings.Join(strings.Fields(r.Summary), " ")
	case r.Err != nil:
		return "the run failed: " + strings.Join(strings.Fields(r.Err.Error()), " ")
	}

	return ""
}

// ackIDs are the S-ids a batch's lines wait for their ack under.
var ackIDs = regexp.MustCompile(`\(zmina (S-\d+(?:[ ,]+S-\d+)*)`)

// IDs are the ids a batch asks to be acked.
func IDs(text string) []string {
	var ids []string

	for _, m := range ackIDs.FindAllStringSubmatch(text, -1) {
		for _, id := range regexp.MustCompile(`S-\d+`).FindAllString(m[1], -1) {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}

	return ids
}

// Handle answers one batch: the crew's standing orders (dispatch: orders) take the lines they name first, in code; for
// the rest it reads the crew, asks the model, does what it may of what the model asked, and acks the batch's lines.
// Each step is logged with who decided it, an order or the model. A batch the budget cannot pay for goes to the owner's todo as it came, once a day at most, and is
// acked too: the lines say again what still stands.
func Handle(ctx context.Context, o Options, text string) Result {
	return handle(ctx, o, text, o.stand())
}

// handle is Handle where this node stands as st: decided once by its caller (Run, Carry), never read again on the way.
func handle(ctx context.Context, o Options, text string, st Stand) (res Result) {
	now := o.now()
	res = Result{At: now, Batch: text}

	body := dropRecovery(text)
	ids := IDs(text)

	// retry leaves the batch unanswered: its lines are not acked, so that they are given again.
	retry := func() {
		ids = nil
		res.Retry = true
	}

	defer func() {
		if len(ids) > 0 {
			if _, err := o.Zmina(ctx, append([]string{"ack"}, ids...)...); err == nil {
				res.Acked = ids
			} else if res.Err == nil {
				res.Err = fmt.Errorf("ack: %w", err)
			}
		}
	}()

	if strings.TrimSpace(body) == "" {
		return res
	}

	// A node whose crew's home acts, or that cannot tell now where it stands, acts on nothing and acks nothing: its lines
	// come again, to be held for home (Hold) or acted on once the stand is known.
	if st.Mode == ModeMember || st.Mode == ModeUnknown {
		retry()
		res.Err = fmt.Errorf("not acted on here now (%s): its lines come again", cmp(st.Why, "home "+st.Home+" acts"))

		return res
	}

	var rules Rules
	if o.Rules != nil {
		rules = o.Rules()
	}

	rungs := loadRungs(o.Dir)
	rungs.limit(rules.Dispatch)
	rungs.prune(now)

	// What the nodes that stood in for home did meanwhile counts here, from when home took it.
	backs := loadBacks(o.Dir)
	rungs.back = backSteps(backs)

	stepped := map[string]bool{}
	tried, failed := 0, 0

	// step does one action, the orders' or the model's, within the ladder and one step about a role a batch, and says
	// who decided it in the crew's log. A step the node's place in its organization does not allow is refused before
	// anything else (left says it is one for home).
	step := func(a Action, by string, snap Snap) (ok, left bool) {
		if st.Mode != ModeOwn {
			a.Role, a.Subject = rules.seat(a.Role), rules.seat(a.Subject)

			if why, left := placeRefusal(st, rules, a, knows(o, snap, rules, st)); why != "" {
				res.Refused = append(res.Refused, by+why)

				return false, left
			}
		}

		if s := subjectOf(a); s != "" && ladderOp(a.Op) {
			if stepped[s] {
				res.Refused = append(res.Refused, fmt.Sprintf("%s %s: one step about a role in a batch", a.Op, s))

				return false, false
			}

			stepped[s] = true
		}

		done, why, broke := apply(ctx, o, rungs, snap, a, now, knows(o, snap, rules, st))
		if done != "" {
			res.Done = append(res.Done, by+done)

			switch {
			case a.Op == OpOwner:
				res.Owner++
			case ladderOp(a.Op):
				res.Steps = append(res.Steps, [2]string{subjectOf(a), a.Op})
			}

			if o.Log != nil {
				o.Log("pass-step", strings.TrimSpace(cmp(by, "model: "))+" "+clip(done, 300))
			}
		}

		if why != "" {
			res.Refused = append(res.Refused, by+why)
		}

		if done != "" || broke {
			tried++
		}

		if broke {
			failed++
		}

		return done != "", false
	}

	// The crew's standing orders take their lines first, in code: no run, no cost, the same step every time.
	var snap Snap

	onces := loadOnces(o.Dir, now)

	if taken, rest := rules.Orders(Parts(body), onces, now); len(taken) > 0 {
		snap = Snapshot(ctx, o.Zmina, body)
		if len(snap.Roles) == 0 {
			retry()
			res.Err = fmt.Errorf("the crew could not be read: %s", firstLine(snap.Seats))

			return res
		}

		for _, t := range taken {
			by := "order " + t.Order.ID + ": "

			switch {
			case t.Again:
				res.Done = append(res.Done, by+"already taken for this one ("+t.Order.Do.OncePer+")")
			case !t.Step:
				res.Done = append(res.Done, by+"seen, nothing to do")
			default:
				ok, left := step(t.Action, by, snap)
				if ok {
					if k := onceKey(t.Order, t.Part, rules.fields(t.Part), now); k != "" {
						onces[k] = now
					}
				}

				// A step for home: the note goes to it as it came, for home's orders to take.
				if left {
					res.Deferred = append(res.Deferred, "[zmina] "+t.Part.Raw)
				}
			}

			// A watch's note an order took is answered: the watch does not say it again. A watch of another node is that
			// node's to answer.
			if slices.Contains(rules.Watches, t.Part.Source) && t.Part.URL != "" && rules.ownNode(t.Part.Node) {
				_, _ = o.Zmina(ctx, "watch", "ack", t.Part.Source, t.Part.URL)
			}
		}

		if err := onces.save(o.Dir); err != nil && res.Err == nil {
			res.Err = err
		}

		body = remaining(body, rest)
	}

	if strings.TrimSpace(body) == "" || InfoOnly(body) {
		if err := rungs.save(o.Dir); err != nil && res.Err == nil {
			res.Err = err
		}

		return res
	}

	ledger := plain.Ledger{Path: filepath.Join(o.Dir, "spend.json")}
	day := now.Format("2006-01-02")

	if ledger.Spent(day)+backCost(backs, day)+RunBudget > o.Budget {
		// Not acked: the shift says the lines again (renotify), and the owner hears once a day that they wait.
		retry()
		res.Err = fmt.Errorf("the day's budget ($%.2f) is spent", o.Budget)

		if rungs.count(budgetKey, OpOwner, now, 24*time.Hour) == 0 {
			if _, err := o.Zmina(ctx, "todo", "add", "--from", o.Role, "--title", "Dispatcher over its budget",
				"--reason", "its lines wait unread until tomorrow, or until budget: on its entry is raised", "--",
				fmt.Sprintf("The dispatcher pass spent its day's budget of $%.2f. The lines it is given wait unanswered "+
					"until the day turns; raise budget: on the dispatcher's entry for more today.", o.Budget)); err == nil {
				rungs.add(budgetKey, OpOwner, now)
				res.Done = append(res.Done, "owner: told the day's budget is spent")
			} else {
				res.Refused = append(res.Refused, "owner: the budget notice: "+err.Error())
			}
		}

		_ = rungs.save(o.Dir)

		return res
	}

	if len(snap.Roles) == 0 {
		snap = Snapshot(ctx, o.Zmina, body)
	}

	if len(snap.Roles) == 0 {
		// The crew could not be read: no run on nothing, and the lines wait for the next try.
		retry()
		res.Err = fmt.Errorf("the crew could not be read: %s", firstLine(snap.Seats))

		return res
	}
	prompt := Prompt(o.Role, body, snap, rungs.allowed(snap.Roles, now),
		rungs.ownerMax()-rungs.count(ownerKey, OpOwner, now, 24*time.Hour), rules.rulesText()+st.prompt(rules))

	var ans Answer

	cost, err := o.Seat(ctx, prompt, Schema, RunBudget, &ans)
	res.Cost = cost
	_ = ledger.Spend(day, cost)

	if o.Log != nil {
		o.Log("pass-cost", fmt.Sprintf("$%.4f %s", cost, clip(ans.Summary, 200)))
	}

	if err != nil {
		// No answer: the lines are not acked, so that the shift says them again (renotify).
		retry()
		res.Err = err

		return res
	}

	res.Summary = ans.Summary

	for _, a := range ans.Actions {
		if _, left := step(a, "", snap); left {
			res.Deferred = append(res.Deferred, fmt.Sprintf("[zmina] zmina@%s: left for home by the stand-in: %s %s: %s (%s)",
				st.Node, a.Op, cmp(a.Role, "--route"), clip(cmp(a.Text, a.Title), 300), clip(a.Why, 120)))
		}
	}

	// Every step the run asked for broke on a zmina command: the lines wait to be said again, not dropped.
	if tried > 0 && failed == tried {
		retry()
	}

	if err := rungs.save(o.Dir); err != nil && res.Err == nil {
		res.Err = err
	}

	return res
}

// InfoOnly says whether a batch only informs: every line zmina's notices line ([zmina] …), every part of it an FYI,
// no id waiting for an ack. Such a batch needs no run.
func InfoOnly(batch string) bool {
	if len(IDs(batch)) > 0 {
		return false
	}

	for l := range strings.SplitSeq(strings.TrimSpace(batch), "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(l), "[zmina] ")
		if !ok {
			return false
		}

		for part := range strings.SplitSeq(rest, " · ") {
			if !strings.HasPrefix(strings.TrimSpace(part), "FYI ") {
				return false
			}
		}
	}

	return true
}

// dropRecovery is a batch without the recovery pointer a Claude dispatcher is given after a clear: the pass has no
// conversation to recover.
func dropRecovery(text string) string {
	var keep []string

	for l := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "[zmina recovery]") {
			continue
		}

		keep = append(keep, l)
	}

	return strings.Join(keep, "\n")
}

// subjectOf is the role a step is about, the one its ladder is kept for: the role told or restarted, the role a
// reassigned task is taken from.
func subjectOf(a Action) string {
	if a.Op == OpReassign {
		return a.Subject
	}

	return a.Role
}

// ladderOp says whether an op is a step of the ladder.
func ladderOp(op string) bool { return op == OpTell || op == OpRestart || op == OpReassign }

// apply does one action within the ladder: it returns what was done, or why it was not, and whether a zmina command
// it ran failed (as against a step refused).
func apply(ctx context.Context, o Options, rungs *Rungs, snap Snap, a Action, now time.Time, known func(string) bool) (string, string, bool) {
	subject := subjectOf(a)

	switch a.Op {
	case OpNone, "":
		return "", "", false
	case OpTell:
		if !known(a.Role) || strings.TrimSpace(a.Text) == "" {
			return "", fmt.Sprintf("tell %q: no such role, or nothing to say", a.Role), false
		}

		if !rungs.may(subject, OpTell, now) {
			return "", fmt.Sprintf("tell %s: not after %d nudges or a restart in %s", a.Role, rungs.nudgesMax(), rungs.win()), false
		}

		if _, err := o.Zmina(ctx, "send", a.Role, "--when-idle", "--", a.Text); err != nil {
			return "", fmt.Sprintf("tell %s: %v", a.Role, err), true
		}

		rungs.add(subject, OpTell, now)

		return fmt.Sprintf("tell %s: %s (%s)", a.Role, clip(a.Text, 200), a.Why), "", false
	case OpRestart:
		if !known(a.Role) {
			return "", fmt.Sprintf("restart %q: no such role, or the dispatcher itself", a.Role), false
		}

		if !rungs.may(subject, OpRestart, now) {
			return "", fmt.Sprintf("restart %s: not before a nudge, and once in %s", a.Role, rungs.win()), false
		}

		if _, err := o.Zmina(ctx, "restart", a.Role); err != nil {
			return "", fmt.Sprintf("restart %s: %v", a.Role, err), true
		}

		rungs.add(subject, OpRestart, now)

		return fmt.Sprintf("restart %s (%s)", a.Role, a.Why), "", false
	case OpReassign:
		// The holder may be the dispatcher itself: a task routed to it is handed to the role that does the work.
		holder := subject == o.Role || known(subject)
		if a.Task == "" || !known(a.Role) || !holder || subject == a.Role {
			return "", fmt.Sprintf("reassign %q from %q to %q: a task, the role that holds it and another role are needed",
				a.Task, subject, a.Role), false
		}

		// A task the dispatcher holds was never the work of a stalled role: it is handed on without the ladder.
		if subject != o.Role && !rungs.may(subject, OpReassign, now) {
			return "", fmt.Sprintf("reassign %s: not before %s was nudged and restarted", a.Task, subject), false
		}

		if _, err := o.Zmina(ctx, "task", "set", a.Task, "--role", a.Role, "--note", "dispatcher pass: "+a.Why); err != nil {
			return "", fmt.Sprintf("reassign %s: %v", a.Task, err), true
		}

		rungs.add(subject, OpReassign, now)

		return fmt.Sprintf("reassign %s from %s to %s (%s)", a.Task, subject, a.Role, a.Why), "", false
	case OpTask:
		if strings.TrimSpace(a.Text) == "" {
			return "", "task: nothing asked", false
		}

		args := []string{"task", "new"}
		if known(a.Role) {
			args = append(args, a.Role)
		} else {
			args = append(args, "--route")
		}

		for _, f := range [][2]string{{"--title", a.Title}, {"--project", a.Project}, {"--kind", a.Kind}} {
			if f[1] != "" {
				args = append(args, f[0], f[1])
			}
		}

		if known(a.Role) && a.Why != "" {
			args = append(args, "--because", a.Why)
		}

		outp, err := o.Zmina(ctx, append(args, "--", a.Text)...)
		if err != nil {
			return "", fmt.Sprintf("task %q: %v", clip(a.Title, 60), err), true
		}

		return fmt.Sprintf("task %s: %s", strings.TrimSpace(firstLine(outp)), clip(a.Title, 120)), "", false
	case OpOwner:
		if rungs.count(ownerKey, OpOwner, now, 24*time.Hour) >= rungs.ownerMax() {
			return "", fmt.Sprintf("owner: %d questions today already; %q held", rungs.ownerMax(), clip(a.Title, 60)), false
		}

		// A question goes with the answers the owner can pick: one he could only answer in words is refused here, before a
		// question of the day is spent on it (todo add refuses it too).
		if len(a.Options) < 2 || (a.Rec != "" && !slices.Contains(a.Options, a.Rec)) {
			return "", fmt.Sprintf("owner: %q needs 2 to 4 options, and rec one of them word for word", clip(a.Title, 60)), false
		}

		args := []string{"todo", "add", "--from", o.Role}
		if a.Title != "" {
			args = append(args, "--title", a.Title)
		}

		if a.Why != "" {
			args = append(args, "--reason", a.Why)
		}

		for _, opt := range a.Options {
			args = append(args, "--option", opt)
		}

		if a.Rec != "" {
			args = append(args, "--rec", a.Rec)
		}

		if a.Decide {
			args = append(args, "--decide")
		}

		if a.Task != "" {
			args = append(args, "--task", a.Task)
		}

		outp, err := o.Zmina(ctx, append(args, "--", a.Text)...)
		if err != nil {
			// A question that repeats the owner's word is refused with it (its own exit code, however long what it said): a step
			// refused, not a command that broke, so the batch is not kept to ask it again.
			var coded interface{ ExitCode() int }

			return "", fmt.Sprintf("owner: %v", err), !errors.As(err, &coded) || coded.ExitCode() != word.RefusedExit
		}

		rungs.add(ownerKey, OpOwner, now)

		return fmt.Sprintf("owner %s: %s", strings.TrimSpace(firstLine(outp)), clip(a.Title, 120)), "", false
	}

	return "", fmt.Sprintf("%q: no such op", a.Op), false
}

// ownerKey is the rungs' key for the owner's questions; budgetKey for the notice that the day's budget is spent, which
// is not one of them.
const (
	ownerKey  = "\x00owner"
	budgetKey = "\x00budget"
)

// Rungs are the steps the pass took about each role in the window, kept between batches: the ladder lives here, not in
// the model.
type Rungs struct {
	Steps map[string][]Step `json:"steps"`

	// The crew file's limits (dispatch: limits), read for each batch: nudges before a restart, questions to the owner
	// a day, the window the steps about a role count in.
	nudges, owner int
	window        time.Duration

	// back are the steps the nodes that stood in for home took meanwhile, at the time home took them: counted with the
	// node's own, never saved with them.
	back map[string][]Step
}

// limit sets the ladder's limits from the crew file's dispatch block (nil: the defaults).
func (r *Rungs) limit(d *crew.Dispatch) {
	r.nudges, r.owner, r.window = d.NudgesMax(), d.OwnerMax(), d.WindowSpan()
}

func (r *Rungs) win() time.Duration {
	if r.window > 0 {
		return r.window
	}

	return Window
}

func (r *Rungs) ownerMax() int {
	if r.owner > 0 {
		return r.owner
	}

	return OwnerMax
}

func (r *Rungs) nudgesMax() int {
	if r.nudges > 0 {
		return r.nudges
	}

	return crew.DefaultDispatchNudges
}

// Step is one step taken.
type Step struct {
	Op string    `json:"op"`
	At time.Time `json:"at"`
}

func rungsPath(dir string) string { return filepath.Join(dir, "rungs.json") }

func loadRungs(dir string) *Rungs {
	r := &Rungs{Steps: map[string][]Step{}}

	if raw, err := os.ReadFile(rungsPath(dir)); err == nil {
		_ = json.Unmarshal(raw, r)
	}

	if r.Steps == nil {
		r.Steps = map[string][]Step{}
	}

	return r
}

func (r *Rungs) save(dir string) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}

	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(rungsPath(dir), raw, 0o600)
}

// prune drops the steps older than a day: the owner's count reads a day, every other a window (at most 48h, so
// the day is kept whole for the owner's count and a longer window reads what is left).
func (r *Rungs) prune(now time.Time) {
	for k, steps := range r.Steps {
		steps = slices.DeleteFunc(steps, func(s Step) bool { return now.Sub(s.At) > 48*time.Hour })
		if len(steps) == 0 {
			delete(r.Steps, k)
		} else {
			r.Steps[k] = steps
		}
	}
}

func (r *Rungs) add(key, op string, now time.Time) {
	r.Steps[key] = append(r.Steps[key], Step{Op: op, At: now})
}

func (r *Rungs) count(key, op string, now time.Time, within time.Duration) int {
	n := 0

	for _, s := range append(slices.Clone(r.Steps[key]), r.back[key]...) {
		if s.Op == op && now.Sub(s.At) <= within {
			n++
		}
	}

	return n
}

// may says whether a step about a role is allowed now: two nudges (dispatch: limits: nudges), then one restart after a nudge, then one hand-over
// after a restart; past that only the owner.
func (r *Rungs) may(subject, op string, now time.Time) bool {
	tells := r.count(subject, OpTell, now, r.win())
	restarts := r.count(subject, OpRestart, now, r.win())
	moved := r.count(subject, OpReassign, now, r.win())

	switch op {
	case OpTell:
		return tells < r.nudgesMax() && restarts == 0
	case OpRestart:
		return tells >= 1 && restarts == 0
	case OpReassign:
		return restarts >= 1 && moved == 0
	}

	return true
}

// allowed is, for each role with a step taken in the window, what it may get now: what the prompt tells the model.
func (r *Rungs) allowed(roles []string, now time.Time) map[string][]string {
	out := map[string][]string{}

	// The seats of other nodes (role@node) the steps name are listed too.
	seats := slices.Clone(roles)
	for _, m := range []map[string][]Step{r.Steps, r.back} {
		for k := range m {
			if strings.Contains(k, "@") && !slices.Contains(seats, k) {
				seats = append(seats, k)
			}
		}
	}

	for _, role := range seats {
		if len(r.Steps[role])+len(r.back[role]) == 0 {
			continue
		}

		var ops []string

		for _, op := range []string{OpTell, OpRestart, OpReassign} {
			if r.may(role, op, now) {
				ops = append(ops, op)
			}
		}

		if len(ops) == 0 {
			ops = []string{OpOwner}
		}

		out[role] = ops
	}

	return out
}

func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}

	return string(r[:n-1]) + "…"
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")

	return l
}

func indent(s string) string { return "  " + strings.ReplaceAll(s, "\n", "\n  ") }
