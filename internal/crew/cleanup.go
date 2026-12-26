package crew

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// What the work leaves on a machine outside a task's worktree only grows: a database container, a stand, a browser
// profile made for one task stays after the task is closed, because nothing ties it back to the task. With cleanup in the
// crew file the ticker clears it once a day: a thing whose name carries a task's number goes once that task has been
// done or dropped for a while, and the commands under daily run as they are (what can be rebuilt: stopped containers,
// build caches). zmina decides only by the ledger: a name that matches no rule, a number no task has, a task that is
// open, waiting or parked, all stay.

// The cleanup's defaults and bounds.
const (
	// DefaultCleanupAfter is how long a task has to be closed before what it left goes; minCleanupAfter the least a
	// crew file may say: a task closed today is often opened again tomorrow.
	DefaultCleanupAfter = 7 * 24 * time.Hour
	minCleanupAfter     = 24 * time.Hour
	// DefaultCleanupTimeout is the most one command of the pass may take.
	DefaultCleanupTimeout = 5 * time.Minute

	// leftoverTask stands for the task's number in a leftover's name, leftoverName for the name in its remove command.
	leftoverTask = "{task}"
	leftoverName = "{name}"
	// leftoverChars are the characters a leftover's name may have: what a container, a volume, a dataset or a
	// directory is called by. Nothing a shell reads, so a name goes into a command line as it is.
	leftoverChars = `A-Za-z0-9._:@+-`
	// leftoverNoDigit are those characters without the digits: what may follow a task's number.
	leftoverNoDigit = `A-Za-z._:@+-`
)

var (
	leftoverNameRe = regexp.MustCompile(`^[A-Za-z0-9][` + leftoverChars + `]*$`)
	leftoverKeyRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	// leftoverPatternRe is what a name pattern may be made of: the characters of a name, * and {task}.
	leftoverPatternRe = regexp.MustCompile(`^([*` + leftoverChars + `]|\{task\})+$`)
	// leftoverInVarRe finds {name} where a shell would take the name for (a part of) a variable's: $x_{name}, ${name},
	// ${x:-{name}}.
	leftoverInVarRe = regexp.MustCompile(`\$(?:[A-Za-z0-9_]*|\{[^}]*)\{name\}`)
)

// Cleanup is the ticker's daily clearing of what the work leaves on this machine; off unless the crew file gives a
// block with a leftover or a daily command.
type Cleanup struct {
	// After is how long a task has been closed before its leftovers go (7d; at least 1d). Timeout is the most one
	// command may take (5m).
	After   string `yaml:"after,omitempty"`
	Timeout string `yaml:"timeout,omitempty"`
	// Leftovers are the kinds of thing a task leaves, each under a name of its own for the log.
	Leftovers map[string]TaskLeftover `yaml:"leftovers,omitempty"`
	// Daily are commands run once a day as they are, in this order: what can be rebuilt.
	Daily []Command `yaml:"daily,omitempty"`
}

// TaskLeftover is one kind of thing a task leaves on the machine. List prints the names there are now, one a line.
// Name says which of them belong to a task and to which: {task} stands for the task's number (T-12: 12), * for any
// run of a name's characters; the whole name has to match. Remove is run once for each name whose task was closed
// long enough ago, {name} standing for the name.
type TaskLeftover struct {
	List   Command `yaml:"list"`
	Name   string  `yaml:"name"`
	Remove Command `yaml:"remove"`
}

// UnmarshalYAML reads a block, or off.
func (c *Cleanup) UnmarshalYAML(n *yaml.Node) error {
	*c = Cleanup{}

	switch n.Kind {
	case yaml.ScalarNode:
		switch strings.ToLower(strings.TrimSpace(n.Value)) {
		case "off", "false", "no", "":
			return nil
		}

		return fmt.Errorf("cleanup: want a block or off, not %q", n.Value)
	case yaml.MappingNode:
		// A key that is not one of these is refused, not skipped: afer: 30d would leave the span at its default, and
		// things would go three weeks before the owner meant.
		if err := onlyKeys(n, "after", "timeout", "leftovers", "daily"); err != nil {
			return fmt.Errorf("cleanup: %w", err)
		}

		type plain Cleanup

		var p plain
		if err := n.Decode(&p); err != nil {
			return fmt.Errorf("cleanup: %w", err)
		}

		*c = Cleanup(p)

		return nil
	}

	return fmt.Errorf("cleanup: want a block or off")
}

// UnmarshalYAML reads one kind's block, and refuses a key it does not know.
func (l *TaskLeftover) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: a leftover is a block with list, name and remove", n.Line)
	}

	if err := onlyKeys(n, "list", "name", "remove"); err != nil {
		return err
	}

	type plain TaskLeftover

	var p plain
	if err := n.Decode(&p); err != nil {
		return err
	}

	*l = TaskLeftover(p)

	return nil
}

// onlyKeys refuses a mapping with a key that is none of known, naming it and its line.
func onlyKeys(n *yaml.Node, known ...string) error {
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i]
		// A key is written out: an alias would be read by its anchor's name, not by what it stands for.
		if k.Kind != yaml.ScalarNode || !slices.Contains(known, k.Value) {
			return fmt.Errorf("line %d: no key %q here, the keys are %s", k.Line, k.Value, strings.Join(known, ", "))
		}
	}

	return nil
}

// On says whether the ticker runs the daily pass: there is something for it to do.
func (c *Cleanup) On() bool { return c != nil && (len(c.Leftovers) > 0 || len(c.Daily) > 0) }

// AfterD is how long a task has to be closed before what it left goes.
func (c *Cleanup) AfterD() time.Duration {
	if c == nil {
		return DefaultCleanupAfter
	}

	d, err := ParseSpan(c.After)
	if err != nil || d < minCleanupAfter {
		return DefaultCleanupAfter
	}

	return d
}

// TimeoutD is the most one command of the pass may take.
func (c *Cleanup) TimeoutD() time.Duration {
	if c == nil {
		return DefaultCleanupTimeout
	}

	d, err := ParseSpan(c.Timeout)
	if err != nil || d <= 0 {
		return DefaultCleanupTimeout
	}

	return d
}

// Kinds are the leftovers' own names, sorted: the order the pass takes them in.
func (c *Cleanup) Kinds() []string {
	if c == nil {
		return nil
	}

	out := make([]string, 0, len(c.Leftovers))
	for k := range c.Leftovers {
		out = append(out, k)
	}

	slices.Sort(out)

	return out
}

func (c *Cleanup) check() error {
	if c == nil {
		return nil
	}

	if v := strings.TrimSpace(c.After); v != "" {
		d, err := ParseSpan(v)
		if err != nil {
			return fmt.Errorf("cleanup.after %w", err)
		}

		if d < minCleanupAfter {
			return fmt.Errorf("cleanup.after %q: 1d at least, a task closed today is often opened again tomorrow", v)
		}
	}

	if v := strings.TrimSpace(c.Timeout); v != "" {
		if d, err := ParseSpan(v); err != nil || d <= 0 {
			return fmt.Errorf("cleanup.timeout %q: a span such as 90s, 5m or 1h", v)
		}
	}

	for _, kind := range c.Kinds() {
		if !leftoverKeyRe.MatchString(kind) {
			return fmt.Errorf("cleanup.leftovers.%s: a name of small letters, digits, - and _", kind)
		}

		if err := c.Leftovers[kind].check(); err != nil {
			return fmt.Errorf("cleanup.leftovers.%s.%w", kind, err)
		}
	}

	for i, cmd := range c.Daily {
		if cmd.Empty() {
			return fmt.Errorf("cleanup.daily: command %d is empty", i+1)
		}
	}

	return nil
}

func (l TaskLeftover) check() error {
	if l.List.Empty() {
		return fmt.Errorf("list: the command that prints the names there are, one a line")
	}

	if l.Remove.Empty() {
		return fmt.Errorf("remove: the command that removes one, %s standing for its name", leftoverName)
	}

	if !slices.ContainsFunc(l.Remove.Line(), func(w string) bool { return strings.Contains(w, leftoverName) }) {
		return fmt.Errorf("remove has no %s: it would not know what to remove", leftoverName)
	}

	// Once the name is put in, a shell reads $STAND_{name} and ${name} as a variable of its own, which is empty:
	// rm -rf ~/stands/$t27 removes ~/stands/. A list may be a shell too ([sh, -c, ...]), so every word is looked at.
	for _, w := range l.Remove.Line() {
		if leftoverInVarRe.MatchString(w) {
			return fmt.Errorf("remove has %s right after a $, or inside ${...}: once the name is put in, a shell would read "+
				"it as a variable of its own. Write %s apart from any $, or use \"$ZMINA_LEFTOVER\"", leftoverName, leftoverName)
		}
	}

	if _, err := leftoverMatcher(l.Name); err != nil {
		return fmt.Errorf("name %q: %w", l.Name, err)
	}

	return nil
}

// leftoverMatcher turns a name pattern into the expression a whole name has to match, the task's number its one group.
// A pattern is taken only when every name it matches can be read one way: the number has a start (a character that is
// no digit and no * right before it), an end (no digit after it, a * between or not), and a * stands on one side of
// it only (with one on each, stand-t12-t2 would be T-12's and T-2's).
func leftoverMatcher(pattern string) (*regexp.Regexp, error) {
	p := strings.TrimSpace(pattern)
	for strings.Contains(p, "**") {
		p = strings.ReplaceAll(p, "**", "*")
	}

	switch {
	case p == "":
		return nil, fmt.Errorf("the names that belong to a task, such as db-t%s or t%s-*", leftoverTask, leftoverTask)
	case !leftoverPatternRe.MatchString(p):
		return nil, fmt.Errorf("letters, digits, . _ : @ + -, * and %s only", leftoverTask)
	case strings.Count(p, leftoverTask) != 1:
		return nil, fmt.Errorf("%s once: the place of the task's number", leftoverTask)
	}

	before, after, _ := strings.Cut(p, leftoverTask)

	if before == "" || strings.HasSuffix(before, "*") || isDigit(before[len(before)-1]) {
		return nil, fmt.Errorf("a character that is no digit and no * right before %s, so the number has a start", leftoverTask)
	}

	if rest := strings.TrimPrefix(after, "*"); rest != "" && isDigit(rest[0]) {
		return nil, fmt.Errorf("no digit right after %s, nor after a * that follows it, so the number has an end", leftoverTask)
	}

	if c := p[0]; c != '*' && !isDigit(c) && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
		return nil, fmt.Errorf("a letter, a digit or a * first: a name begins with a letter or a digit, so this would match none")
	}

	if strings.Contains(before, "*") && strings.Contains(after, "*") {
		return nil, fmt.Errorf("a * before %s or after it, not both: a name could be read as two tasks'", leftoverTask)
	}

	glob := func(s string) string {
		return strings.ReplaceAll(regexp.QuoteMeta(s), `\*`, `[`+leftoverChars+`]*`)
	}

	tail := glob(after)
	if rest, ok := strings.CutPrefix(after, "*"); ok {
		// What follows the number does not start with a digit: it would be the number's own.
		tail = `(?:[` + leftoverNoDigit + `][` + leftoverChars + `]*)?` + glob(rest)
	}

	return regexp.Compile(`^` + glob(before) + `([0-9]{1,9})` + tail + `$`)
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

// TaskOf is the number of the task a name belongs to by the leftover's pattern; ok false for a name that is not a
// leftover's (it does not match, or it has a character a name may not have).
func (l TaskLeftover) TaskOf(name string) (number int, ok bool) {
	if !leftoverNameRe.MatchString(name) {
		return 0, false
	}

	re, err := leftoverMatcher(l.Name)
	if err != nil {
		return 0, false
	}

	m := re.FindStringSubmatch(name)
	if m == nil {
		return 0, false
	}

	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 {
		return 0, false
	}

	return n, true
}

// RemoveLine is the command line that removes the leftover called name: Remove with name in place of {name}. The
// name is one TaskOf took, so it has nothing a shell reads by itself; check keeps {name} away from a $, where the
// characters around it would make it one.
func (l TaskLeftover) RemoveLine(name string) []string {
	if l.Remove.Argv == nil {
		return Command{Shell: strings.ReplaceAll(l.Remove.Shell, leftoverName, name)}.ExecLine()
	}

	argv := make([]string, len(l.Remove.Argv))
	for i, w := range l.Remove.Argv {
		argv[i] = strings.ReplaceAll(w, leftoverName, name)
	}

	return Command{Argv: argv}.ExecLine()
}
