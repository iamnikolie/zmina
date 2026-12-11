package board

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/txt"
)

// What the owner looks at, told to the seat. Each open board page says what it shows (the view, the organization, the
// open card and its open parts, the Todo card in front of him, the cards in sight in each column, the text he selected,
// where he went before) whenever that changes, and every half a minute while it is in front. The cockpit keeps one
// record a page in the seat's folder (view.json); the seat's UserPromptSubmit hook (zmina _seat-screen) reads it when he
// sends a message and puts the page he used last in front of the session with it. Where he is goes with every message;
// the rest only when it changed since the last one the session was told, so a long talk is not filled with it.

const (
	// screenLive is how long a page counts as open after it last said anything: it repeats itself every 25 seconds
	// while it is in front.
	screenLive = 75 * time.Second
	// screenKeep is how long the record of a page that went quiet is kept.
	screenKeep = time.Hour
	// screenTabs is the most pages kept at once.
	screenTabs = 16
	// screenIdle is how long without a move on the page before the session is told he has not moved there.
	screenIdle = 5 * time.Minute

	screenTitleMax = 140
	screenShownMax = 25
	screenSelMax   = 800
	screenTrailMax = 8
)

// screenCard is a card as the page shows it.
type screenCard struct {
	ID     string `json:"id,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Crew   string `json:"crew,omitempty"`
	Org    string `json:"org,omitempty"`
	Role   string `json:"role,omitempty"`
	Column string `json:"column,omitempty"`
	Title  string `json:"title,omitempty"`
	Now    string `json:"now,omitempty"`
	On     string `json:"on,omitempty"`
	Done   int    `json:"done,omitempty"`
	Of     int    `json:"of,omitempty"`
}

// screenColumn is one of the board's columns: how many cards it holds and the ones in sight.
type screenColumn struct {
	Name   string       `json:"name"`
	Count  int          `json:"count"`
	Folded bool         `json:"folded,omitempty"`
	Shown  []screenCard `json:"shown,omitempty"`
}

// screenTodo is the card in front of him on the Todo view: its place in the list and the card.
type screenTodo struct {
	At   int        `json:"at"`
	Of   int        `json:"of"`
	Card screenCard `json:"card"`
}

// screenDoc is the document open on the Docs view: its crew and name (zmina <crew> doc show <name>), its title, the
// revision shown and how many there are.
type screenDoc struct {
	Crew  string `json:"crew"`
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	Rev   int    `json:"rev,omitempty"`
	Of    int    `json:"of,omitempty"`
}

// screenStep is one place he went on the page: when (the page's clock, ms) and what.
type screenStep struct {
	T    int64  `json:"t"`
	What string `json:"what"`
}

// ScreenView is what one page says it shows.
type ScreenView struct {
	Tab       string         `json:"tab"`
	Closed    bool           `json:"closed,omitempty"`
	Hidden    bool           `json:"hidden,omitempty"`
	Idle      int            `json:"idle,omitempty"` // seconds since his last move on the page
	Narrow    bool           `json:"narrow,omitempty"`
	View      string         `json:"view,omitempty"`
	Org       string         `json:"org,omitempty"`
	Open      *screenCard    `json:"open,omitempty"`
	Parts     []screenCard   `json:"parts,omitempty"`
	Todo      *screenTodo    `json:"todo,omitempty"`
	Doc       *screenDoc     `json:"doc,omitempty"`
	Columns   []screenColumn `json:"columns,omitempty"`
	Selection string         `json:"selection,omitempty"`
	Trail     []screenStep   `json:"trail,omitempty"`
}

// ScreenEntry is a page's record: what it said last, when the cockpit heard it, and when he last moved on it.
type ScreenEntry struct {
	View   ScreenView `json:"view"`
	Seen   time.Time  `json:"seen"`
	Active time.Time  `json:"active"`
}

// ScreenFile is where the pages' records are kept, for the hook to read.
func ScreenFile(dir string) string { return filepath.Join(dir, "view.json") }

// ScreenSentFile is what the hook told the session last: its conversation and the sum of the part said only on change.
func ScreenSentFile(dir string) string { return filepath.Join(dir, "view.sent.json") }

// Screens keeps the pages' records in the cockpit and writes them to the seat's folder on every change.
type Screens struct {
	mu   sync.Mutex
	dir  string
	tabs map[string]ScreenEntry
}

// NewScreens keeps the records of the pages in dir.
func NewScreens(dir string) *Screens { return &Screens{dir: dir, tabs: map[string]ScreenEntry{}} }

// Put records what a page said at now and writes every page's record.
func (s *Screens) Put(v ScreenView, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if v.Idle < 0 {
		v.Idle = 0
	}

	s.tabs[v.Tab] = ScreenEntry{View: v, Seen: now, Active: now.Add(-time.Duration(v.Idle) * time.Second)}

	for k, e := range s.tabs {
		if now.Sub(e.Seen) > screenKeep {
			delete(s.tabs, k)
		}
	}

	for len(s.tabs) > screenTabs {
		oldest := ""
		for k, e := range s.tabs {
			if oldest == "" || e.Seen.Before(s.tabs[oldest].Seen) {
				oldest = k
			}
		}

		delete(s.tabs, oldest)
	}

	raw, err := json.Marshal(s.tabs)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}

	tmp := ScreenFile(s.dir) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}

	return os.Rename(tmp, ScreenFile(s.dir))
}

// Tidy clips what a page said to what the session is told, so a page cannot fill the session's context.
func (v *ScreenView) Tidy() {
	v.Tab = txt.ClipRunes(v.Tab, 64)
	v.Selection = txt.ClipRunes(strings.TrimSpace(v.Selection), screenSelMax)

	if v.Doc != nil {
		v.Doc.Crew = txt.ClipRunes(v.Doc.Crew, 64)
		v.Doc.Name = txt.ClipRunes(v.Doc.Name, 64)
		v.Doc.Title = txt.ClipRunes(v.Doc.Title, screenTitleMax)
	}

	if len(v.Parts) > screenShownMax {
		v.Parts = v.Parts[:screenShownMax]
	}

	if len(v.Columns) > 8 {
		v.Columns = v.Columns[:8]
	}

	for i := range v.Columns {
		if len(v.Columns[i].Shown) > screenShownMax {
			v.Columns[i].Shown = v.Columns[i].Shown[:screenShownMax]
		}
	}

	if len(v.Trail) > screenTrailMax {
		v.Trail = v.Trail[len(v.Trail)-screenTrailMax:]
	}
}

// pickScreen is the page the session is told of at now: of the pages still open, one in front before one in the
// background, then the one he moved on last; with none open, the one heard from last. live says it is still open.
func pickScreen(tabs map[string]ScreenEntry, now time.Time) (e ScreenEntry, live, ok bool) {
	all := make([]ScreenEntry, 0, len(tabs))
	for _, t := range tabs {
		all = append(all, t)
	}

	if len(all) == 0 {
		return ScreenEntry{}, false, false
	}

	open := func(t ScreenEntry) bool { return !t.View.Closed && now.Sub(t.Seen) <= screenLive }

	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if open(a) != open(b) {
			return open(a)
		}

		if open(a) && a.View.Hidden != b.View.Hidden {
			return !a.View.Hidden
		}

		if open(a) {
			return a.Active.After(b.Active)
		}

		return a.Seen.After(b.Seen)
	})

	return all[0], open(all[0]), true
}

// screenText is what the session is told of the page: where he is, always; the rest (in sight, selected, his steps)
// as a block of its own with its sum, said only when it changed.
func screenText(e ScreenEntry, live bool, now time.Time, loc *time.Location) (head, rest string) {
	v := e.View
	clock := func(t time.Time) string { return t.In(loc).Format("15:04") }

	var b strings.Builder

	fmt.Fprintf(&b, "What the owner's board page (zmina ui) shows as he writes, read %s. It is his screen, not his words.\n",
		now.In(loc).Format("15:04:05"))

	switch {
	case !live && v.Closed:
		fmt.Fprintf(&b, "The page is closed (since %s): this is what it showed last.\n", clock(e.Seen))
	case !live:
		fmt.Fprintf(&b, "The page has not been heard from since %s: this is what it showed then.\n", clock(e.Seen))
	case v.Hidden:
		fmt.Fprintf(&b, "The page is in the background (since %s): this is what it shows there.\n", clock(e.Seen))
	case now.Sub(e.Active) >= screenIdle:
		fmt.Fprintf(&b, "No move on the page for %d min.\n", int(now.Sub(e.Active).Minutes()))
	}

	org := "all organizations"
	if v.Org != "" {
		org = "organization " + v.Org
	}

	view := map[string]string{"board": "Board", "todo": "Todo", "today": "Today (the day's map)", "docs": "Docs",
		"people": "People"}[v.View]
	if view == "" {
		view = v.View
	}

	screen := "wide screen"
	if v.Narrow {
		screen = "narrow screen (a phone)"
	}

	fmt.Fprintf(&b, "Where: %s, %s, %s.\n", view, org, screen)

	if v.Open != nil {
		fmt.Fprintf(&b, "Open card (the panel covers the board): %s\n", cardLine(*v.Open))

		for _, p := range v.Parts {
			fmt.Fprintf(&b, "  open part: %s\n", cardLine(p))
		}
	}

	if d := v.Doc; d != nil {
		rev := ""
		if d.Rev > 0 {
			rev = fmt.Sprintf(", revision %d", d.Rev)
			if d.Of > 0 {
				rev += fmt.Sprintf(" of %d", d.Of)
			}
		}

		fmt.Fprintf(&b, "Open document: %q (zmina %s doc show %s%s)\n", strings.Join(strings.Fields(d.Title), " "), d.Crew,
			d.Name, rev)
	}

	if v.Todo != nil {
		fmt.Fprintf(&b, "Todo card in front of him: %d of %d, %s\n", v.Todo.At, v.Todo.Of, cardLine(v.Todo.Card))
	}

	var r strings.Builder

	if len(v.Columns) > 0 {
		r.WriteString("In sight on the board:\n")

		for _, c := range v.Columns {
			switch {
			case c.Folded:
				fmt.Fprintf(&r, "- %s: %d, folded into a strip\n", c.Name, c.Count)
			case len(c.Shown) == 0:
				fmt.Fprintf(&r, "- %s: %d, none in sight\n", c.Name, c.Count)
			default:
				fmt.Fprintf(&r, "- %s: %d, in sight %d:\n", c.Name, c.Count, len(c.Shown))

				for _, s := range c.Shown {
					fmt.Fprintf(&r, "  - %s\n", cardLine(s))
				}
			}
		}
	}

	if v.Selection != "" {
		fmt.Fprintf(&r, "Text he selected on the page: %q\n", v.Selection)
	}

	if len(v.Trail) > 0 {
		steps := make([]string, 0, len(v.Trail))
		for _, s := range v.Trail {
			steps = append(steps, clock(time.UnixMilli(s.T))+" "+s.What)
		}

		fmt.Fprintf(&r, "His last steps on the page: %s\n", strings.Join(steps, " · "))
	}

	return b.String(), r.String()
}

// cardLine is one card on one line: W-26 · work · crew acme · role dev · queued · 4/5 · "title" · now: … · waits on …
func cardLine(c screenCard) string {
	parts := []string{}
	add := func(s string) {
		if s != "" {
			parts = append(parts, s)
		}
	}

	add(c.ID)
	add(c.Kind)

	if c.Crew != "" {
		add("crew " + c.Crew)
	}

	if c.Org != "" {
		add("org " + c.Org)
	}

	if c.Role != "" {
		add("role " + c.Role)
	}

	add(map[string]string{"work": "at work", "queue": "queued", "done": "done today", "you": "waits on the owner"}[c.Column])

	if c.Of > 0 {
		add(fmt.Sprintf("%d/%d", c.Done, c.Of))
	}

	if c.Title != "" {
		add(fmt.Sprintf("%q", txt.ClipRunes(strings.Join(strings.Fields(c.Title), " "), screenTitleMax)))
	}

	if c.Now != "" {
		add("now: " + txt.ClipRunes(strings.Join(strings.Fields(c.Now), " "), screenTitleMax))
	}

	if c.On != "" {
		add("waits on " + c.On)
	}

	return strings.Join(parts, " · ")
}

// ScreenSent is what the hook told a conversation last.
type ScreenSent struct {
	Session string `json:"session"`
	Sum     string `json:"sum"`
}

// SeatScreenPrompt is the context put before the owner's message: "" when no page ever said anything. The part said
// only on change is left out when the same conversation was told the same already; sent is what to keep for next time.
func SeatScreenPrompt(tabs map[string]ScreenEntry, last ScreenSent, session string, now time.Time, loc *time.Location) (string, ScreenSent) {
	e, live, ok := pickScreen(tabs, now)
	if !ok {
		return "", last
	}

	head, rest := screenText(e, live, now, loc)

	sum := sha256.Sum256([]byte(rest))
	sent := ScreenSent{Session: session, Sum: hex.EncodeToString(sum[:8])}

	var b strings.Builder

	b.WriteString("<owner-screen>\n")
	b.WriteString(head)

	switch {
	case rest == "":
	case session != "" && last.Session == session && last.Sum == sent.Sum:
		b.WriteString("In sight, selected text and his last steps: as told with an earlier message.\n")
	default:
		b.WriteString(rest)
	}

	b.WriteString("</owner-screen>\n")

	return b.String(), sent
}
