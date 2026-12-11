package pass

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/txt"
)

// Home's side of what the crew's other nodes hand it: the lines (Homed), the hand-backs (TakeBack, counted by Handle), and
// the refusals home sends back, as this node keeps them for its pass (MarkRefused).

// back is a stand-in's hand-back as home keeps it, in backs.json: At is when home took it, by home's own clock, and the
// counts are home's from then (the owner's questions for a day, the ladder's steps for its window, the cost on that day).
type back struct {
	ID    string                    `json:"id"`
	Node  string                    `json:"node"`
	At    time.Time                 `json:"at"`
	Owner int                       `json:"owner,omitempty"`
	Cost  float64                   `json:"cost,omitempty"`
	Steps map[string]map[string]int `json:"steps,omitempty"`
}

// backStepsMax is the most ladder steps one hand-back counts: a ladder is a few steps a seat.
const backStepsMax = 300

func backsPath(dir string) string { return filepath.Join(dir, "backs.json") }

func loadBacks(dir string) []back {
	var bs []back
	if raw, err := os.ReadFile(backsPath(dir)); err == nil {
		_ = json.Unmarshal(raw, &bs)
	}

	return bs
}

// Caps are what a hand-back may count at most on home: the owner's questions a day and the day's budget of its dispatcher.
type Caps struct {
	Owner  int
	Budget float64
}

// TakeBack keeps a hand-back node sent home, in dir (the home pass's), once by its id: false when it was taken before. Its
// counts are clamped to what home's own day could hold (caps, backStepsMax), and only the ladder's ops count. The caller
// holds the crew's state lock, which every taker of a mesh body for the crew holds; the pass only reads it.
func TakeBack(dir, node string, b mesh.HandBack, caps Caps, now time.Time) (bool, error) {
	bs := loadBacks(dir)
	if slices.ContainsFunc(bs, func(x back) bool { return x.ID == b.ID }) {
		return false, nil
	}

	if caps.Owner <= 0 {
		caps.Owner = OwnerMax
	}

	if caps.Budget <= 0 {
		caps.Budget = DefaultBudget
	}

	k := back{ID: b.ID, Node: node, At: now, Owner: min(max(b.Owner, 0), caps.Owner), Cost: min(max(b.Cost, 0), caps.Budget),
		Steps: map[string]map[string]int{}}

	left := backStepsMax

	for _, seat := range slices.Sorted(func(yield func(string) bool) {
		for s := range b.Steps {
			if !yield(s) {
				return
			}
		}
	}) {
		for _, op := range []string{OpTell, OpRestart, OpReassign} {
			if n := min(max(b.Steps[seat][op], 0), left); n > 0 {
				if k.Steps[seat] == nil {
					k.Steps[seat] = map[string]int{}
				}

				k.Steps[seat][op] = n
				left -= n
			}
		}
	}

	bs = slices.DeleteFunc(bs, func(x back) bool { return now.Sub(x.At) > 48*time.Hour })
	bs = append(bs, k)

	return true, writeJSON(dir, backsPath(dir), bs)
}

func writeJSON(dir, path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}

	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(path, raw, 0o600)
}

// backSteps are the hand-backs' counts as steps of the ladder at the time home took them: the owner's questions under
// ownerKey, each seat's steps under the seat. TakeBack bounded every count.
func backSteps(bs []back) map[string][]Step {
	out := map[string][]Step{}

	for _, b := range bs {
		for range min(b.Owner, OwnerMax*50) {
			out[ownerKey] = append(out[ownerKey], Step{Op: OpOwner, At: b.At})
		}

		for seat, ops := range b.Steps {
			for op, n := range ops {
				for range min(n, backStepsMax) {
					out[seat] = append(out[seat], Step{Op: op, At: b.At})
				}
			}
		}
	}

	return out
}

// backCost is what the hand-backs home took on day (its own date) cost.
func backCost(bs []back, day string) float64 {
	total := 0.0

	for _, b := range bs {
		if b.At.Format("2006-01-02") == day {
			total += b.Cost
		}
	}

	return total
}

// HomeNote is one line home notes for its dispatcher from what a node of the crew handed it.
type HomeNote struct {
	From, Text string
	Info       bool
}

// Homed are a line node handed home as notes for home's dispatcher: each part of a [zmina] line under its source on that
// node, whatever node the body names (dev@beta, zmina@beta, remote gamma/web@beta: never one of home's own sources), any
// other line under zmina@<node>.
func Homed(line, node string) []HomeNote {
	rest, ok := strings.CutPrefix(strings.TrimSpace(line), "[zmina] ")
	if !ok {
		return []HomeNote{{From: "zmina@" + node, Text: strings.TrimSpace(line)}}
	}

	var out []HomeNote

	for _, raw := range splitParts(ackTailRe.ReplaceAllString(rest, "")) {
		p, ok := parsePart(raw)
		if !ok {
			out = append(out, HomeNote{From: "zmina@" + node, Text: raw})

			continue
		}

		base, _, _ := strings.Cut(p.Source, "@")
		from := cmp(strings.TrimSpace(base), "zmina") + "@" + node

		if p.Remote {
			from = "remote " + from
		}

		text := p.Text
		if p.URL != "" {
			text += " " + p.URL
		}

		out = append(out, HomeNote{From: from, Text: text, Info: p.Info})
	}

	return out
}

// BackLine is the info line home's dispatcher gets of a hand-back.
func BackLine(node string, b mesh.HandBack) string {
	n := len(b.Done) + b.More
	line := fmt.Sprintf("%s stood in while home was out of reach (%s, its clock): %d %s, %d owner %s, $%.3f", node, b.Span,
		n, txt.Plural(n, "step", "steps"), b.Owner, txt.Plural(b.Owner, "question", "questions"), b.Cost)

	if len(b.Done) > 0 {
		line += ": " + strings.Join(b.Done, "; ")
		if b.More > 0 {
			line += fmt.Sprintf("; and %d more", b.More)
		}
	}

	return line
}

// refusal is a body this node sent home that home refused: its envelope's id, why, and when this node heard it.
type refusal struct {
	Why string    `json:"why"`
	At  time.Time `json:"at"`
}

func refusedPath(dir string) string { return filepath.Join(dir, "refused.json") }

// MarkRefused keeps, in dir (this node's pass's), that home refused the dispatch body env, and why: the pass then acts on
// what it held itself. The caller holds the crew's state lock.
func MarkRefused(dir, env, why string, now time.Time) error {
	m := map[string]refusal{}
	if raw, err := os.ReadFile(refusedPath(dir)); err == nil {
		_ = json.Unmarshal(raw, &m)
	}

	for k, r := range m {
		if now.Sub(r.At) > 48*time.Hour {
			delete(m, k)
		}
	}

	m[env] = refusal{Why: clipBytes(cmp(strings.TrimSpace(why), "refused"), whyMax), At: now}

	return writeJSON(dir, refusedPath(dir), m)
}

// Refused is a refusal dir keeps: why, and when this node heard it.
type Refused struct {
	Why string
	At  time.Time
}

// RefusedIn are the refusals dir keeps (MarkRefused), by envelope.
func RefusedIn(dir string) map[string]Refused {
	m := map[string]refusal{}
	if raw, err := os.ReadFile(refusedPath(dir)); err == nil {
		_ = json.Unmarshal(raw, &m)
	}

	out := make(map[string]Refused, len(m))
	for env, r := range m {
		out[env] = Refused(r)
	}

	return out
}
