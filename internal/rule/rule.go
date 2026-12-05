// Package rule is zmina's decisions by rules: for a typed question a role asks, the facts zmina gathered in, a verdict out.
//
// It is pure. It reads no crew file, no task, no state, no clock and no file system: the caller gathers every fact itself
// (never from the role's words) and hands it over, and the same facts always give the same verdict. A rule can only say
// yes, every fact held and nothing dangerous is in play, or owner, the question goes to the owner with the facts that
// failed. It never says no: a wrong no would cost nothing anyone sees, a wrong yes is the risk, so anything a rule cannot
// tell for certain is a fact that failed.
//
// Every fact is evaluated and kept, held or not, with what the rule wanted and what it got, in a fixed order: the verdict
// stored on an ask shows the whole case, not only the first fact that failed.
package rule

import (
	"strconv"
	"strings"
)

// Answer is what a rule says: Yes or Owner. There is no no.
type Answer string

const (
	// Yes is every fact held and nothing dangerous: the rule may take the ask.
	Yes Answer = "yes"
	// Owner is at least one fact failed, or the rule could not tell: the owner decides, as without a rule.
	Owner Answer = "owner"
)

// The kinds of typed question a rule decides.
const (
	// KindAccept is reviewed work into local main.
	KindAccept = "accept"
	// KindCrewSync is a crew push to a node.
	KindCrewSync = "crew-sync"
	// KindSeat is one more instance of a role.
	KindSeat = "seat"
	// KindPriority is which crew's held seat start goes first.
	KindPriority = "priority"
)

// Kinds is every kind, in the order they are said: the one list the crew file's rules: key and the rules read.
var Kinds = []string{KindAccept, KindCrewSync, KindSeat, KindPriority}

// Fact is one condition a rule checked: its name, what the rule wanted, what it got, and whether it held.
type Fact struct {
	Name string `json:"name"`
	Want string `json:"want"`
	Got  string `json:"got"`
	Held bool   `json:"held"`
}

// Verdict is a rule's answer on one question: the kind and the rule's version (an ask's verdict names the rule that gave
// it, `rule accept v1`), the answer, and every fact it checked.
type Verdict struct {
	Kind    string `json:"kind"`
	Version int    `json:"version"`
	Answer  Answer `json:"answer"`
	Facts   []Fact `json:"facts"`
}

// Failed is the facts that did not hold, in the verdict's order; empty on a yes.
func (v Verdict) Failed() []Fact {
	var out []Fact

	for _, f := range v.Facts {
		if !f.Held {
			out = append(out, f)
		}
	}

	return out
}

// By is the rule that gave the verdict as an ask's closed_by names it: "rule accept v1".
func (v Verdict) By() string {
	return "rule " + v.Kind + " v" + strconv.Itoa(v.Version)
}

// verdict is Yes only when there is at least one fact and every fact held.
func verdict(kind string, version int, facts []Fact) Verdict {
	a := Yes
	if len(facts) == 0 {
		a = Owner
	}

	for _, f := range facts {
		if !f.Held {
			a = Owner

			break
		}
	}

	return Verdict{Kind: kind, Version: version, Answer: a, Facts: facts}
}

// seat is a role name without its copy number: dev#2 is a copy of dev, and both are the same seat when one judges the
// other's work.
func seat(name string) string {
	b, _, _ := strings.Cut(strings.TrimSpace(name), "#")

	return b
}
