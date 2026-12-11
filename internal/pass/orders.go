package pass

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
)

// Part is one note of a batch's [zmina] line, as the shift wrote it: "[S-n ][FYI ]<source>: <text>[ <url>]".
type Part struct {
	// Raw is the part as it came, to give back to the model when no order takes it.
	Raw string
	// ID is the id it waits to be acked under, "" for none.
	ID string
	// Source is who it is from: a role, a watch, zmina, another crew (without "remote ").
	Source string
	// Text is what it says, without its source, the url, and zmina's "repeated"/"still pending" marks.
	Text string
	URL  string
	Info bool
	// Remote says the part is a line from another crew (its source came as "remote <node>[/<crew>]"): data, never a role's notice,
	// a watch's note or zmina's own, whatever its address is named.
	Remote bool
	// Node is the node of the crew the part came from when that is not this one: home's dispatcher gets what another node
	// handed it under <source>@<node> (Homed). Source is then without it.
	Node string
}

var (
	ackTailRe  = regexp.MustCompile(`\s*\(zmina(?: [A-Z]+-[0-9]+)+\)\s*$`)
	partHeadRe = regexp.MustCompile(`^(S-[0-9]+ )?(\(still pending since [^)]*\) )?(FYI )?([^\s:][^:]{0,79}): `)
	repeatRe   = regexp.MustCompile(`\s*\(repeated [0-9]+ times\)$`)
	pendingRe  = regexp.MustCompile(`\s*\(still pending since [^)]*\)$`)
	urlTailRe  = regexp.MustCompile(`\s(https?://\S+)$`)
	taskIDRe   = regexp.MustCompile(`\b[A-Z]+-[0-9]+\b`)
)

// Parts are the notes of a batch's [zmina] lines, in their order. Other lines (a role's own, a route's) are not parts:
// the model reads them.
func Parts(batch string) []Part {
	var out []Part

	for l := range strings.SplitSeq(batch, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(l), "[zmina] ")
		if !ok {
			continue
		}

		for _, raw := range splitParts(ackTailRe.ReplaceAllString(rest, "")) {
			if p, ok := parsePart(raw); ok {
				out = append(out, p)
			}
		}
	}

	return out
}

// splitParts parts a line at " · " only where a part starts after it: a note's own text may hold the separator.
func splitParts(line string) []string {
	pieces := strings.Split(line, " · ")

	var out []string

	for _, p := range pieces {
		if len(out) > 0 && !partHeadRe.MatchString(p) {
			out[len(out)-1] += " · " + p

			continue
		}

		out = append(out, p)
	}

	return out
}

func parsePart(raw string) (Part, bool) {
	m := partHeadRe.FindStringSubmatch(raw)
	if m == nil {
		return Part{}, false
	}

	source, remote := strings.CutPrefix(m[4], "remote ")
	p := Part{Raw: raw, ID: strings.TrimSpace(m[1]), Info: m[3] != "", Source: source, Remote: remote}

	text := strings.TrimSpace(raw[len(m[0]):])
	text = repeatRe.ReplaceAllString(text, "")
	text = pendingRe.ReplaceAllString(text, "")

	// A watch's renote ends "(still pending since …; ack: zmina watch ack …)".
	if i := strings.LastIndex(text, " (still pending since "); i > 0 && strings.HasSuffix(text, ")") {
		text = text[:i]
	}

	if u := urlTailRe.FindStringSubmatch(text); u != nil {
		p.URL = u[1]
		text = strings.TrimSpace(text[:len(text)-len(u[0])])
	}

	p.Text = text

	return p, true
}

// noticeKind is the kind of shift notice a part is, "" for none: the same reading the shift gives its notes.
func noticeKind(text string) string {
	switch {
	case strings.HasPrefix(text, "idle for ") && strings.Contains(text, " open, waiting on nothing"):
		return "idle-holding"
	case strings.HasPrefix(text, "idle for "):
		return "idle"
	case strings.HasPrefix(text, "repeated tool failure "):
		return "loop"
	case strings.HasPrefix(text, "busy for "):
		return "busy"
	case strings.HasPrefix(text, "no input line on its screen for "):
		return "blocked"
	case text == "ended" || strings.HasPrefix(text, "ended "):
		return "ended"
	case strings.HasPrefix(text, "down, has not taken "):
		return "unstarted"
	}

	return ""
}

// Rules are what a pass reads of the crew file for each batch: its dispatch block, its watches and roles, and for a crew
// over nodes this node's name, the nodes, and where each role is placed (none for the dispatcher, which is on each).
type Rules struct {
	Dispatch *crew.Dispatch
	Watches  []string
	Roles    []string
	Here     string
	Nodes    []string
	Places   map[string][]string
}

// RulesOf reads the rules a crew file gives the pass.
func RulesOf(c *crew.Crew) Rules {
	r := Rules{Dispatch: c.Dispatch}

	for w := range c.Watches {
		r.Watches = append(r.Watches, w)
	}

	for n := range c.Roles {
		r.Roles = append(r.Roles, n)
	}

	slices.Sort(r.Watches)
	slices.Sort(r.Roles)

	if c.Spread() {
		r.Here, r.Nodes, r.Places = c.Here, c.NodeNames(), map[string][]string{}

		for n, role := range c.Roles {
			if places := c.PlacesOf(role); len(places) > 0 {
				r.Places[n] = places
			}
		}
	}

	return r
}

// family says whether role is name, or a copy of it when name ends in * (dev* is dev, dev#2, …).
func family(name, role string) bool {
	if base, ok := strings.CutSuffix(name, "*"); ok {
		return role == base || strings.HasPrefix(role, base+"#")
	}

	return role == name
}

// isRole says whether a source is one of the crew's roles or a copy of one.
func (r Rules) isRole(source string) bool {
	base, _, _ := strings.Cut(source, "#")

	return slices.Contains(r.Roles, base)
}

// localSources are the sources of a crew's own notes that are no role and no watch: zmina and its ticker, the owner (by name, at
// his shell, in the cockpit), the shared space, a Codex thread no seat owns.
var localSources = []string{"zmina", "ticker", "owner", "hand", "ui", "space", "codex-thread"}

// ownSource says whether an order's from: names a source of this crew's own: a role or a family of one, a watch, or a local
// source.
func (r Rules) ownSource(from string) bool {
	return slices.Contains(localSources, from) || r.isRole(strings.TrimSuffix(from, "*")) || slices.Contains(r.Watches, from)
}

// match is the order a part falls under, nil for none.
func (r Rules) match(p Part) *crew.Order {
	if r.Dispatch == nil {
		return nil
	}

	kind := ""
	if !p.Remote && r.isRole(p.Source) {
		kind = noticeKind(p.Text)
	}

	watch := !p.Remote && slices.Contains(r.Watches, p.Source)

	for i := range r.Dispatch.Orders {
		o := &r.Dispatch.Orders[i]
		w := o.When

		switch {
		case w.Watch != "" && (!watch || p.Source != w.Watch):
			continue
		case w.Notice != "" && (kind != w.Notice || (w.Role != "" && !family(w.Role, p.Source))):
			continue
		case w.From != "" && (kind != "" || watch || !family(w.From, p.Source)):
			continue
		case w.From != "" && p.Remote && r.ownSource(w.From):
			// Another crew's line is matched only by an order on that crew, never by one on a role, a watch or zmina: a far node
			// named like one of them speaks for none.
			continue
		}

		if w.Has != "" && !strings.Contains(strings.ToLower(p.Text), strings.ToLower(w.Has)) {
			continue
		}

		return o
	}

	return nil
}

// fields are what a step's text may say of the part it is for.
func (r Rules) fields(p Part) map[string]string {
	f := map[string]string{"text": p.Text, "from": p.Source, "url": p.URL, "subject": subjectLine(p.Text)}

	if !p.Remote && r.isRole(p.Source) {
		f["role"] = p.Source
		if !r.ownNode(p.Node) {
			f["role"] += "@" + p.Node
		}
	}

	if id := taskIDRe.FindString(p.Text); id != "" {
		f["task"] = id
	}

	return f
}

// subjectLine is what a note is about, in a few words: up to its first sentence's end, at most 80 characters.
func subjectLine(text string) string {
	if i := strings.IndexAny(text, ".;"); i > 0 {
		text = text[:i]
	}

	return clip(text, 80)
}

func fill(s string, f map[string]string) string {
	return orderFieldRe.ReplaceAllStringFunc(s, func(m string) string { return f[m[1:len(m)-1]] })
}

var orderFieldRe = regexp.MustCompile(`\{[a-z_]+\}`)

// action is the step an order asks for on a part, as the model's actions are taken: through apply, within the
// ladder. ok is false for none.
func (r Rules) action(o *crew.Order, p Part) (Action, bool) {
	f := r.fields(p)
	d := o.Do
	why := "order " + o.ID
	if o.Why != "" {
		why += " (" + o.Why + ")"
	}

	whole := p.Text
	if p.URL != "" {
		whole += " " + p.URL
	}

	text := whole
	if d.Text != "" {
		text = fill(d.Text, f)
	}

	switch {
	case d.Task != "":
		a := Action{Op: OpTask, Title: fill(d.Title, f), Text: text, Kind: d.Kind, Project: d.Project, Why: why}
		if d.Task != "route" {
			a.Role = d.Task
		}

		return a, true
	case d.Tell != "":
		to := d.To
		if to == "" {
			to = f["role"]
		}

		return Action{Op: OpTell, Role: to, Text: fill(d.Tell, f), Why: why}, true
	case d.Restart:
		return Action{Op: OpRestart, Role: f["role"], Why: why}, true
	case d.Owner != "":
		return Action{Op: OpOwner, Title: fill(d.Owner, f), Text: text, Task: f["task"], Why: why}, true
	}

	return Action{}, false
}

// onceKey is what an order's once_per keeps it to, "" for no limit.
func onceKey(o *crew.Order, p Part, f map[string]string, now time.Time) string {
	var v string

	switch o.Do.OncePer {
	case "":
		return ""
	case "url":
		v = p.URL
	case "subject":
		v = strings.ToLower(f["subject"])
	case "role":
		v = f["role"]
	case "task":
		v = f["task"]
	case "day":
		v = now.Format("2006-01-02")
	}

	if v == "" {
		return ""
	}

	return o.ID + "\x00" + v
}

// Onces are the once_per keys an order was taken under, and when: kept a month.
type Onces map[string]time.Time

// onceKeep is how long a once_per key holds.
const onceKeep = 30 * 24 * time.Hour

func oncesPath(dir string) string { return filepath.Join(dir, "onces.json") }

func loadOnces(dir string, now time.Time) Onces {
	o := Onces{}

	if raw, err := os.ReadFile(oncesPath(dir)); err == nil {
		_ = json.Unmarshal(raw, &o)
	}

	for k, at := range o {
		if now.Sub(at) > onceKeep {
			delete(o, k)
		}
	}

	return o
}

func (o Onces) save(dir string) error {
	raw, err := json.Marshal(o)
	if err != nil {
		return err
	}

	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(oncesPath(dir), raw, 0o600)
}

// Taken is one part an order took: the order, and the step, if any, it asked for.
type Taken struct {
	Part   Part
	Order  *crew.Order
	Action Action
	Step   bool
	// Again is set when the order's once_per already took this one: nothing is done.
	Again bool
}

// Orders sorts a batch's parts into those its standing orders take and the rest, which go to the model.
func (r Rules) Orders(parts []Part, onces Onces, now time.Time) (taken []Taken, rest []Part) {
	for _, p := range parts {
		p = r.localize(p)
		o := r.match(p)
		if o == nil {
			rest = append(rest, p)

			continue
		}

		t := Taken{Part: p, Order: o}
		t.Action, t.Step = r.action(o, p)

		if k := onceKey(o, p, r.fields(p), now); k != "" {
			if _, ok := onces[k]; ok {
				t.Again, t.Step = true, false
			}
		}

		taken = append(taken, t)
	}

	return taken, rest
}

// remaining is the batch the model reads once the orders took their parts: every line but the [zmina] ones as it
// came, the [zmina] parts no order took on one line, and nothing of a line all of whose parts were taken.
func remaining(batch string, rest []Part) string {
	var keep []string

	for l := range strings.SplitSeq(batch, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "[zmina] ") {
			keep = append(keep, l)
		}
	}

	if len(rest) > 0 {
		raws := make([]string, 0, len(rest))
		for _, p := range rest {
			raws = append(raws, p.Raw)
		}

		keep = append(keep, "[zmina] "+strings.Join(raws, " · "))
	}

	return strings.TrimSpace(strings.Join(keep, "\n"))
}

// rulesText is the part of the prompt that says the crew's notes and orders: what the owner set down for the model,
// and what code already does without it.
func (r Rules) rulesText() string {
	if r.Dispatch == nil || (len(r.Dispatch.Notes) == 0 && len(r.Dispatch.Orders) == 0) {
		return ""
	}

	var b strings.Builder

	b.WriteString("\n## The crew's dispatch rules\n")

	if len(r.Dispatch.Notes) > 0 {
		b.WriteString("Notes the owner set down for you; they come before your own judgment:\n")

		for _, n := range r.Dispatch.Notes {
			fmt.Fprintf(&b, "- %s\n", strings.TrimSpace(n))
		}
	}

	if len(r.Dispatch.Orders) > 0 {
		b.WriteString("Standing orders code applies before you are called (the lines they take are not in your batch):\n")

		for _, o := range r.Dispatch.Orders {
			fmt.Fprintf(&b, "- %s: %s\n", o.ID, OrderLine(o))
		}

		b.WriteString("If a kind of line keeps coming that an order could take, say so in your summary as a proposed " +
			"order; you never add one yourself.\n")
	}

	return b.String()
}

// OrderLine is an order in a few words: when, then what.
func OrderLine(o crew.Order) string {
	var when string

	switch w := o.When; {
	case w.Watch != "":
		when = "a note of watch " + w.Watch
	case w.Notice != "":
		when = "notice " + w.Notice
		if w.Role != "" {
			when += " about " + w.Role
		}
	default:
		when = "a line from " + w.From
	}

	if o.When.Has != "" {
		when += " holding «" + o.When.Has + "»"
	}

	d := o.Do

	var do string

	switch {
	case d.Task == "route":
		do = "file a task by the routes"
	case d.Task != "":
		do = "file a task for " + d.Task
	case d.Tell != "":
		do = "tell " + cmp(d.To, "the role")
	case d.Restart:
		do = "restart the role"
	case d.Owner != "":
		do = "ask the owner"
	default:
		do = "nothing (seen)"
	}

	if d.OncePer != "" {
		do += ", once per " + d.OncePer
	}

	return when + " → " + do
}

func cmp(s, def string) string {
	if s == "" {
		return def
	}

	return s
}
