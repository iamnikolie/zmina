package pass

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/events"
)

// RecordedAction reads the fixed prefix of a successful pass-step. Never look
// for a role or task in a model explanation or a message body.
func RecordedAction(detail string) (Action, bool) {
	source, text, ok := strings.Cut(detail, ": ")
	if !ok || source != "model" && !strings.HasPrefix(source, "order ") {
		return Action{}, false
	}
	op, rest, ok := strings.Cut(text, " ")
	if !ok {
		return Action{}, false
	}
	a := Action{Op: op}
	switch op {
	case OpTell:
		a.Role, _, ok = strings.Cut(rest, ":")
		ok = ok && a.Role != "" && !strings.ContainsAny(a.Role, " \n")
	case OpRestart:
		a.Role, _, ok = strings.Cut(rest, " ")
		ok = ok && a.Role != ""
	case OpReassign:
		f := strings.Fields(rest)
		if len(f) < 5 || f[1] != "from" || f[3] != "to" {
			return Action{}, false
		}
		a.Task, a.Subject, a.Role = f[0], f[2], f[4]
	case OpTask, OpOwner:
	default:
		ok = false
	}
	return a, ok
}

// Decisions describes simulated orders, independent of the model's decisions.
type Decisions struct {
	Steps      map[string]int `json:"steps"`
	Orders     map[string]int `json:"orders"`
	Refused    int            `json:"refused"`
	Suppressed int            `json:"suppressed"`
	SeenOnly   int            `json:"seen_only"`
	NeedsModel int            `json:"needs_model"`
}

type ReplayReport struct {
	From      time.Time      `json:"from"`
	To        time.Time      `json:"to"`
	Batches   int            `json:"batches"`
	WithParts int            `json:"with_parts"`
	Recorded  map[string]int `json:"recorded_steps"`
	Unparsed  int            `json:"unparsed_steps"`
	Current   Decisions      `json:"current"`
	Candidate *Decisions     `json:"candidate,omitempty"`
	Changed   int            `json:"changed_batches"`
}

type orderReplay struct {
	rules   Rules
	counts  Decisions
	onces   Onces
	rungs   Rungs
	options Options
}

func replayOrders(r Rules, dispatcher string) *orderReplay {
	x := &orderReplay{rules: r, onces: Onces{}, counts: Decisions{Steps: map[string]int{}, Orders: map[string]int{}}}
	x.rungs.Steps = map[string][]Step{}
	x.rungs.limit(r.Dispatch)
	// apply validates the real command and ladder against an in-memory sink.
	// No model, registry, socket, shell, log or disk callback is installed.
	x.options = Options{Role: dispatcher, Zmina: func(context.Context, ...string) (string, error) { return "simulated", nil }}
	return x
}

// Replay compares current and proposed standing orders over the same local
// told events. Observed pass-step totals cover the same interval. Legacy log
// lines have no batch join key, so individual action deltas are only between
// the two simulations. Historical model replies are never invented.
func Replay(evs []events.Event, dispatcher string, base Rules, proposal *Rules, from, to time.Time) ReplayReport {
	report := ReplayReport{From: from, To: to, Recorded: map[string]int{}}
	current := replayOrders(base, dispatcher)
	var candidate *orderReplay
	if proposal != nil {
		candidate = replayOrders(*proposal, dispatcher)
	}
	sorted := slices.Clone(evs)
	slices.SortStableFunc(sorted, func(a, b events.Event) int { return a.TS.Compare(b.TS) })
	for _, e := range sorted {
		if e.Role != dispatcher || !e.TS.Before(to) || e.TS.Before(from.Add(-onceKeep)) {
			continue
		}
		count := !e.TS.Before(from)
		if e.Event == "pass-step" && count {
			if step, ok := RecordedAction(e.Detail); ok {
				report.Recorded[step.Op]++
			} else {
				report.Unparsed++
			}
		}
		if e.Event != "told" {
			continue
		}
		body := dropRecovery(e.Detail)
		if strings.TrimSpace(body) == "" {
			continue
		}
		parts := Parts(body)
		if count {
			report.Batches++
			if len(parts) > 0 {
				report.WithParts++
			}
		}
		before := current.batch(body, parts, e.TS, count)
		if candidate != nil {
			after := candidate.batch(body, parts, e.TS, count)
			if count && !slices.Equal(before, after) {
				report.Changed++
			}
		}
	}
	report.Current = current.counts
	if candidate != nil {
		report.Candidate = &candidate.counts
	}
	return report
}

// Return ephemeral action signatures for comparing batches. They never
// appear in the report, as step text may contain the whole incoming signal.
func (r *orderReplay) batch(body string, parts []Part, at time.Time, count bool) []string {
	for k, t := range r.onces {
		if at.Sub(t) > onceKeep {
			delete(r.onces, k)
		}
	}
	r.rungs.prune(at)
	taken, rest := r.rules.Orders(parts, r.onces, at)
	if len(taken) > 0 {
		body = remaining(body, rest)
	}
	stepped := map[string]bool{}
	var decisions []string
	for _, t := range taken {
		if count {
			r.counts.Orders[t.Order.ID]++
		}
		result := "seen"
		switch {
		case t.Again:
			result = "once"
			if count {
				r.counts.Suppressed++
			}
		case !t.Step:
			if count {
				r.counts.SeenOnly++
			}
		default:
			if r.step(t.Action, stepped, at) {
				result = "step"
				if count {
					r.counts.Steps[t.Action.Op]++
				}
				if k := onceKey(t.Order, t.Part, r.rules.fields(t.Part), at); k != "" {
					r.onces[k] = at
				}
			} else {
				result = "refused"
				if count {
					r.counts.Refused++
				}
			}
		}
		if count {
			signature, _ := json.Marshal([]any{result, t.Action, t.Order.ID})
			decisions = append(decisions, string(signature))
		}
	}
	if count && strings.TrimSpace(body) != "" && !InfoOnly(body) {
		decisions = append(decisions, "model")
		r.counts.NeedsModel++
	}
	return decisions
}

func (r *orderReplay) step(a Action, stepped map[string]bool, at time.Time) bool {
	if seat := subjectOf(a); seat != "" && ladderOp(a.Op) {
		if stepped[seat] {
			return false
		}
		stepped[seat] = true
	}
	known := func(name string) bool { return name != "" && name != r.options.Role && r.rules.isRole(name) }
	done, _, _ := apply(context.Background(), r.options, &r.rungs, Snap{Roles: r.rules.Roles}, a, at, known)
	return done != ""
}
