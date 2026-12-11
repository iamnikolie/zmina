package pass

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/plain"
)

// Window is how long the steps taken about one role count toward its ladder: a stall longer than this starts again
// from the first step.
const Window = 4 * time.Hour

// OwnerMax is how many questions the pass may put to the owner a day.
const OwnerMax = 4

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
}

// String is the result as the seat's console shows it.
func (r Result) String() string {
	var b strings.Builder

	fmt.Fprintf(&b, "\n%s ─ batch\n%s\n", r.At.Format("15:04:05"), indent(clip(r.Batch, 1200)))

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

// Handle answers one batch: it reads the crew, asks the model, does what it may of what the model asked, and acks the
// batch's lines. A batch the budget cannot pay for goes to the owner's todo as it came, once a day at most, and is
// acked too: the lines say again what still stands.
func Handle(ctx context.Context, o Options, text string) (res Result) {
	now := o.now()
	res = Result{At: now, Batch: text}

	body := dropRecovery(text)
	ids := IDs(text)

	defer func() {
		if len(ids) > 0 {
			if _, err := o.Zmina(ctx, append([]string{"ack"}, ids...)...); err == nil {
				res.Acked = ids
			} else if res.Err == nil {
				res.Err = fmt.Errorf("ack: %w", err)
			}
		}
	}()

	if strings.TrimSpace(body) == "" || InfoOnly(body) {
		return res
	}

	ledger := plain.Ledger{Path: filepath.Join(o.Dir, "spend.json")}
	day := now.Format("2006-01-02")

	rungs := loadRungs(o.Dir)
	rungs.prune(now)

	if ledger.Spent(day)+RunBudget > o.Budget {
		// Not acked: the shift says the lines again (renotify), and the owner hears once a day that they wait.
		ids = nil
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

	snap := Snapshot(ctx, o.Zmina, body)
	if len(snap.Roles) == 0 {
		// The crew could not be read: no run on nothing, and the lines wait for the next try.
		ids = nil
		res.Err = fmt.Errorf("the crew could not be read: %s", firstLine(snap.Seats))

		return res
	}
	prompt := Prompt(o.Role, body, snap, rungs.allowed(snap.Roles, now), OwnerMax-rungs.count(ownerKey, OpOwner, now, 24*time.Hour))

	var ans Answer

	cost, err := o.Seat(ctx, prompt, Schema, RunBudget, &ans)
	res.Cost = cost
	_ = ledger.Spend(day, cost)

	if o.Log != nil {
		o.Log("pass-cost", fmt.Sprintf("$%.4f %s", cost, clip(ans.Summary, 200)))
	}

	if err != nil {
		// No answer: the lines are not acked, so that the shift says them again (renotify).
		ids = nil
		res.Err = err

		return res
	}

	res.Summary = ans.Summary

	stepped := map[string]bool{}
	tried, failed := 0, 0

	for _, a := range ans.Actions {
		if s := subjectOf(a); s != "" && ladderOp(a.Op) {
			if stepped[s] {
				res.Refused = append(res.Refused, fmt.Sprintf("%s %s: one step about a role in a batch", a.Op, s))

				continue
			}

			stepped[s] = true
		}

		done, why, broke := apply(ctx, o, rungs, snap, a, now)
		if done != "" {
			res.Done = append(res.Done, done)
		}

		if why != "" {
			res.Refused = append(res.Refused, why)
		}

		if done != "" || broke {
			tried++
		}

		if broke {
			failed++
		}
	}

	// Every step the run asked for broke on a zmina command: the lines wait to be said again, not dropped.
	if tried > 0 && failed == tried {
		ids = nil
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
func apply(ctx context.Context, o Options, rungs *Rungs, snap Snap, a Action, now time.Time) (string, string, bool) {
	subject := subjectOf(a)

	// A role of the crew, and not the dispatcher itself: a line to itself would only come back as its next batch.
	known := func(role string) bool { return role != "" && role != o.Role && slices.Contains(snap.Roles, role) }

	switch a.Op {
	case OpNone, "":
		return "", "", false
	case OpTell:
		if !known(a.Role) || strings.TrimSpace(a.Text) == "" {
			return "", fmt.Sprintf("tell %q: no such role, or nothing to say", a.Role), false
		}

		if !rungs.may(subject, OpTell, now) {
			return "", fmt.Sprintf("tell %s: not after two nudges or a restart in %s", a.Role, Window), false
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
			return "", fmt.Sprintf("restart %s: not before a nudge, and once in %s", a.Role, Window), false
		}

		if _, err := o.Zmina(ctx, "restart", a.Role); err != nil {
			return "", fmt.Sprintf("restart %s: %v", a.Role, err), true
		}

		rungs.add(subject, OpRestart, now)

		return fmt.Sprintf("restart %s (%s)", a.Role, a.Why), "", false
	case OpReassign:
		if a.Task == "" || !known(a.Role) || !known(subject) || subject == a.Role {
			return "", fmt.Sprintf("reassign %q from %q to %q: a task, the role that holds it and another role are needed",
				a.Task, subject, a.Role), false
		}

		if !rungs.may(subject, OpReassign, now) {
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
		if rungs.count(ownerKey, OpOwner, now, 24*time.Hour) >= OwnerMax {
			return "", fmt.Sprintf("owner: %d questions today already; %q held", OwnerMax, clip(a.Title, 60)), false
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
			return "", fmt.Sprintf("owner: %v", err), true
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

// prune drops the steps older than a day: the owner's count reads a day, every other a Window.
func (r *Rungs) prune(now time.Time) {
	for k, steps := range r.Steps {
		steps = slices.DeleteFunc(steps, func(s Step) bool { return now.Sub(s.At) > 24*time.Hour })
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

	for _, s := range r.Steps[key] {
		if s.Op == op && now.Sub(s.At) <= within {
			n++
		}
	}

	return n
}

// may says whether a step about a role is allowed now: two nudges, then one restart after a nudge, then one hand-over
// after a restart; past that only the owner.
func (r *Rungs) may(subject, op string, now time.Time) bool {
	tells := r.count(subject, OpTell, now, Window)
	restarts := r.count(subject, OpRestart, now, Window)
	moved := r.count(subject, OpReassign, now, Window)

	switch op {
	case OpTell:
		return tells < 2 && restarts == 0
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

	for _, role := range roles {
		if len(r.Steps[role]) == 0 {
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
