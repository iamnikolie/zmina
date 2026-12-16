package crew

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Dispatch is the crew's dispatch rules (the dispatch: block): what the dispatcher does by itself, in code, when a line
// of a kind comes (Orders), what its model run reads for every line no order covers (Notes), and the ladder's limits.
// The built-in dispatcher (runtime: pass) applies them; a Claude dispatcher does not read them (the check warns).
// Absent: no orders, no notes, the default limits, as before.
type Dispatch struct {
	Orders []Order         `yaml:"orders"`
	Notes  []string        `yaml:"notes"`
	Limits *DispatchLimits `yaml:"limits"`
}

// Order is one standing order: when a line of this kind comes, take this step; why says whose word it is.
type Order struct {
	ID   string    `yaml:"id"`
	When OrderWhen `yaml:"when"`
	Do   OrderDo   `yaml:"do"`
	Why  string    `yaml:"why"`
}

// OrderWhen is the line an order takes: exactly one of Watch, From and Notice, narrowed by Role and Has.
type OrderWhen struct {
	// Watch is a watch's note: the watch's name.
	Watch string `yaml:"watch"`
	// From is a signal's sender: a role of this crew (dev, or dev* for it and its copies), another crew, zmina (its own
	// housekeeping) or owner (his answers and requests).
	From string `yaml:"from"`
	// Notice is a notice of the shift about a role (OrderNotices).
	Notice string `yaml:"notice"`
	// Role narrows a notice to a role (dev, dev* for it and its copies).
	Role string `yaml:"role"`
	// Has narrows to a line that holds these words, case aside.
	Has string `yaml:"has"`
}

// OrderDo is the step an order takes: exactly one of Task, Tell, Restart, Owner and None.
type OrderDo struct {
	// Task files a task for a role, or route for the crew's routes to pick one; Title and Text say what (Text defaults to
	// the line itself).
	Task string `yaml:"task"`
	// Tell is a line to a role: To, else the role the line is about.
	Tell string `yaml:"tell"`
	To   string `yaml:"to"`
	// Restart restarts the role the line is about, within the ladder.
	Restart bool `yaml:"restart"`
	// Owner is a question to the owner's todo: its title; Text the question, the line itself by default.
	Owner string `yaml:"owner"`
	// None takes the line as seen: nothing to do.
	None    bool   `yaml:"none"`
	Title   string `yaml:"title"`
	Text    string `yaml:"text"`
	Kind    string `yaml:"kind"`
	Project string `yaml:"project"`
	// OncePer keeps the step from being taken twice for the same url, subject, role or task, or more than once a day.
	OncePer string `yaml:"once_per"`
}

// DispatchLimits are the ladder's limits: nudges about a role in the window before a restart, questions to the owner a
// day, and the window the steps about a role count in.
type DispatchLimits struct {
	Nudges         int    `yaml:"nudges"`
	OwnerQuestions int    `yaml:"owner_questions"`
	Window         string `yaml:"window"`
}

// The default limits.
const (
	DefaultDispatchNudges = 2
	DefaultOwnerQuestions = 4
	DefaultDispatchWindow = 4 * time.Hour
)

// OrderNotices are the shift's notices an order may name: a role idle holding a task, idle, busy past its time, at a
// screen with no input line, ended, a task handed to a role that has not taken it.
var OrderNotices = []string{"idle-holding", "idle", "busy", "blocked", "ended", "unstarted", "loop"}

// OrderOnce are what once_per may name.
var OrderOnce = []string{"url", "subject", "role", "task", "day"}

// NudgesMax is how many nudges about a role the window allows.
func (d *Dispatch) NudgesMax() int {
	if d != nil && d.Limits != nil && d.Limits.Nudges > 0 {
		return d.Limits.Nudges
	}

	return DefaultDispatchNudges
}

// OwnerMax is how many questions to the owner a day allows.
func (d *Dispatch) OwnerMax() int {
	if d != nil && d.Limits != nil && d.Limits.OwnerQuestions > 0 {
		return d.Limits.OwnerQuestions
	}

	return DefaultOwnerQuestions
}

// WindowSpan is how long the steps about a role count.
func (d *Dispatch) WindowSpan() time.Duration {
	if d == nil || d.Limits == nil {
		return DefaultDispatchWindow
	}

	return spanOr(d.Limits.Window, DefaultDispatchWindow)
}

var orderIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// orderFields are the {fields} a step's text may use, by what the line is.
var orderFields = regexp.MustCompile(`\{([a-z_]+)\}`)

// checkDispatch says what is wrong with the dispatch block: an order with no id or one used twice, a line no order can
// name (an unknown watch, notice or role), a step that is none or two, a step about a role on a line that names none,
// a field its line does not have, an unknown once_per, two orders on the same line, or limits out of range.
func (c *Crew) checkDispatch() error {
	d := c.Dispatch
	if d == nil {
		return nil
	}

	seen := map[string]bool{}
	whens := map[OrderWhen]string{}

	for i, o := range d.Orders {
		at := fmt.Sprintf("dispatch: order %d", i+1)
		if o.ID != "" {
			at = "dispatch: order " + o.ID
		}

		switch {
		case !orderIDRe.MatchString(o.ID):
			return fmt.Errorf("%s: id is a short name of lower-case letters, digits and dashes (call-summaries)", at)
		case seen[o.ID]:
			return fmt.Errorf("%s: another order has this id", at)
		}

		seen[o.ID] = true

		if err := c.checkWhen(o.When); err != nil {
			return fmt.Errorf("%s: when: %w", at, err)
		}

		if other, ok := whens[o.When]; ok {
			return fmt.Errorf("%s: when is the same as order %s's: one line, one order", at, other)
		}

		whens[o.When] = o.ID

		if err := c.checkDo(o.When, o.Do); err != nil {
			return fmt.Errorf("%s: do: %w", at, err)
		}
	}

	for i, n := range d.Notes {
		if strings.TrimSpace(n) == "" {
			return fmt.Errorf("dispatch: note %d is empty", i+1)
		}
	}

	if l := d.Limits; l != nil {
		if l.Nudges < 0 || l.Nudges > 5 {
			return fmt.Errorf("dispatch: limits: nudges is from 1 to 5 (0 or no key: %d)", DefaultDispatchNudges)
		}

		if l.OwnerQuestions < 0 || l.OwnerQuestions > 20 {
			return fmt.Errorf("dispatch: limits: owner_questions is from 1 to 20 a day (0 or no key: %d)", DefaultOwnerQuestions)
		}

		if strings.TrimSpace(l.Window) != "" {
			if w, err := ParseSpan(l.Window); err != nil || w < 30*time.Minute || w > 48*time.Hour {
				return fmt.Errorf("dispatch: limits: window %q is a span from 30m to 48h", l.Window)
			}
		}
	}

	return nil
}

func (c *Crew) checkWhen(w OrderWhen) error {
	set := 0

	for _, v := range []string{w.Watch, w.From, w.Notice} {
		if strings.TrimSpace(v) != "" {
			set++
		}
	}

	if set != 1 {
		return fmt.Errorf("one of watch (a watch's note), from (a signal's sender) or notice (%s)",
			strings.Join(OrderNotices, ", "))
	}

	switch {
	case w.Watch != "":
		if _, ok := c.Watches[w.Watch]; !ok {
			return fmt.Errorf("watch %q is not one of the crew's watches (%s)", w.Watch, strings.Join(c.watchNames(), ", "))
		}
	case w.Notice != "":
		if !slices.Contains(OrderNotices, w.Notice) {
			return fmt.Errorf("notice %q is none of %s", w.Notice, strings.Join(OrderNotices, ", "))
		}
	case w.From != "":
		if strings.HasSuffix(w.From, "*") && !c.isRole(w.From) {
			return fmt.Errorf("from %q: a family is a role of this crew and its copies (dev*)", w.From)
		}
	}

	if w.Role != "" {
		if w.Notice == "" {
			return fmt.Errorf("role narrows a notice; a signal's sender is from")
		}

		if !c.isRole(w.Role) {
			return fmt.Errorf("role %q is not one of the roles (%s)", w.Role, strings.Join(c.Names(), ", "))
		}
	}

	return nil
}

// isRole says whether name is a role of the crew, or a role and its copies (dev*).
func (c *Crew) isRole(name string) bool {
	_, ok := c.Roles[strings.TrimSuffix(name, "*")]

	return ok && name != "*"
}

func (c *Crew) watchNames() []string {
	names := make([]string, 0, len(c.Watches))
	for n := range c.Watches {
		names = append(names, n)
	}

	slices.Sort(names)

	return names
}

// aboutRole says whether the lines an order takes name a role: a notice, or a signal from one of the crew's roles.
func (c *Crew) aboutRole(w OrderWhen) bool {
	return w.Notice != "" || (w.From != "" && c.isRole(w.From))
}

func (c *Crew) checkDo(w OrderWhen, d OrderDo) error {
	steps := 0

	for _, on := range []bool{d.Task != "", d.Tell != "", d.Restart, d.Owner != "", d.None} {
		if on {
			steps++
		}
	}

	if steps != 1 {
		return fmt.Errorf("one step of task (a role, or route), tell, restart, owner or none")
	}

	if d.Task != "" && d.Task != "route" {
		if !c.isPlainRole(d.Task) {
			return fmt.Errorf("task %q: a role of this crew, or route for the routes to pick", d.Task)
		}

		if why := c.TakesNoTask(d.Task); why != "" {
			return fmt.Errorf("task %s: %s", d.Task, why)
		}
	}

	switch {
	case d.Tell != "" && d.To != "" && !c.isPlainRole(d.To):
		return fmt.Errorf("to %q is not one of the roles", d.To)
	case d.Tell != "" && d.To == "" && !c.aboutRole(w):
		return fmt.Errorf("tell goes to the role the line is about, and this line is about none: say to")
	case d.Restart && !c.aboutRole(w):
		return fmt.Errorf("restart restarts the role the line is about, and this line is about none")
	case d.Task != "" && strings.TrimSpace(d.Title) == "":
		return fmt.Errorf("task needs a title: one plain sentence of what is asked")
	case d.OncePer != "" && !slices.Contains(OrderOnce, d.OncePer):
		return fmt.Errorf("once_per %q is none of %s", d.OncePer, strings.Join(OrderOnce, ", "))
	case d.OncePer == "url" && w.Watch == "":
		return fmt.Errorf("once_per: url is for a watch's note, which carries one")
	case (d.OncePer == "role" || d.OncePer == "task") && w.Notice == "":
		return fmt.Errorf("once_per: %s is for a notice, which names one", d.OncePer)
	}

	for _, t := range []string{d.Tell, d.Title, d.Text, d.Owner} {
		for _, m := range orderFields.FindAllStringSubmatch(t, -1) {
			if err := fieldFor(w, m[1], c.aboutRole(w)); err != nil {
				return err
			}
		}
	}

	return nil
}

// isPlainRole says whether name is a role key of the crew, not a family.
func (c *Crew) isPlainRole(name string) bool {
	_, ok := c.Roles[name]

	return ok
}

// fieldFor says whether a step's text may use {field} on the lines w takes.
func fieldFor(w OrderWhen, field string, aboutRole bool) error {
	switch field {
	case "text", "subject", "from":
		return nil
	case "url":
		if w.Watch != "" {
			return nil
		}
	case "role":
		if aboutRole {
			return nil
		}
	case "task":
		if w.Notice != "" {
			return nil
		}
	default:
		return fmt.Errorf("{%s} is no field: {text}, {subject}, {from}, {url} (a watch's note), {role} and {task} (a notice)", field)
	}

	return fmt.Errorf("{%s}: these lines have none", field)
}

// ProposedDispatch validates a replacement dispatch block in the same crew.
// It never loads another crew's stores or applies the proposal.
func (c *Crew) ProposedDispatch(raw []byte) (*Dispatch, error) {
	var proposal struct {
		Dispatch *Dispatch `yaml:"dispatch"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&proposal); err != nil {
		return nil, err
	}
	if proposal.Dispatch == nil {
		return nil, fmt.Errorf("candidate needs a dispatch block")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("candidate must have one YAML document")
	}
	check := *c
	check.Warnings = nil
	check.Dispatch = proposal.Dispatch
	if err := check.checkDispatch(); err != nil {
		return nil, err
	}
	return proposal.Dispatch, nil
}
