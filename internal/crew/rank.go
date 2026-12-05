package crew

import (
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Rank is the crew file's rank:, the owner's order of his crews for the one thing they may want at once: the next seat start while
// memory is short. The lower starts first: rank: 1 before rank: 2. Zero: the file writes none. The owner's key, written by his hand in
// each crew file; the priority rule (rules: priority) orders the start after a memory shortage by it.
type Rank int

// UnmarshalYAML reads a whole number from 1. Anything else fails the load: a rank misread would put a crew where the owner did not.
func (r *Rank) UnmarshalYAML(n *yaml.Node) error {
	v, err := strconv.Atoi(strings.TrimSpace(n.Value))
	if n.Kind != yaml.ScalarNode || err != nil || v < 1 {
		return fmt.Errorf("line %d: rank: %q: want a whole number from 1 (the lower starts first while memory is short)", n.Line, n.Value)
	}

	*r = Rank(v)

	return nil
}

// String is the number, "none" when the file writes no rank.
func (r Rank) String() string {
	if r == 0 {
		return "none"
	}

	return strconv.Itoa(int(r))
}

// ownerCrewKeys are keys of the crew that only the owner writes, by his hand in the file: a seat edit naming one is refused, whoever
// runs it, so no command of a role's reaches them.
var ownerCrewKeys = []struct{ key, says string }{
	{"rank", "which crew starts a seat first while memory is short"},
	{"rules", "which decisions a rule takes in the owner's place"},
}

// refuseOwnerKeys turns away a seat edit that names a key of the crew only the owner writes.
func refuseOwnerKeys(set map[string]string) error {
	for _, k := range ownerCrewKeys {
		if _, ok := set[k.key]; ok {
			return fmt.Errorf("%s: is a key of the crew, not of a role, and the owner's alone (%s): he writes it by hand in the "+
				"crew file; zmina seat set does not change it", k.key, k.says)
		}
	}

	return nil
}

// RankChange says how putting next in place of was changes the crew's rank: ("" when it does not): the order of the owner's crews is
// his to say, so a change of the crew file that makes one by any other path is refused. A file whose rank: cannot be read counts as a
// change.
func RankChange(was, next []byte) string {
	a, errA := rankOf(was)
	b, errB := rankOf(next)

	switch {
	case errA != nil || errB != nil:
		return "it may change rank: (one of the files does not read)"
	case a == b:
		return ""
	}

	return "it changes rank: " + a.String() + " to " + b.String()
}

// rankOf is the rank: a crew file says, read alone (the rest of the file need not load).
func rankOf(raw []byte) (Rank, error) {
	var top struct {
		Rank Rank `yaml:"rank"`
	}

	if err := yaml.Unmarshal(raw, &top); err != nil {
		return 0, err
	}

	return top.Rank, nil
}
