package board

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// Fact is also the allowlist for the model. Never include a transcript, dialog,
// error text, ask body, delivery payload or the contents of a file.
type Fact struct {
	Kind         string `json:"kind"`
	Crew         string `json:"crew,omitempty"`
	Role         string `json:"role,omitempty"`
	Card         string `json:"card,omitempty"`
	Title        string `json:"title"`
	Detail       string `json:"detail"`
	Review       bool   `json:"review,omitempty"`
	rank, impact int
}

// Readiness counts signals before question-specific ranking and clipping.
// It describes the current snapshot only. It cannot predict later failures.
type Readiness struct {
	Crews      int  `json:"crews"`
	Signals    int  `json:"signals"`
	Incomplete bool `json:"incomplete"`
}

// Diagnosis is one reading of the board. The counts cover all current cards,
// even when only the highest priority facts fit in the prompt.
type Diagnosis struct {
	Night     Readiness `json:"night"`
	Now       time.Time `json:"now"`
	Summary   string    `json:"summary"`
	OwnerLang string    `json:"-"`
	Partial   bool      `json:"partial,omitempty"`
	Truncated bool      `json:"truncated,omitempty"`
	Facts     []Fact    `json:"facts"`
}

const maxFacts = 32

// Diagnose uses the same organization assignments and folded card keys as the
// cockpit. A missing selection must never silently widen to the whole board.
func Diagnose(s Snapshot, orgs []MapOrg, org, card, question string) Diagnosis {
	d := Diagnosis{Now: s.Now, Facts: []Fact{}}
	current := map[string]bool{}
	for _, c := range MapOf(s, orgs).Crews {
		if org != "" && c.Org != org {
			continue
		}
		switch {
		case c.Error != "" || c.Stale:
			d.Partial = true
			d.Facts = append(d.Facts, Fact{Kind: "stale", Crew: c.Key, Title: "Current status unavailable",
				Detail: "Refresh the crew before acting on its last known state.", rank: 2})
		default:
			current[c.Key] = true
		}
	}
	if org == "" {
		for _, n := range s.Nodes {
			if n.State == "offline" || n.State == "stale" {
				d.Partial = true
				d.Facts = append(d.Facts, Fact{Kind: "peer", Title: "No current reading from " + n.Name,
					Detail: "Check this node before drawing conclusions about its crews.", rank: 3})
			}
		}
	}

	// Keep every parent's identity so a hidden child never becomes a new
	// top-level card. Cut outgoing links of excluded children before their
	// waits, screen questions or active roles can roll up into a visible card.
	s.Works = slices.Clone(s.Works)
	works := map[[2]string]WorkItem{}
	for i, w := range s.Works {
		if !current[w.Crew] {
			s.Works[i].Parents = nil
			continue
		}
		works[[2]string{w.Crew, w.ID}] = w
	}
	holds := map[[2]string]string{}
	for _, t := range s.Todo {
		if current[t.Crew] && t.Waits() && t.Holds {
			holds[[2]string{t.Crew, t.ID}] = t.Blocks
		}
	}
	words := strings.FieldsFunc(strings.ToLower(question), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' && r != '#'
	})
	var requests, checks, working, queued int
	selected := card == ""
	for _, c := range BoardOf(s, orgs).Cards {
		if !current[c.At] || org != "" && c.Org != org {
			continue
		}
		switch c.Column {
		case BoardYou:
			if c.NeedKind == "check" {
				checks++
			} else {
				requests++
			}
		case BoardWork:
			working++
		case BoardQueue:
			queued++
		}
		blocked, held := holds[[2]string{c.NeedAt, c.NeedID}]
		f := cardFact(c, works[[2]string{c.At, c.ID}], held, s.Now)
		if blocked != "" && c.NeedAt == c.At {
			f.Detail += " This holds up " + txt.ClipRunes(blocked, 60) + "."
		}
		switch {
		case card != "" && c.Key == card:
			selected = true
			f.rank = -20
		case c.ID != "" && slices.Contains(words, strings.ToLower(c.ID)):
			f.rank = -19
		}
		d.Facts = append(d.Facts, f)
	}
	if !selected {
		return Diagnosis{Now: s.Now, Partial: true, Night: Readiness{Incomplete: true}, Summary: "This card is no longer available in the current view. Close it and refresh the board.", Facts: []Fact{}}
	}
	for _, c := range s.Crews {
		if !current[c.Key] {
			continue
		}
		if d.OwnerLang == "" {
			d.OwnerLang = c.OwnerLang
		}
		paused := c.Dormant || !c.Stopped.IsZero()
		if c.Silent && !c.Spare && !paused {
			d.Facts = append(d.Facts, Fact{Kind: "silent", Crew: c.Key, Title: "No recent heartbeat",
				Detail: "Check whether this crew’s ticker is running. It has no heartbeat in the last hour.", rank: 2})
		}
		for _, r := range c.Roles {
			if r.Away {
				continue
			}
			d.Facts = append(d.Facts, roleFacts(c.Key, r, s.Now, paused)...)
		}
	}
	for _, a := range s.Alarms {
		if current[a.Crew] && a.Undelivered != "" {
			d.Facts = append(d.Facts, Fact{Kind: "reminder", Crew: a.Crew, Title: "Reminder delivery pending or failed",
				Detail: "Check the reminder’s delivery status before sending it again.", rank: 3})
		}
	}
	d.Night = Readiness{Crews: len(current), Incomplete: d.Partial || len(current) == 0}
	for i, f := range d.Facts {
		if f.Review || f.Card == "" && f.rank <= 3 {
			d.Night.Signals++
			d.Facts[i].Review = true
		}
		if f.rank >= 0 && (slices.Contains(words, strings.ToLower(f.Crew)) || slices.Contains(words, strings.ToLower(f.Role))) {
			d.Facts[i].rank -= 10
		}
	}
	slices.SortStableFunc(d.Facts, func(a, b Fact) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(b.impact, a.impact))
	})
	if len(d.Facts) > maxFacts {
		d.Facts = d.Facts[:maxFacts]
		d.Truncated = true
	}
	switch {
	case len(current) == 0 && d.Partial:
		d.Summary = "No current crew data. Refresh before drawing conclusions."
	case len(current) == 0:
		d.Summary = "No crews in this view. Check the organization selector."
	default:
		d.Summary = fmt.Sprintf("%d %s for you · %d %s · %d in progress · %d queued.",
			requests, txt.Plural(requests, "request", "requests"), checks, txt.Plural(checks, "check", "checks"), working, queued)
		if d.Partial {
			d.Summary += " Some crews could not be verified. Counts exclude them."
		}
		if len(d.Facts) > 0 && d.Facts[0].rank <= 3 {
			first := d.Facts[0]
			if who := strings.TrimSpace(first.Crew + " " + first.Role); who != "" {
				d.Summary += "\n" + who + " · " + first.Title
			}
		}
	}
	return d
}

func cardFact(c Card, w WorkItem, holds bool, now time.Time) Fact {
	f := Fact{Crew: c.At, Role: c.Role, Card: c.Key, Kind: c.Column, rank: 6}
	// A talk title can be the first line of a private conversation. An ask's
	// fallback title can be the full question. Only send work and task titles.
	switch c.Kind {
	case "talk":
		f.Title = "Session"
	case "ask":
		f.Title = "Request"
		if c.Column == BoardResult {
			f.Title = "Result"
		}
	default:
		f.Title = txt.ClipRunes(strings.Join(strings.Fields(c.Title), " "), 120)
	}
	if c.ID != "" {
		f.Title = strings.TrimSpace(c.ID + " " + f.Title)
	}
	if c.Kind != "work" && f.Role == "" && len(c.Roles) > 0 {
		f.Role = c.Roles[0]
	}
	switch c.Column {
	case BoardYou:
		f.Kind, f.rank, f.Detail = "request", 2, "Open Todo to see the question and the available choices."
		if c.NeedKind == "check" {
			f.Kind, f.rank, f.Detail = "check", 3, "A check is ready for review in Todo."
			if c.Kind == "ask" {
				f.Title = c.ID + " Check"
			}
			if holds {
				f.rank, f.Detail = 1, "Work is waiting for your review in Todo."
			}
		} else if holds {
			f.rank, f.Detail = 1, "Work is waiting for your answer in Todo."
		}
		if c.Impact != nil {
			f.impact = c.Impact.Score
			if n := len(c.Impact.Affected); n > 0 {
				f.Detail += fmt.Sprintf(" %d linked %s.", n, txt.Plural(n, "item", "items"))
			}
		}
	case BoardResult:
		f.Detail = "Unread result. No decision is requested."
	case BoardDone:
		f.Detail = "Closed today."
	case BoardWork:
		f.rank, f.Detail = 5, "In progress."
	case BoardQueue:
		f.rank = 4
		f.Detail = map[string]string{
			"turn":     "Queued. No blocker is recorded.",
			"role":     "Waiting for a role or person.",
			"date":     "Waiting for a scheduled date.",
			"later":    "Parked for later.",
			"outside":  "Waiting for an external dependency.",
			"owner":    "Waiting on the owner.",
			"work":     "Waiting for another work item.",
			"pace":     "Waiting for plan capacity.",
			"delivery": "Agreed evidence is missing. Open the work to check what is required.",
		}[c.Waits]
		if c.Waits == "delivery" || c.Waits == "owner" {
			f.rank = 3
		}
		switch {
		case w.AnsweredWait:
			f.rank, f.Detail = 4, "Already answered. The team has the next move."
		case w.Status.WaitsOn == "ledger":
			f.rank, f.Detail = 2, "Incomplete records. Check unreadable tasks, works and questions before closing."
		case w.Status.Ready:
			f.rank, f.Detail = 4, "Ready to close on the next sweep."
		case w.Status.Idle:
			f.rank, f.Detail = 3, "No active step. Check whether to add a step or close the work."
		}
	}
	if c.Asks != nil {
		if c.Kind != "work" {
			f.Role = c.Asks.Role
		}
		f.rank = 1
		if c.Column != BoardYou {
			f.Kind, f.Detail = "screen", ""
		}
		f.Detail = strings.TrimSpace(f.Detail + " A question is open on the role’s screen. Review it before continuing.")
	}
	if c.Of > 0 {
		f.Detail += fmt.Sprintf(" %d of %d steps and parts done.", c.Done, c.Of)
	}
	if !c.Since.IsZero() && now.Sub(c.Since) >= time.Minute {
		f.Detail += " Board timestamp " + txt.Age(now.Sub(c.Since)) + " ago."
	}
	f.Review = f.rank <= 3
	return f
}

func roleFacts(crew string, r Role, now time.Time, paused bool) []Fact {
	var facts []Fact
	add := func(kind, title, detail string, rank int) {
		facts = append(facts, Fact{Kind: kind, Crew: crew, Role: r.Role, Title: title, Detail: detail, rank: rank})
	}
	if r.Attention > 0 {
		add("uncertain", "Delivery needs verification", fmt.Sprintf("%d %s may already have arrived. Check the recipient’s conversation before retrying.", r.Attention, txt.Plural(r.Attention, "message", "messages")), 0)
	}
	if n := r.Failed - r.Attention; n > 0 {
		add("failed", "Message delivery failed", fmt.Sprintf("%d failed %s. Check the role’s delivery queue.", n, txt.Plural(n, "message", "messages")), 2)
	}
	if paused {
		return facts
	}
	if r.Broken || r.Problem != "" {
		add("role", "Role needs attention", "Check this role’s availability and last session in People.", 2)
	}
	hold := func(until time.Time) string {
		if until.After(now) {
			return " Delivery hold until " + until.Format(time.RFC3339) + "."
		}
		return ""
	}
	if r.PlanHeld != "" {
		add("pace", "Automatic delivery paused", "Plan usage reached its threshold."+hold(r.PlanHeldUntil), 3)
	}
	if r.Inbox > 0 {
		add("inbox", "Queued messages", fmt.Sprintf("%d %s in the role’s inbox.", r.Inbox, txt.Plural(r.Inbox, "message", "messages")), 4)
	}
	if r.State != shift.PresenceUp {
		if len(facts) == 0 && r.State == shift.PresenceDown {
			add("off", "No active session", "An idle role can be down by design.", 7)
		}
		return facts
	}
	switch r.TurnErrorKind {
	case "limit":
		add("limit", "Usage limit reported", "The last turn reported a limit. Check the reset time before retrying."+hold(r.TurnErrorHeldUntil), 2)
	case "account":
		add("account", "Account issue reported", "Check the provider account and model availability."+hold(r.TurnErrorHeldUntil), 2)
	}
	if r.Stuck && Working(r.Status) {
		detail := "Busy beyond the crew’s threshold. Check progress before intervening."
		if !r.Since.IsZero() && now.Sub(r.Since) >= time.Minute {
			detail = "Busy for " + txt.Age(now.Sub(r.Since)) + ". Check recent progress before intervening."
		}
		add("long", "Long turn", detail, 3)
	}
	if len(facts) == 0 {
		switch {
		case r.Status == "idle":
			add("idle", "Idle", "The role is up and ready for work.", 7)
		case Working(r.Status):
			add("busy", "Working", "The session is active.", 7)
		case r.Status == "unknown":
			add("unknown", "Session status unavailable", "Check the latest session in People.", 3)
		}
	}
	return facts
}
