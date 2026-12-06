package crew

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/rule"
)

// RuleMode is how a kind of typed question is decided: off (the owner, as before), shadow (the owner still, the rule's verdict
// kept hidden from him until he answered, then compared with his answer) or on (a yes of the rule closes the ask).
type RuleMode string

const (
	RuleOff    RuleMode = "off"
	RuleShadow RuleMode = "shadow"
	RuleOn     RuleMode = "on"
)

// RuleKinds are the kinds of typed question a rule can decide, in the order they are said: accept (reviewed work into local
// main), crew-sync (a crew push), seat (one more instance of a role), priority (which crew's held start goes first). They are the
// rules engine's own list.
var RuleKinds = rule.Kinds

// ruleModes are the modes a kind may be written with.
var ruleModes = []RuleMode{RuleOff, RuleShadow, RuleOn}

// Rules is the crew file's rules: block, the owner's word on which kinds of typed question a rule decides and how: `rules:
// {accept: shadow}`. Absent, off, or a kind it does not name: off, and every question goes to the owner as before. Only the owner
// writes it: a rule that decides in his place is his to allow.
type Rules struct {
	modes map[string]RuleMode
	// seatMax is rules.seat.max, the most instances the seat rule may bring a role to (0: not set, and the rule never says yes).
	seatMax int
	// meaning is rules.criteria: the mode of each kind read by meaning, by its criteria kind's name (card: on is criteria:card).
	meaning map[string]RuleMode
	// pings is rules.pings: the most samples of accepted drafts a day that go to the owner at once, as decides (0: none; every
	// sample is a look, for his digest).
	pings int
}

// MaxPings is the most rules.pings may be.
const MaxPings = 50

// Pings is rules.pings: the most samples a day that reach the owner at once; 0 when the file sets none.
func (r Rules) Pings() int { return r.pings }

// ValidKind reports whether kind is one a rule may decide: one of RuleKinds, or a kind read by meaning (criteria:<kind>).
func ValidKind(kind string) bool { return rule.IsKind(kind) }

// KindsWord is the kinds a rule decides, as an error names them.
func KindsWord() string { return strings.Join(RuleKinds, ", ") + ", criteria:<kind>" }

// Kinds are the kinds the file can name, in the order they are said: RuleKinds, then each kind read by meaning the file names,
// by name.
func (r Rules) Kinds() []string {
	out := slices.Clone(RuleKinds)

	names := make([]string, 0, len(r.meaning))
	for k := range r.meaning {
		names = append(names, k)
	}

	slices.Sort(names)

	for _, k := range names {
		out = append(out, rule.Meaning(k))
	}

	return out
}

// SeatMax is rules.seat.max: the most instances the seat rule may bring a role to; 0 when the file sets none.
func (r Rules) SeatMax() int { return r.seatMax }

// Mode is the mode the file gives kind: off when it names none.
func (r Rules) Mode(kind string) RuleMode {
	if k, ok := rule.MeaningOf(kind); ok {
		if m, ok := r.meaning[k]; ok {
			return m
		}

		return RuleOff
	}

	if m, ok := r.modes[kind]; ok {
		return m
	}

	return RuleOff
}

// Set is each kind the file does not leave off, as "kind mode", in RuleKinds' order, seat with its max ("seat shadow max 3"):
// empty when every kind is off.
func (r Rules) Set() []string {
	var out []string

	for _, k := range r.Kinds() {
		if m := r.Mode(k); m != RuleOff {
			out = append(out, k+" "+string(m)+r.maxWords(k))
		}
	}

	return out
}

// String is Set joined, "none" when every kind is off.
func (r Rules) String() string {
	if set := r.Set(); len(set) > 0 {
		return strings.Join(set, ", ")
	}

	return "none"
}

// whole is every value the block holds, an off kind's max too: what RulesChange compares.
func (r Rules) whole() string {
	var out []string

	for _, k := range r.Kinds() {
		out = append(out, k+" "+string(r.Mode(k))+r.maxWords(k))
	}

	return strings.Join(append(out, "pings "+strconv.Itoa(r.pings)), ", ")
}

func (r Rules) maxWords(kind string) string {
	if kind == rule.KindSeat && r.seatMax > 0 {
		return " max " + strconv.Itoa(r.seatMax)
	}

	return ""
}

// UnmarshalYAML reads off, or a block of kind: mode; seat may be a block of its own, {mode: shadow, max: 3} (rules.seat.max: 1
// to MaxInstance); criteria is a block of the kinds read by meaning, {card: on}; pings a number, 0 to MaxPings. A kind, a mode or
// a key it does not know is an error, and so is a kind written twice: a mistyped one would be a rule that decides other than the
// owner wrote.
func (r *Rules) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		if v := strings.TrimSpace(n.Value); v == string(RuleOff) || v == "" {
			*r = Rules{}

			return nil
		}

		return fmt.Errorf("line %d: rules: %q: want off or {<kind>: off|shadow|on} (kinds: %s)", n.Line, n.Value,
			strings.Join(RuleKinds, ", "))
	}

	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: rules: want off or {<kind>: off|shadow|on} (kinds: %s)", n.Line, strings.Join(RuleKinds, ", "))
	}

	out := Rules{modes: map[string]RuleMode{}}
	seen := map[string]bool{}

	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]

		switch key.Value {
		case rulesCriteria, rulesPings:
			if seen[key.Value] {
				return fmt.Errorf("line %d: rules names %s twice", key.Line, key.Value)
			}

			seen[key.Value] = true

			var err error
			if key.Value == rulesPings {
				out.pings, err = pingsValue(value)
			} else {
				out.meaning, err = meaningBlock(value)
			}

			if err != nil {
				return err
			}

			continue
		}

		if !slices.Contains(RuleKinds, key.Value) {
			return fmt.Errorf("line %d: rules has no kind %q (%s)", key.Line, key.Value, strings.Join(RuleKinds, ", "))
		}

		if _, twice := out.modes[key.Value]; twice {
			return fmt.Errorf("line %d: rules names %s twice", key.Line, key.Value)
		}

		if key.Value == rule.KindSeat && value.Kind == yaml.MappingNode {
			var err error
			if value, out.seatMax, err = seatBlock(value); err != nil {
				return err
			}
		}

		if value.Kind != yaml.ScalarNode {
			return fmt.Errorf("line %d: rules %s is one mode: off, shadow or on", value.Line, key.Value)
		}

		mode := RuleMode(strings.TrimSpace(value.Value))
		if !slices.Contains(ruleModes, mode) {
			return fmt.Errorf("line %d: rules %s: %q is no mode: off, shadow or on", value.Line, key.Value, value.Value)
		}

		out.modes[key.Value] = mode
	}

	*r = out

	return nil
}

// The keys of rules: that are no kind: the kinds read by meaning, and the cap on their pings.
const (
	rulesCriteria = "criteria"
	rulesPings    = "pings"
)

// pingsValue reads rules.pings: a whole number, 0 to MaxPings.
func pingsValue(n *yaml.Node) (int, error) {
	v, err := strconv.Atoi(strings.TrimSpace(n.Value))
	if n.Kind != yaml.ScalarNode || err != nil || v < 0 || v > MaxPings {
		return 0, fmt.Errorf("line %d: rules pings: %q: a whole number of pings a day, 0 to %d", n.Line, n.Value, MaxPings)
	}

	return v, nil
}

// meaningBlock reads rules.criteria: a block of criteria kind: mode, {card: on}. A name that is no criteria kind's, a kind named
// twice or a mode it does not know is an error.
func meaningBlock(n *yaml.Node) (map[string]RuleMode, error) {
	if n.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("line %d: rules criteria: want {<kind>: off|shadow|on}, a kind of the owner's criteria each", n.Line)
	}

	out := map[string]RuleMode{}

	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]

		if _, ok := rule.MeaningOf(rule.Meaning(key.Value)); !ok {
			return nil, fmt.Errorf("line %d: rules criteria: %q is no kind's name (a lowercase word of letters and digits, dashes "+
				"inside)", key.Line, key.Value)
		}

		if _, twice := out[key.Value]; twice {
			return nil, fmt.Errorf("line %d: rules criteria names %s twice", key.Line, key.Value)
		}

		mode := RuleMode(strings.TrimSpace(value.Value))
		if value.Kind != yaml.ScalarNode || !slices.Contains(ruleModes, mode) {
			return nil, fmt.Errorf("line %d: rules criteria %s: %q is no mode: off, shadow or on", value.Line, key.Value, value.Value)
		}

		out[key.Value] = mode
	}

	return out, nil
}

// seatBlock reads rules: seat: written as a block, {mode: shadow, max: 3}: its mode's node, and max (1 to MaxInstance).
func seatBlock(n *yaml.Node) (*yaml.Node, int, error) {
	var (
		mode *yaml.Node
		maxN int
	)

	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]

		switch key.Value {
		case "mode":
			if mode != nil {
				return nil, 0, fmt.Errorf("line %d: rules seat names mode twice", key.Line)
			}

			mode = value
		case "max":
			if maxN != 0 {
				return nil, 0, fmt.Errorf("line %d: rules seat names max twice", key.Line)
			}

			v, err := strconv.Atoi(strings.TrimSpace(value.Value))
			if value.Kind != yaml.ScalarNode || err != nil || v < 1 || v > MaxInstance {
				return nil, 0, fmt.Errorf("line %d: rules seat max: %q: a whole number of instances, 1 to %d", value.Line,
					value.Value, MaxInstance)
			}

			maxN = v
		default:
			return nil, 0, fmt.Errorf("line %d: rules seat has no key %q (mode, max)", key.Line, key.Value)
		}
	}

	if mode == nil {
		return nil, 0, fmt.Errorf("line %d: rules seat: {mode: off|shadow|on, max: <n>}: no mode", n.Line)
	}

	return mode, maxN, nil
}

// RulesChange says how putting next in place of was changes the crew's rules: ("" when it does not): which decisions a rule takes in
// the owner's place is his to say, so a change of the crew file that makes one by any other path is refused. A file whose rules:
// cannot be read counts as a change.
func RulesChange(was, next []byte) string {
	a, errA := rulesOf(was)
	b, errB := rulesOf(next)

	switch {
	case errA != nil || errB != nil:
		return "it may change rules: (one of the files does not read)"
	case a.whole() == b.whole():
		return ""
	case a.String() == b.String():
		// Only a value of an off kind changed (its max).
		return "it changes rules: " + a.whole() + " to " + b.whole()
	}

	return "it changes rules: " + a.String() + " to " + b.String()
}

// rulesOf is the rules: a crew file says, read alone (the rest of the file need not load).
func rulesOf(raw []byte) (Rules, error) {
	var top struct {
		Rules Rules `yaml:"rules"`
	}

	if err := yaml.Unmarshal(raw, &top); err != nil {
		return Rules{}, err
	}

	return top.Rules, nil
}

// RulesIn is the rules: a crew file's bytes say, read alone (the rest of the file need not load).
func RulesIn(raw []byte) (Rules, error) { return rulesOf(raw) }

// RulePings names rules.pings where RuleWriter is asked who wrote a kind: the cap on samples reaches the owner as a kind's mode
// acts, and only his hand may raise it.
const RulePings = rulesPings

// ruleValueIn is the whole value a crew file gives kind, read alone (the rest of the file need not load): its mode with every
// bound written beside it (seat's max), or rules.pings for RulePings.
func ruleValueIn(raw []byte, kind string) (string, error) {
	r, err := rulesOf(raw)
	if err != nil {
		return "", err
	}

	return r.value(kind), nil
}

func (r Rules) value(kind string) string {
	if kind == RulePings {
		return "pings " + strconv.Itoa(r.pings)
	}

	return string(r.Mode(kind)) + r.maxWords(kind)
}

// pinned are the versions of stems (every version, oldest first) the history keeps past its count: for each kind the newest gives
// a value, the version that wrote that value, whoever wrote it, and the version before it, so RuleWriter finds who wrote it
// however many versions came since, and never walks over a dropped version to an older writer. A version that does not read ends
// the walk as in RuleWriter, and is kept: it is no proof of a change, and with it gone RuleWriter would walk on to an older writer.
func (h *History) pinned(stems []string) map[string]bool {
	values := make([]*Rules, len(stems))

	for i, stem := range stems {
		if raw, err := os.ReadFile(h.file(stem, ".yaml")); err == nil {
			if r, err := rulesOf(raw); err == nil {
				values[i] = &r
			}
		}
	}

	if len(values) < 2 || values[len(values)-1] == nil {
		return nil
	}

	newest := values[len(values)-1]
	pins := map[string]bool{}

	for _, kind := range append(newest.Kinds(), RulePings) {
		want := newest.value(kind)

		i := len(values) - 1
		for i > 0 && values[i-1] != nil && values[i-1].value(kind) == want {
			i--
		}

		if i > 0 {
			pins[stems[i]], pins[stems[i-1]] = true, true
		}
	}

	return pins
}

// ByHand is who a change of the crew file was made by when a zmina command ran from the owner's own shell (no $ZMINA_ROLE).
const ByHand = "hand"

// ByCarried is who a change of the crew file was made by when the owner's hand put a whole file in place (crew pull --write, a
// restore) that changes rules:: the values it brings were written elsewhere, by whoever wrote them there, so a kind it sets on is
// not his on until he writes it himself (zmina rules set).
const ByCarried = "hand, carried"

// RuleWriter is the version of the crew file that last changed a kind's value (its mode, and a bound beside it: seat's max) to
// what the file says now, as its history has it.
// Found is false when the history names none: the file as it is now is not recorded yet (an edit zmina was not told of), or every
// version it keeps says the same, so the change is older than the history (pruned, or before the first look at the file).
type RuleWriter struct {
	Found  bool
	Unseen bool
	Version
}

// ByOwner reports whether the change was made by a zmina command from the owner's own shell: the one way a kind counts as on. A
// role's command, or an edit zmina only noticed (owner and role cannot be told apart then), is no owner's.
func (w RuleWriter) ByOwner() bool { return w.Found && w.By == ByHand }

// Says is who or what made the change and when, for the line that tells why a kind reads as shadow.
func (w RuleWriter) Says() string {
	switch {
	case w.Unseen:
		return "an edit of the file zmina has not recorded yet"
	case !w.Found:
		return "before the oldest version the crew history keeps"
	}

	who := w.By

	switch who {
	case "":
		who = "nobody zmina can name"
	case ByCarried:
		who = "the owner's hand carrying in a whole file"
	}

	return fmt.Sprintf("by %s (%s) %s", who, w.How, w.At.Local().Format("2006-01-02 15:04"))
}

// RuleWriter is who last changed kind's value to the one raw, the crew file as it is now, says: the newest version whose value for
// kind the version before it does not have. The value is the mode with every bound beside it, so a raised seat max not written
// by the owner's hand reads as no owner's even where the mode stayed; kind RulePings asks of rules.pings. A version whose file
// does not read, reached before any change, is an error: the writer is not known, and only a change between two versions that
// read names one.
func (h *History) RuleWriter(raw []byte, kind string) (RuleWriter, error) {
	want, err := ruleValueIn(raw, kind)
	if err != nil {
		return RuleWriter{}, err
	}

	if !h.Seen(raw) {
		return RuleWriter{Unseen: true}, nil
	}

	versions, err := h.List()
	if err != nil {
		return RuleWriter{}, err
	}

	for i, v := range versions {
		b, err := h.Bytes(v)
		if err != nil {
			return RuleWriter{}, err
		}

		was, err := ruleValueIn(b, kind)
		if err == nil && was == want {
			continue
		}

		if i == 0 {
			return RuleWriter{Unseen: true}, nil
		}

		// A version that does not read is no proof the value changed after it: who wrote it is not known.
		if err != nil {
			return RuleWriter{}, fmt.Errorf("version %s does not read, so who wrote %s is not known: %w", v.Stem, kind, err)
		}

		return RuleWriter{Found: true, Version: versions[i-1]}, nil
	}

	return RuleWriter{}, nil
}

// SetRule writes kind's mode in the crew file's rules: block: off takes the kind out, and a block left with no kind goes; a kind
// written as a block of its own (seat with its max) keeps it and has its mode changed. A rules: written as one word (off) becomes a
// block.
func (e *Edit) SetRule(kind string, mode RuleMode) error {
	if !ValidKind(kind) {
		return fmt.Errorf("rules has no kind %q (%s)", kind, KindsWord())
	}

	if !slices.Contains(ruleModes, mode) {
		return fmt.Errorf("%q is no mode: off, shadow or on", mode)
	}

	top := e.doc.Content[0]

	if k, ok := rule.MeaningOf(kind); ok {
		return e.setMeaning(top, k, mode)
	}

	block := lookup(top, "rules")
	if block == nil || block.Kind != yaml.MappingNode {
		if mode == RuleOff {
			return setPlain(top, "rules", nil)
		}

		block = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
		if err := setPlain(top, "rules", block); err != nil {
			return err
		}
	}

	// A kind written as a block (seat: {mode: shadow, max: 3}) keeps its other keys: only its mode changes, off too.
	if n := lookup(block, kind); n != nil && n.Kind == yaml.MappingNode {
		return setPlain(n, "mode", scalar(string(mode)))
	}

	if mode == RuleOff {
		if err := setPlain(block, kind, nil); err != nil {
			return err
		}

		if len(block.Content) == 0 {
			return setPlain(top, "rules", nil)
		}

		return nil
	}

	return setPlain(block, kind, scalar(string(mode)))
}

// setMeaning writes a kind read by meaning in rules: criteria: {<k>: mode}; off takes it out, a criteria block left empty goes,
// and a rules: left empty goes.
func (e *Edit) setMeaning(top *yaml.Node, k string, mode RuleMode) error {
	block := lookup(top, "rules")
	if block == nil || block.Kind != yaml.MappingNode {
		if mode == RuleOff {
			return nil
		}

		block = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
		if err := setPlain(top, "rules", block); err != nil {
			return err
		}
	}

	inner := lookup(block, rulesCriteria)
	if inner == nil || inner.Kind != yaml.MappingNode {
		if mode == RuleOff {
			return nil
		}

		inner = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
		if err := setPlain(block, rulesCriteria, inner); err != nil {
			return err
		}
	}

	if mode != RuleOff {
		return setPlain(inner, k, scalar(string(mode)))
	}

	if err := setPlain(inner, k, nil); err != nil {
		return err
	}

	if len(inner.Content) > 0 {
		return nil
	}

	if err := setPlain(block, rulesCriteria, nil); err != nil {
		return err
	}

	if len(block.Content) == 0 {
		return setPlain(top, "rules", nil)
	}

	return nil
}

// SetPings writes rules.pings; 0 takes it out (none is 0), and a rules: left empty goes.
func (e *Edit) SetPings(n int) error {
	if n < 0 || n > MaxPings {
		return fmt.Errorf("rules pings: %d: a whole number of pings a day, 0 to %d", n, MaxPings)
	}

	top := e.doc.Content[0]

	block := lookup(top, "rules")
	if block == nil || block.Kind != yaml.MappingNode {
		if n == 0 {
			return nil
		}

		block = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle}
		if err := setPlain(top, "rules", block); err != nil {
			return err
		}
	}

	if n > 0 {
		return setPlain(block, rulesPings, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(n)})
	}

	if err := setPlain(block, rulesPings, nil); err != nil {
		return err
	}

	if len(block.Content) == 0 {
		return setPlain(top, "rules", nil)
	}

	return nil
}

// DoneCheckIn is the done_check a crew file says, in words fit to compare two files by (its fields, written out alike however the
// file wrote them; "" when there is none or it is off), read alone: the rest of the file need not load.
func DoneCheckIn(raw []byte) (string, error) {
	var top struct {
		DoneCheck *donecheck.Spec `yaml:"done_check"`
	}

	if err := yaml.Unmarshal(raw, &top); err != nil {
		return "", err
	}

	return DoneCheckWords(top.DoneCheck)
}

// DoneCheckWords is a done_check in the words DoneCheckIn compares by: "" when there is none or it is off.
func DoneCheckWords(s *donecheck.Spec) (string, error) {
	if s == nil || s.Off() {
		return "", nil
	}

	b, err := yaml.Marshal(s)

	return string(b), err
}
