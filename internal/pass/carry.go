package pass

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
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

// carry is what the pass of a node that is not home keeps, in carry.json: the batches it took (for home, or to act on
// itself), the stand-in under way, the hand-backs that wait to leave, the ack ids it took (against a line said again).
// Only the pass writes it. A line it acked is never dropped from it unless home holds it, this node acted on it, or it went
// to the owner's todo.
type carry struct {
	Held []held               `json:"held,omitempty"`
	Open *standIn             `json:"open,omitempty"`
	Sent []standIn            `json:"sent,omitempty"`
	Seen map[string]time.Time `json:"seen,omitempty"`
	// After is when a batch held here that could not be answered (Result.Retry) is tried again.
	After time.Time `json:"after,omitzero"`
	// Unknown is since when the stand could not be read; zero while it can. UnknownTold: that this node stands in for it
	// was said, once for the while.
	Unknown     time.Time `json:"unknown,omitzero"`
	UnknownTold bool      `json:"unknown_told,omitempty"`
	// Told are the envelopes whose refusal by home this pass took, by when.
	Told map[string]time.Time `json:"told,omitempty"`
	// Aside is the owner's item of the lines set aside, and what of them it does not say yet.
	Aside *aside `json:"aside,omitempty"`
}

// aside is the one item on the owner's todo of the lines this node set aside (pass/set-aside.txt): Item its id, Lines how
// many it holds, Pending how many the item does not say yet, After when telling is tried again after it failed.
type aside struct {
	Item    string    `json:"item,omitempty"`
	Lines   int       `json:"lines"`
	Pending int       `json:"pending,omitempty"`
	After   time.Time `json:"after,omitzero"`
}

// held is one batch: its lines, and whether it is queued for home under Key.
type held struct {
	Key   string   `json:"key"`
	Lines []string `json:"lines"`
	Sent  bool     `json:"sent,omitempty"`
	// Gone is when it was first seen gone from the outbox (home, or a relay, holds it): it is kept goneKeep, for a
	// refusal to come back.
	Gone time.Time `json:"gone,omitzero"`
	// Home marks the steps a stand-in left for home: a node standing in never acts on them.
	Home bool `json:"home,omitempty"`
	// Here marks a batch home refused, Why saying why: this node acts on it itself, on its own seats.
	Here bool   `json:"here,omitempty"`
	Why  string `json:"why,omitempty"`
	// Spill marks one that can go nowhere (home refused a step left for it): it goes to the owner's todo.
	Spill bool `json:"spill,omitempty"`
}

// standIn is what a node did while it stood in for home, told home with the hand-back: its owner's questions, its cost,
// its ladder's steps by seat (role@node) and op, and its last steps in a line each (More: how many more there were).
type standIn struct {
	ID    string                    `json:"id"`
	Since time.Time                 `json:"since"`
	Until time.Time                 `json:"until,omitzero"`
	Owner int                       `json:"owner,omitempty"`
	Cost  float64                   `json:"cost,omitempty"`
	Steps map[string]map[string]int `json:"steps,omitempty"`
	Done  []string                  `json:"done,omitempty"`
	More  int                       `json:"more,omitempty"`
	Key   string                    `json:"key,omitempty"`
	Gone  time.Time                 `json:"gone,omitzero"`
}

// The bounds of carry.json.
const (
	// heldMax is how many batches not yet home's may wait: past it the oldest go to the owner's todo, as one item.
	heldMax = 200
	// goneMax is how many batches that left for home are kept for a refusal to come back, goneKeep for how long at most (a
	// refusal kept here lasts as long); one that comes later is said on the owner's todo, without its lines.
	goneMax  = 200
	goneKeep = 48 * time.Hour
	// sentMax is how many hand-backs are followed until they leave.
	sentMax = 20
	// doneKeep is how many of a stand-in's steps go home in words; the rest are counted (More).
	doneKeep = 20
	// seatsMax is how many seats a stand-in counts ladder steps for: a crew has far fewer.
	seatsMax = mesh.HandBackSeatsMax
	// whyMax is how long a reason from the mesh is said.
	whyMax = 300
	// backBytes is the most a hand-back's JSON takes: well under mesh.BodyMax once it is a body.
	backBytes = 6000
)

// retryAfter is how long a held batch that could not be answered waits before it is tried again: no model run every beat
// while the model, the crew or the budget is not there.
const retryAfter = 5 * time.Minute

// chunkBytes is how much of a batch's text goes in one body: well under the smallest body a peer takes.
const chunkBytes = 3000

func carryPath(dir string) string { return filepath.Join(dir, "carry.json") }

// loadCarry reads carry.json: none is an empty one; one that does not read is an error, never taken for empty (what it
// holds would be written over).
func loadCarry(dir string) (*carry, error) {
	c := &carry{}

	raw, err := os.ReadFile(carryPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}

	if err == nil {
		err = json.Unmarshal(raw, c)
	}

	if err != nil {
		return nil, fmt.Errorf("%s does not read, and holds lines for the dispatcher: %w", carryPath(dir), err)
	}

	return c, nil
}

// CarryErr says why carry.json in dir does not read, nil when it does (or there is none).
func CarryErr(dir string) error {
	_, err := loadCarry(dir)

	return err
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
func (c *carry) busy() bool {
	return len(c.Held) > 0 || c.Open != nil || len(c.Sent) > 0 || (c.Aside != nil && c.Aside.Pending > 0)
}

// newKey is a fresh key to send under.
func newKey(prefix string, now time.Time) string {
	var b [6]byte
	_, _ = rand.Read(b[:])

	return prefix + "-" + now.UTC().Format("20060102T150405") + "-" + hex.EncodeToString(b[:])
}

// chunks are lines in groups that each fit one body.
func chunks(lines []string) [][]string {
	var out [][]string

	for len(lines) > 0 {
		n, size := 0, 0
		for n < len(lines) && n < mesh.DispatchLinesMax && (n == 0 || size+len(lines[n]) <= chunkBytes) {
			size += len(lines[n])
			n++
		}

		out = append(out, lines[:n])
		lines = lines[n:]
	}

	return out
}

// Hold takes a batch for home: its lines kept in carry.json, then its ids acked, so the shift does not say them again. A
// batch said again whose ids were all taken already is acked and dropped. The lines are then home's, or this node's to act
// on (Carry): kept until one of them took them, never both.
func Hold(ctx context.Context, o Options, text string) error {
	now := o.now()

	c, err := loadCarry(o.Dir)
	if err != nil {
		return fmt.Errorf("the batch is not taken (its lines come again): %w", err)
	}

	ids := IDs(text)

	fresh := slices.ContainsFunc(ids, func(id string) bool { _, ok := c.Seen[id]; return !ok })
	if len(ids) == 0 || fresh {
		var lines []string

		for l := range strings.SplitSeq(dropRecovery(text), "\n") {
			if l = strings.TrimSpace(ackTailRe.ReplaceAllString(l, "")); l != "" {
				lines = append(lines, clipBytes(l, chunkBytes))
			}
		}

		for _, part := range chunks(lines) {
			c.Held = append(c.Held, held{Key: newKey("b", now), Lines: part})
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
			return fmt.Errorf("the batch could not be kept (its lines come again): %w", err)
		}
	}

	if len(ids) > 0 {
		if _, err := o.Zmina(ctx, append([]string{"ack"}, ids...)...); err != nil {
			return fmt.Errorf("kept, not acked (said again, it is taken once): %w", err)
		}
	}

	return nil
}

// carrier is one beat of Carry.
type carrier struct {
	ctx context.Context
	o   Options
	c   *carry
	now time.Time
	out []Result
	// broke is set once carry.json could not be written: nothing more is done this beat.
	broke bool
	// last is carry.json as last read or written: a save that would write the same is skipped.
	last []byte
}

func (r *carrier) note(res Result) { r.out = append(r.out, res) }

func (r *carrier) fail(format string, args ...any) {
	r.note(Result{At: r.now, Err: errors.New(clipBytes(fmt.Sprintf(format, args...), whyMax))})
}

func (r *carrier) save() bool {
	if r.broke {
		return false
	}

	raw, _ := json.Marshal(r.c)
	if bytes.Equal(raw, r.last) {
		return true
	}

	if err := r.c.save(r.o.Dir); err != nil {
		r.broke = true
		r.fail("carry.json: %v", err)

		return false
	}

	r.last = raw

	return true
}

// loud says a thing that went wrong with what this node holds for home: on the seat's console and in the crew's log.
func (r *carrier) loud(text string) {
	r.note(Result{At: r.now, Err: errors.New(text)})

	if r.o.Log != nil {
		r.o.Log("pass-carry", text)
	}
}

// Carry is the pass's beat for its organization. On a node that reaches home and that home takes from, it sends home a
// hand-back owed and the batches it holds, and acts itself (on its own seats) on any home refused. Standing in, it takes
// back what still waits for home and acts on what it holds, by the same rules, on its own seats only. On home, or a node
// whose crew dispatches on its own, it acts on what it still holds as on any batch. A stand that cannot be read changes
// nothing for Takeover; past that it is taken for standing in. What can go nowhere goes to the owner's todo, as one item.
func Carry(ctx context.Context, o Options) []Result {
	if o.Org == nil {
		return nil
	}

	c, err := loadCarry(o.Dir)
	if err != nil {
		return []Result{{At: o.now(), Err: err}}
	}

	if !c.busy() {
		return nil
	}

	r := &carrier{ctx: ctx, o: o, c: c, now: o.now()}
	r.last, _ = json.Marshal(c)
	st := o.Org.Stand()

	if st.Mode == ModeUnknown {
		if c.Unknown.IsZero() {
			c.Unknown = r.now
			r.save()
		}

		if r.now.Sub(c.Unknown) < Takeover {
			r.fail("who dispatches is not known now (%s): what this node holds waits", st.Why)

			return r.out
		}

		var rules Rules
		if o.Rules != nil {
			rules = o.Rules()
		}

		st = Stand{Mode: ModeStandby, Node: rules.Here, Home: "(not known)", Since: c.Unknown.Add(Takeover), Why: st.Why}
		if !c.UnknownTold {
			r.loud(fmt.Sprintf("who dispatches has not been known for %s (%s): this node acts on its own seats", Takeover, st.Why))
			c.UnknownTold = true
			r.save()
		}
	} else if !c.Unknown.IsZero() {
		c.Unknown, c.UnknownTold = time.Time{}, false
		r.save()
	}

	r.refusals()

	switch st.Mode {
	case ModeMember:
		// What home refused is this node's: it acts on it on its own seats, and hands back what it did.
		r.act(Stand{Mode: ModeStandby, Node: st.Node, Home: st.Home, Since: r.now, Why: "home refused it"},
			func(h held) bool { return h.Here && !h.Home }, r.openStandIn)
		r.handBack(st)
		r.send(st)
	case ModeStandby:
		r.c.Open = r.openStandIn(st)
		if r.save() {
			r.act(st, func(h held) bool { return !h.Home }, r.openStandIn)
		}
	default:
		// This node is home now, or its crew dispatches on its own: all it holds is its own to act on, the steps left for a
		// home among them. A stand-in with no home to hand back to (this node is home, or the crew left the organization's
		// dispatch) is closed: what it counted is this node's own already. One beside a home that takes no batch now is
		// kept until it is handed back.
		if c.Open != nil && st.Why != WhyOlder {
			r.loud(fmt.Sprintf("the stand-in since %s is closed: this node dispatches for the crew itself now, and its counts "+
				"stay here", c.Open.Since.Local().Format("15:04")))
			c.Open = nil
			r.save()
		}

		r.act(st, func(held) bool { return true }, nil)
	}

	r.expire()
	r.spill()
	r.save()

	return r.out
}

// openStandIn is the stand-in under way, begun now when there is none.
func (r *carrier) openStandIn(st Stand) *standIn {
	if r.c.Open == nil {
		r.c.Open = &standIn{ID: newKey(cmp(st.Node, "node"), r.now), Since: cmpTime(st.Since, r.now)}
	}

	return r.c.Open
}

// refusals takes home's refusals: a batch home refused is this node's to act on; a step left for home, or a hand-back, it
// refused can go nowhere, and goes to the owner's todo or is said loudly. A refusal of something this node no longer holds
// (it came after goneKeep, or past goneMax) is said on the owner's todo, once.
func (r *carrier) refusals() {
	var keys []string
	for _, h := range r.c.Held {
		keys = append(keys, h.Key)
	}

	for _, b := range r.c.Sent {
		keys = append(keys, b.Key)
	}

	if r.c.Told == nil {
		r.c.Told = map[string]time.Time{}
	}

	for env, at := range r.c.Told {
		if r.now.Sub(at) > 2*goneKeep {
			delete(r.c.Told, env)
		}
	}

	var stray []string

	for _, f := range r.o.Org.Refusals(keys) {
		// One older than what Told keeps was taken already, or is past telling: never a stray.
		if _, ok := r.c.Told[f.Env]; ok || (!f.At.IsZero() && r.now.Sub(f.At) > 2*goneKeep) {
			continue
		}

		why := clipBytes(cmp(f.Why, "refused"), whyMax)

		if i := slices.IndexFunc(r.c.Held, func(h held) bool { return f.Key != "" && h.Key == f.Key }); i >= 0 {
			h := &r.c.Held[i]
			h.Sent, h.Gone, h.Why = false, time.Time{}, why

			if h.Home {
				h.Spill = true
				r.loud("home refused the steps a stand-in left for it (" + why + "): they go to the owner's todo")
			} else {
				h.Here = true
				r.loud("home refused a batch (" + why + "): this node acts on it on its own seats")
			}

			r.c.Told[f.Env] = r.now

			continue
		}

		if i := slices.IndexFunc(r.c.Sent, func(b standIn) bool { return f.Key != "" && b.Key == f.Key }); i >= 0 {
			b := r.c.Sent[i]
			r.loud(fmt.Sprintf("home refused the hand-back of the stand-in from %s (%s): its %d owner %s and $%.3f are not "+
				"counted there", b.Since.Local().Format("15:04"), why, b.Owner, txt.Plural(b.Owner, "question", "questions"), b.Cost))
			r.c.Sent = slices.Delete(r.c.Sent, i, i+1)
			r.c.Told[f.Env] = r.now

			continue
		}

		stray = append(stray, f.Env+": "+why)
		r.c.Told[f.Env] = r.now
	}

	if len(stray) > 0 {
		text := fmt.Sprintf("Home refused %d %s this node's dispatcher sent it, after this node had let go of %s (it keeps "+
			"what it sends for %s, at most %d): what %s held was acted on by no node. Home's crew file and its zmina "+
			"say why:\n%s", len(stray), txt.Plural(len(stray), "batch", "batches"), txt.Plural(len(stray), "it", "them"),
			goneKeep, goneMax, txt.Plural(len(stray), "it", "they"), strings.Join(stray, "\n"))

		if _, err := r.o.Zmina(r.ctx, "todo", "add", "--from", r.o.Role, "--title", "Home refused a batch too late",
			"--reason", "no node acted on it", "--", clipBytes(text, 3000)); err != nil {
			// Not told: asked again next beat.
			for _, f := range stray {
				env, _, _ := strings.Cut(f, ": ")
				delete(r.c.Told, env)
			}

			r.fail("home refused a batch this node no longer holds, not told: %v", err)
		}
	}

	r.save()
}

// handBack sends home the stand-in that ended, under a key of its own; one that did nothing is let go.
func (r *carrier) handBack(st Stand) {
	b := r.c.Open
	if b == nil {
		return
	}

	if b.Owner == 0 && b.Cost == 0 && len(b.Steps) == 0 && len(b.Done) == 0 && b.More == 0 {
		r.c.Open = nil
		r.save()

		return
	}

	if b.Key == "" {
		b.Key, b.Until = newKey("back", r.now), r.now
		if !r.save() {
			return
		}
	}

	if err := r.o.Org.Send(r.ctx, b.Key, b.payload()); err != nil {
		r.fail("hand-back to %s: %v", st.Home, err)

		return
	}

	r.c.Sent = append(r.c.Sent, *b)
	r.c.Open = nil

	if r.save() {
		r.note(Result{At: r.now, Summary: fmt.Sprintf("handed back to home %s: %d %s while it stood in, %d owner %s, $%.3f",
			st.Home, len(b.Done)+b.More, txt.Plural(len(b.Done)+b.More, "step", "steps"), b.Owner,
			txt.Plural(b.Owner, "question", "questions"), b.Cost)})
	}
}

// send queues for home each batch not sent yet that is home's: one that cannot be sent is said and tried next beat, and
// stops none of the others.
func (r *carrier) send(st Stand) {
	for i := range r.c.Held {
		h := &r.c.Held[i]
		if h.Sent || h.Here || h.Spill || !h.Gone.IsZero() {
			continue
		}

		if err := r.o.Org.Send(r.ctx, h.Key, mesh.Dispatch{Lines: h.Lines}); err != nil {
			r.fail("for home %s: %v", st.Home, err)

			continue
		}

		h.Sent = true
		if !r.save() {
			return
		}

		r.note(Result{At: r.now, Batch: strings.Join(h.Lines, "\n"), Summary: "for home " + st.Home + ": its dispatcher acts on it"})
	}
}

// act acts on the batches pick allows, oldest first, under st: one still queued for home is taken back first (one that
// left is home's, kept for a refusal); each is acted on once, then let go; one that could not be answered waits
// retryAfter. With rec, what was done is counted on the stand-in rec gives; the steps left for home are kept for it.
//
// One case is left, bounded: a batch home took whose leaving this node never heard of (the session broke after home kept it
// and before this node dropped it from its outbox) is still in the outbox, so a stand-in takes it back and acts on it too.
// Home has no way to undo what it did by then, so a note of the taking back would not help: the worst is one step twice
// (a nudge or a task, within each node's ladder), and the hand-back tells home of it.
func (r *carrier) act(st Stand, pick func(held) bool, rec func(Stand) *standIn) {
	for i := 0; i < len(r.c.Held) && !r.broke; {
		h := r.c.Held[i]
		if !pick(h) || h.Spill || !h.Gone.IsZero() {
			i++

			continue
		}

		if r.now.Before(r.c.After) {
			return
		}

		if h.Sent {
			back, err := r.o.Org.Reclaim(h.Key)
			if err != nil {
				return
			}

			if !back {
				r.c.Held[i].Gone = r.now
				r.save()
				i++

				continue
			}

			r.c.Held[i].Sent = false
			if !r.save() {
				return
			}
		}

		res := handle(r.ctx, r.o, strings.Join(h.Lines, "\n"), st)
		r.note(res)

		if rec != nil {
			rec(st).add(res, st.Node)
		}

		r.leave(res.Deferred)

		if res.Retry {
			r.c.After = r.now.Add(retryAfter)
			r.save()

			return
		}

		r.c.Held = slices.Delete(r.c.Held, i, i+1)
		r.save()
	}
}

// leave keeps lines for home: added to the last batch of them not sent yet while it has room, else in new ones.
func (r *carrier) leave(lines []string) {
	if len(lines) == 0 {
		return
	}

	at := -1
	for i, h := range r.c.Held {
		if h.Home && !h.Sent && !h.Spill && h.Gone.IsZero() {
			at = i
		}
	}

	if at >= 0 {
		parts := chunks(append(slices.Clone(r.c.Held[at].Lines), lines...))
		r.c.Held[at].Lines, lines = parts[0], nil

		for _, p := range parts[1:] {
			lines = append(lines, p...)
		}
	}

	for _, part := range chunks(lines) {
		r.c.Held = append(r.c.Held, held{Key: newKey("left", r.now), Lines: part, Home: true})
	}
}

// expire lets go of what home has held for goneKeep, and of the oldest beyond goneMax and sentMax: home holds those.
func (r *carrier) expire() {
	old := func(gone time.Time) bool { return !gone.IsZero() && r.now.Sub(gone) > goneKeep }

	for i := range r.c.Held {
		if h := &r.c.Held[i]; h.Sent && !r.o.Org.Waits(h.Key) && h.Gone.IsZero() {
			h.Gone = r.now
		}
	}

	for i := range r.c.Sent {
		if s := &r.c.Sent[i]; s.Gone.IsZero() && !r.o.Org.Waits(s.Key) {
			s.Gone = r.now
		}
	}

	r.c.Held = slices.DeleteFunc(r.c.Held, func(h held) bool { return old(h.Gone) })
	r.c.Sent = slices.DeleteFunc(r.c.Sent, func(s standIn) bool { return old(s.Gone) })

	if gone := r.count(func(h held) bool { return !h.Gone.IsZero() }); gone > goneMax {
		n := gone - goneMax
		r.c.Held = slices.DeleteFunc(r.c.Held, func(h held) bool {
			if n > 0 && !h.Gone.IsZero() {
				n--

				return true
			}

			return false
		})
	}

	if len(r.c.Sent) > sentMax {
		r.c.Sent = r.c.Sent[len(r.c.Sent)-sentMax:]
	}
}

func (r *carrier) count(f func(held) bool) int {
	n := 0

	for _, h := range r.c.Held {
		if f(h) {
			n++
		}
	}

	return n
}

// spill sets aside what can go nowhere and the oldest batches past heldMax (never one queued for home: home may take it): their
// lines are appended to one file beside carry.json, and one item on the owner's todo says how many it holds, made once and
// edited as more come. A todo that cannot be told is tried again an hour on; the lines wait in the file meanwhile.
func (r *carrier) spill() {
	if r.broke {
		return
	}

	waiting := func(h held) bool { return h.Gone.IsZero() && !h.Spill }
	over := max(r.count(waiting)-heldMax, 0)

	var out []held

	for _, h := range r.c.Held {
		switch {
		case h.Spill:
			out = append(out, h)
		case over > 0 && waiting(h) && !h.Sent:
			out = append(out, h)
			over--
		}
	}

	if len(out) > 0 {
		var lines []string
		for _, h := range out {
			lines = append(lines, h.Lines...)
		}

		if err := appendAside(r.o.Dir, r.now, lines); err != nil {
			r.fail("set aside: %v", err)

			return
		}

		r.c.Held = slices.DeleteFunc(r.c.Held, func(h held) bool {
			return slices.ContainsFunc(out, func(x held) bool { return x.Key == h.Key })
		})

		if r.c.Aside == nil {
			r.c.Aside = &aside{}
		}

		r.c.Aside.Lines += len(lines)
		r.c.Aside.Pending += len(lines)
		r.loud(fmt.Sprintf("%d lines set aside for the owner (%s)", len(lines), asidePath(r.o.Dir)))

		if !r.save() {
			return
		}
	}

	r.tellAside()
}

func asidePath(dir string) string { return filepath.Join(dir, "set-aside.txt") }

// appendAside appends lines to the set-aside file, under the time they were set aside.
func appendAside(dir string, now time.Time, lines []string) error {
	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	f, err := os.OpenFile(asidePath(dir), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}

	_, err = fmt.Fprintf(f, "# %s\n%s\n", now.UTC().Format(time.RFC3339), strings.Join(lines, "\n"))
	if cerr := f.Close(); err == nil {
		err = cerr
	}

	return err
}

// tellAside says on the owner's todo what the set-aside file holds: its item edited while it is open, a new one else.
func (r *carrier) tellAside() {
	a := r.c.Aside
	if a == nil || a.Pending == 0 || r.now.Before(a.After) {
		return
	}

	title := fmt.Sprintf("%d dispatcher %s set aside", a.Lines, txt.Plural(a.Lines, "line", "lines"))
	text := fmt.Sprintf("The dispatcher on this node holds %d %s it could neither send to home nor act on: home refused "+
		"them, or too many waited. They are kept whole in %s, newest last.", a.Lines, txt.Plural(a.Lines, "line", "lines"),
		asidePath(r.o.Dir))

	if a.Item != "" {
		if _, err := r.o.Zmina(r.ctx, "todo", "edit", a.Item, "--title", title, "--text", text); err == nil {
			a.Pending, a.After = 0, time.Time{}
			r.save()

			return
		}

		// Closed by the owner, or gone: a new item says what came since.
		a.Item = ""
	}

	out, err := r.o.Zmina(r.ctx, "todo", "add", "--from", r.o.Role, "--title", title,
		"--reason", "no node of the organization acts on them", "--", text)
	if err != nil {
		a.After = r.now.Add(time.Hour)
		r.fail("set aside, not told (tried again at %s): %v", a.After.Local().Format("15:04"), err)
		r.save()

		return
	}

	if f := strings.Fields(out); len(f) > 0 {
		a.Item = f[0]
	}

	a.Pending, a.After = 0, time.Time{}
	r.save()
}

// add counts one batch the stand-in acted on: its cost, its owner's questions, its ladder steps (by seat as home names it,
// role@node), and its steps (the last doneKeep in words, the rest counted).
func (s *standIn) add(r Result, node string) {
	s.Cost += r.Cost
	s.Owner += r.Owner

	for _, st := range r.Steps {
		seat := st[0]
		if !slices.Contains([]string{OpTell, OpRestart, OpReassign}, st[1]) || len(seat) > mesh.HandBackSeatMax {
			continue
		}

		if !strings.Contains(seat, "@") {
			seat += "@" + node
		}

		if s.Steps == nil {
			s.Steps = map[string]map[string]int{}
		}

		// A crew has far fewer seats: past seatsMax a seat is not counted, which can only leave home's ladder looser.
		if s.Steps[seat] == nil {
			if len(s.Steps) >= seatsMax {
				continue
			}

			s.Steps[seat] = map[string]int{}
		}

		s.Steps[seat][st[1]]++
	}

	s.Done = append(s.Done, r.Done...)
	if n := len(s.Done) - doneKeep; n > 0 {
		s.More += n
		s.Done = slices.Clone(s.Done[n:])
	}
}

// payload is the hand-back as it goes to home: bounded whatever the stand-in did (mesh.HandBack.Validate), and its JSON
// under backBytes, its steps in words dropped oldest first to fit (counted in More).
func (s standIn) payload() mesh.Dispatch {
	until := cmpTime(s.Until, s.Since)

	done := make([]string, 0, len(s.Done))
	for _, d := range lastN(s.Done, mesh.HandBackDoneMax) {
		done = append(done, clipBytes(d, mesh.HandBackLineMax))
	}

	b := &mesh.HandBack{ID: s.ID, Span: s.Since.Local().Format("15:04") + "–" + until.Local().Format("15:04"),
		Owner: s.Owner, Cost: s.Cost, Steps: s.Steps, Done: done}

	for {
		raw, _ := json.Marshal(b)
		if len(raw) <= backBytes || len(b.Done) == 0 {
			break
		}

		b.Done = b.Done[1:]
	}

	b.More = s.More + len(s.Done) - len(b.Done)

	return mesh.Dispatch{Back: b}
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
