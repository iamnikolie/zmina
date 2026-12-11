package pass

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/txt"
)

// One dispatcher for an organization. A crew of an organization whose declaration names a home node the crew runs a
// dispatcher on has one active dispatcher, there: each crew its own, on home, by its own crew file's rules (a crew's
// orders, notes, routes, limits and ledger are its own; the organization has no rules of its own to act by). Every other
// node of the crew hands what its dispatcher seat takes to home over the mesh (mesh.KindDispatch) and acts on none of it.
// A node that has not reached home for Takeover stands in: it acts on what it holds by the same rules, on the seats placed
// on it only, and when home answers again it hands back what it did. Home acts on a seat placed on another node only by
// what zmina carries there (a line, a task); a restart or a hand-over of a task there is not carried, and is refused.

// Modes of a crew's dispatch on this node.
const (
	// ModeOwn is a dispatcher of its own on its node, as before: a crew in no organization, an organization whose home
	// runs no dispatcher of this crew, a crew on one node, a dispatcher that is no pass.
	ModeOwn = ""
	// ModeHome is this node is home: its dispatcher is the active one for the crew on every node.
	ModeHome = "home"
	// ModeMember is home is another node and was reached within Takeover: what is for dispatch goes there.
	ModeMember = "member"
	// ModeStandby is home was not reached for Takeover: this node acts on its own seats until home answers.
	ModeStandby = "standby"
)

// Takeover is how long a node goes without reaching home before its dispatcher stands in: from its last exchange with
// home that went through, not from one failed send.
const Takeover = 5 * time.Minute

// Stand is how this node stands in its crew's dispatch. Reached is this node's last exchange with home as its own
// address book has it (its own clock); Since, standing in, is when it began (Reached + Takeover), zero when home was
// never reached. No clock of another node is read.
type Stand struct {
	Mode       string
	Node, Home string
	Reached    time.Time
	Since      time.Time
}

// StandOf is how a crew stands on this node: key is the crew's name as the declaration lists it, d its organization's
// declaration (nil: none held), reached when this node last exchanged with d's home.
func StandOf(c *crew.Crew, key string, d *org.Declaration, reached, now time.Time) Stand {
	if c == nil || d == nil || c.Org == "" || d.Name != c.Org || !c.Spread() || !c.Runs() {
		return Stand{}
	}

	if r := c.Roles[c.Dispatcher]; r == nil || !r.IsPass() {
		return Stand{}
	}

	if !d.Binds(key, d.Home) || !slices.Contains(c.DispatcherNodes(), d.Home) {
		return Stand{}
	}

	st := Stand{Node: c.Here, Home: d.Home, Reached: reached}

	switch {
	case c.Here == d.Home:
		st.Mode = ModeHome
	case !reached.IsZero() && now.Sub(reached) < Takeover:
		st.Mode = ModeMember
	default:
		st.Mode = ModeStandby
		if !reached.IsZero() {
			st.Since = reached.Add(Takeover)
		}
	}

	return st
}

// Line says which node dispatches now, for zmina ls and the dispatcher's page; "" for a dispatcher of its own.
func (s Stand) Line(loc *time.Location) string {
	switch s.Mode {
	case ModeHome, ModeMember:
		return "home " + s.Home
	case ModeStandby:
		if s.Since.IsZero() {
			return fmt.Sprintf("standing in on %s, home %s never reached", s.Node, s.Home)
		}

		return fmt.Sprintf("standing in on %s since %s, home unreachable", s.Node, s.Since.In(loc).Format("15:04"))
	}

	return ""
}

// Org is the pass's way to its organization's home (cmd: the crew file, the declaration, the node's mesh).
type Org interface {
	// Stand is how the crew stands on this node now.
	Stand() Stand
	// Send queues p for home's dispatcher under key and tries to hand it over now. The same key queued again is the same
	// envelope: home takes it once.
	Send(ctx context.Context, key string, p mesh.Dispatch) error
	// Waits reports whether what was sent under key still waits in this node's outbox.
	Waits(key string) bool
	// Reclaim takes what was sent under key back out of the outbox, so that no later round hands it over: true when it
	// was there, false when it had left (home holds it), an error when that cannot be told now (a sync is under way).
	Reclaim(key string) (bool, error)
}

func (o *Options) stand() Stand {
	if o.Org == nil {
		return Stand{}
	}

	return o.Org.Stand()
}

// carry is what the pass of a node that is not home keeps for home, in carry.json: the batches it took and has not seen
// leave for home, the stand-in under way, the hand-backs that wait to leave, and the ack ids it took (against a line said
// again). Only the pass writes it.
type carry struct {
	Held []held               `json:"held,omitempty"`
	Open *standIn             `json:"open,omitempty"`
	Sent []standIn            `json:"sent,omitempty"`
	Seen map[string]time.Time `json:"seen,omitempty"`
	// After is when a batch held here that could not be answered (Result.Retry) is tried again.
	After time.Time `json:"after,omitzero"`
}

// held is one batch taken for home: its lines, and whether it is queued for home under Key.
type held struct {
	Key   string   `json:"key"`
	Lines []string `json:"lines"`
	Sent  bool     `json:"sent,omitempty"`
}

// standIn is what a node did while it stood in for home: told home with the hand-back. Left are the lines for home: the
// steps about a seat on another node it could not take.
type standIn struct {
	ID    string              `json:"id"`
	Since time.Time           `json:"since"`
	Until time.Time           `json:"until,omitzero"`
	Owner int                 `json:"owner,omitempty"`
	Cost  float64             `json:"cost,omitempty"`
	Steps map[string][]string `json:"steps,omitempty"`
	Done  []string            `json:"done,omitempty"`
	Left  []string            `json:"left,omitempty"`
	Key   string              `json:"key,omitempty"`
}

func carryPath(dir string) string { return filepath.Join(dir, "carry.json") }

func loadCarry(dir string) *carry {
	c := &carry{}
	if raw, err := os.ReadFile(carryPath(dir)); err == nil {
		_ = json.Unmarshal(raw, c)
	}

	return c
}

func (c *carry) save(dir string) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}

	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(carryPath(dir), raw, 0o600)
}

// busy says whether the carry has anything to do.
func (c *carry) busy() bool { return len(c.Held) > 0 || c.Open != nil || len(c.Sent) > 0 }

// retryAfter is how long a held batch that could not be answered waits before it is tried again: no model run every beat
// while the model, the crew or the budget is not there.
const retryAfter = 5 * time.Minute

// chunkBytes is how much of a batch's text goes in one body: well under the smallest body an older peer takes.
const chunkBytes = 3000

// newKey is a fresh key to send under.
func newKey(prefix string, now time.Time) string {
	var b [6]byte
	_, _ = rand.Read(b[:])

	return prefix + "-" + now.UTC().Format("20060102T150405") + "-" + hex.EncodeToString(b[:])
}

// Hold takes a batch for home: its lines kept in carry.json, then its ids acked, so the shift does not say them again. A
// batch said again whose ids were all taken already is acked and dropped. The lines are then home's, or, past Takeover,
// this node's to act on (Carry): kept until one of them took them, never both.
func Hold(ctx context.Context, o Options, text string) error {
	now := o.now()
	c := loadCarry(o.Dir)
	ids := IDs(text)

	fresh := slices.ContainsFunc(ids, func(id string) bool { _, ok := c.Seen[id]; return !ok })
	if len(ids) == 0 || fresh {
		var lines []string

		for l := range strings.SplitSeq(dropRecovery(text), "\n") {
			if l = strings.TrimSpace(ackTailRe.ReplaceAllString(l, "")); l != "" {
				lines = append(lines, clipBytes(l, chunkBytes))
			}
		}

		for len(lines) > 0 {
			n, size := 0, 0
			for n < len(lines) && n < mesh.DispatchLinesMax && (n == 0 || size+len(lines[n]) <= chunkBytes) {
				size += len(lines[n])
				n++
			}

			c.Held = append(c.Held, held{Key: newKey("b", now), Lines: lines[:n]})
			lines = lines[n:]
		}

		if c.Seen == nil {
			c.Seen = map[string]time.Time{}
		}

		for id, at := range c.Seen {
			if now.Sub(at) > 48*time.Hour {
				delete(c.Seen, id)
			}
		}

		for _, id := range ids {
			c.Seen[id] = now
		}

		if err := c.save(o.Dir); err != nil {
			return fmt.Errorf("the batch could not be kept for home (its lines come again): %w", err)
		}
	}

	if len(ids) > 0 {
		if _, err := o.Zmina(ctx, append([]string{"ack"}, ids...)...); err != nil {
			return fmt.Errorf("kept for home, not acked (said again, it is taken once): %w", err)
		}
	}

	return nil
}

// Carry is the pass's beat for its organization: on a node that reaches home it sends home a hand-back owed and the
// batches it holds, and lets go of what left; standing in, it takes back what still waits for home and acts on what it
// holds, by the same rules, on its own seats only; on home, or a node whose crew dispatches on its own again, it acts on
// what it still holds as on any batch.
func Carry(ctx context.Context, o Options) []Result {
	if o.Org == nil {
		return nil
	}

	c := loadCarry(o.Dir)
	if !c.busy() {
		return nil
	}

	st := o.Org.Stand()
	now := o.now()

	var out []Result

	note := func(r Result) { out = append(out, r) }
	save := func() bool {
		if err := c.save(o.Dir); err != nil {
			note(Result{At: now, Err: fmt.Errorf("carry.json: %w", err)})

			return false
		}

		return true
	}

	switch st.Mode {
	case ModeMember:
		c.Sent = slices.DeleteFunc(c.Sent, func(s standIn) bool { return !o.Org.Waits(s.Key) })

		if b := c.Open; b != nil {
			if b.Key == "" {
				b.Key, b.Until = newKey("back", now), now
				if !save() {
					return out
				}
			}

			if err := o.Org.Send(ctx, b.Key, b.payload(st)); err != nil {
				note(Result{At: now, Err: fmt.Errorf("hand-back to %s: %w", st.Home, err)})

				return out
			}

			c.Sent = append(c.Sent, *b)
			c.Open = nil

			if !save() {
				return out
			}

			note(Result{At: now, Summary: fmt.Sprintf("handed back to home %s: %d %s while it stood in, %d owner %s, $%.3f",
				st.Home, len(b.Done), txt.Plural(len(b.Done), "step", "steps"), b.Owner, txt.Plural(b.Owner, "question", "questions"), b.Cost)})
		}

		for i := range c.Held {
			h := &c.Held[i]
			if h.Sent {
				continue
			}

			if err := o.Org.Send(ctx, h.Key, mesh.Dispatch{Lines: h.Lines}); err != nil {
				note(Result{At: now, Err: fmt.Errorf("for home %s: %w", st.Home, err)})

				break
			}

			h.Sent = true

			if !save() {
				return out
			}

			note(Result{At: now, Batch: strings.Join(h.Lines, "\n"), Summary: "for home " + st.Home + ": its dispatcher acts on it"})
		}

		c.Held = slices.DeleteFunc(c.Held, func(h held) bool { return h.Sent && !o.Org.Waits(h.Key) })
		save()
	case ModeStandby:
		if c.Open == nil {
			c.Open = &standIn{ID: newKey(st.Node, now), Since: cmpTime(st.Since, now)}
			if !save() {
				return out
			}
		}

		for len(c.Held) > 0 && !now.Before(c.After) {
			h := c.Held[0]

			if h.Sent {
				back, err := o.Org.Reclaim(h.Key)
				if err != nil {
					break
				}

				if !back {
					// It left before home went out of reach: home holds it, and acts on it.
					c.Held = c.Held[1:]
					if !save() {
						return out
					}

					continue
				}

				c.Held[0].Sent = false
				if !save() {
					return out
				}
			}

			res := Handle(ctx, o, strings.Join(h.Lines, "\n"))
			c.Open.add(res, st.Node)
			note(res)

			if res.Retry {
				c.After = now.Add(retryAfter)
			} else {
				c.Held = c.Held[1:]
			}

			if !save() || res.Retry {
				return out
			}
		}
	default:
		// This node is home now, or its crew dispatches on its own: what it holds is its own to act on, as any batch. What
		// was queued for the old home stays queued there; a stand-in has no home to hand back to.
		c.Open = nil
		c.Sent = slices.DeleteFunc(c.Sent, func(s standIn) bool { return !o.Org.Waits(s.Key) })

		for len(c.Held) > 0 && !now.Before(c.After) {
			h := c.Held[0]
			if h.Sent {
				if !o.Org.Waits(h.Key) {
					c.Held = c.Held[1:]

					continue
				}

				break
			}

			res := Handle(ctx, o, strings.Join(h.Lines, "\n"))
			note(res)

			if res.Retry {
				c.After = now.Add(retryAfter)

				break
			}

			c.Held = c.Held[1:]

			if !save() {
				return out
			}
		}

		save()
	}

	return out
}

// add counts one batch the stand-in acted on: its cost, its owner's questions, its ladder steps (named as home names
// them, role@node), its steps, and the lines it left for home.
func (s *standIn) add(r Result, node string) {
	s.Cost += r.Cost
	s.Owner += r.Owner

	for _, st := range r.Steps {
		seat := st[0]
		if !strings.Contains(seat, "@") {
			seat += "@" + node
		}

		if s.Steps == nil {
			s.Steps = map[string][]string{}
		}

		s.Steps[seat] = append(s.Steps[seat], st[1])
	}

	s.Done = append(s.Done, r.Done...)
	s.Left = append(s.Left, r.Deferred...)
}

// payload is the hand-back as it goes to home.
func (s standIn) payload(st Stand) mesh.Dispatch {
	until := cmpTime(s.Until, s.Since)
	b := &mesh.HandBack{ID: s.ID, Span: s.Since.Local().Format("15:04") + "–" + until.Local().Format("15:04"), Owner: s.Owner,
		Cost: s.Cost, Steps: s.Steps, Done: lastN(s.Done, 40)}

	var lines []string
	for _, l := range lastN(s.Left, mesh.DispatchLinesMax) {
		lines = append(lines, clipBytes(l, chunkBytes))
	}

	return mesh.Dispatch{Lines: lines, Back: b}
}

// back is a stand-in's hand-back as home keeps it, in backs.json: At is when home took it, by home's own clock, and the
// counts are home's from then (the owner's questions for a day, the ladder's steps for its window, the cost on that day).
type back struct {
	ID    string              `json:"id"`
	Node  string              `json:"node"`
	At    time.Time           `json:"at"`
	Owner int                 `json:"owner,omitempty"`
	Cost  float64             `json:"cost,omitempty"`
	Steps map[string][]string `json:"steps,omitempty"`
}

func backsPath(dir string) string { return filepath.Join(dir, "backs.json") }

func loadBacks(dir string) []back {
	var bs []back
	if raw, err := os.ReadFile(backsPath(dir)); err == nil {
		_ = json.Unmarshal(raw, &bs)
	}

	return bs
}

// TakeBack keeps a hand-back node sent home, in dir (the home pass's), once by its id: false when it was taken before.
// The caller holds the crew's state lock, which every taker of a mesh body for the crew holds; the pass only reads it.
func TakeBack(dir, node string, b mesh.HandBack, now time.Time) (bool, error) {
	bs := loadBacks(dir)
	if slices.ContainsFunc(bs, func(x back) bool { return x.ID == b.ID }) {
		return false, nil
	}

	bs = slices.DeleteFunc(bs, func(x back) bool { return now.Sub(x.At) > 48*time.Hour })
	bs = append(bs, back{ID: b.ID, Node: node, At: now, Owner: b.Owner, Cost: b.Cost, Steps: b.Steps})

	raw, err := json.Marshal(bs)
	if err != nil {
		return false, err
	}

	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}

	return true, fsx.WriteFile(backsPath(dir), raw, 0o600)
}

// backSteps are the hand-backs' counts as steps of the ladder at the time home took them: the owner's questions under
// ownerKey, each seat's steps under the seat.
func backSteps(bs []back) map[string][]Step {
	out := map[string][]Step{}

	for _, b := range bs {
		for range b.Owner {
			out[ownerKey] = append(out[ownerKey], Step{Op: OpOwner, At: b.At})
		}

		for seat, ops := range b.Steps {
			for _, op := range ops {
				out[seat] = append(out[seat], Step{Op: op, At: b.At})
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
// node (dev@beta, zmina@beta; a line from another crew keeps its own), any other line under the node.
func Homed(line, node string) []HomeNote {
	rest, ok := strings.CutPrefix(strings.TrimSpace(line), "[zmina] ")
	if !ok {
		return []HomeNote{{From: node, Text: strings.TrimSpace(line)}}
	}

	var out []HomeNote

	for _, raw := range splitParts(ackTailRe.ReplaceAllString(rest, "")) {
		p, ok := parsePart(raw)
		if !ok {
			out = append(out, HomeNote{From: node, Text: raw})

			continue
		}

		from := p.Source
		switch {
		case p.Remote:
			from = "remote " + from
		case !strings.Contains(from, "@"):
			from += "@" + node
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
	line := fmt.Sprintf("%s stood in while home was out of reach (%s, its clock): %d %s, %d owner %s, $%.3f", node, b.Span,
		len(b.Done), txt.Plural(len(b.Done), "step", "steps"), b.Owner, txt.Plural(b.Owner, "question", "questions"), b.Cost)
	if len(b.Done) > 0 {
		line += ": " + strings.Join(b.Done, "; ")
	}

	return line
}

func cmpTime(t, def time.Time) time.Time {
	if t.IsZero() {
		return def
	}

	return t
}

func lastN(s []string, n int) []string {
	if len(s) > n {
		return s[len(s)-n:]
	}

	return s
}

// clipBytes is s cut to at most n bytes, between characters.
func clipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}

	cut := n - len("…")
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}

	return s[:cut] + "…"
}
