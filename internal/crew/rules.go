package crew

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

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
}

// SeatMax is rules.seat.max: the most instances the seat rule may bring a role to; 0 when the file sets none.
func (r Rules) SeatMax() int { return r.seatMax }

// Mode is the mode the file gives kind: off when it names none.
func (r Rules) Mode(kind string) RuleMode {
	if m, ok := r.modes[kind]; ok {
		return m
	}

	return RuleOff
}

// Set is each kind the file does not leave off, as "kind mode", in RuleKinds' order, seat with its max ("seat shadow max 3"):
// empty when every kind is off.
func (r Rules) Set() []string {
	var out []string

	for _, k := range RuleKinds {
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

	for _, k := range RuleKinds {
		out = append(out, k+" "+string(r.Mode(k))+r.maxWords(k))
	}

	return strings.Join(out, ", ")
}

func (r Rules) maxWords(kind string) string {
	if kind == rule.KindSeat && r.seatMax > 0 {
		return " max " + strconv.Itoa(r.seatMax)
	}

	return ""
}

// UnmarshalYAML reads off, or a block of kind: mode; seat may be a block of its own, {mode: shadow, max: 3} (rules.seat.max: 1
// to MaxInstance). A kind, a mode or a key it does not know is an error, and so is a kind written twice: a mistyped one would be
// a rule that decides other than the owner wrote.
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

	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]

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

// ruleModeIn is the mode a crew file gives kind, read alone (the rest of the file need not load).
func ruleModeIn(raw []byte, kind string) (RuleMode, error) {
	var top struct {
		Rules Rules `yaml:"rules"`
	}

	if err := yaml.Unmarshal(raw, &top); err != nil {
		return RuleOff, err
	}

	return top.Rules.Mode(kind), nil
}

// ByHand is who a change of the crew file was made by when a zmina command ran from the owner's own shell (no $ZMINA_ROLE).
const ByHand = "hand"

// RuleWriter is the version of the crew file that last changed a kind's mode to what the file says now, as its history has it.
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
	if who == "" {
		who = "nobody zmina can name"
	}

	return fmt.Sprintf("by %s (%s) %s", who, w.How, w.At.Local().Format("2006-01-02 15:04"))
}

// RuleWriter is who last changed kind's mode to the one raw, the crew file as it is now, says: the newest version whose mode for
// kind the version before it does not have. A version whose file does not read counts as another mode.
func (h *History) RuleWriter(raw []byte, kind string) (RuleWriter, error) {
	want, err := ruleModeIn(raw, kind)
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

		if m, err := ruleModeIn(b, kind); err == nil && m == want {
			continue
		}

		if i == 0 {
			return RuleWriter{Unseen: true}, nil
		}

		return RuleWriter{Found: true, Version: versions[i-1]}, nil
	}

	return RuleWriter{}, nil
}

// SetRule writes kind's mode in the crew file's rules: block: off takes the kind out, and a block left with no kind goes; a kind
// written as a block of its own (seat with its max) keeps it and has its mode changed. A rules: written as one word (off) becomes a
// block.
func (e *Edit) SetRule(kind string, mode RuleMode) error {
	if !slices.Contains(RuleKinds, kind) {
		return fmt.Errorf("rules has no kind %q (%s)", kind, strings.Join(RuleKinds, ", "))
	}

	if !slices.Contains(ruleModes, mode) {
		return fmt.Errorf("%q is no mode: off, shadow or on", mode)
	}

	top := e.doc.Content[0]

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
