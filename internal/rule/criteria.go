package rule

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// A kind read by meaning (a knowledge card, a proposal) is judged by what its draft says, against the criteria the owner wrote
// for it: zmina's checker holds the draft to them (internal/criteria), and this rule reads that check as facts. Its kinds are
// named after the criteria's kind: criteria:<kind>.

// MeaningPrefix starts the name of every kind read by meaning.
const MeaningPrefix = "criteria:"

// meaningName is a criteria kind's name, as internal/criteria writes it: a short lowercase word, dashes inside.
var meaningName = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// Meaning is the rule kind of the criteria kind k: criteria:k.
func Meaning(k string) string { return MeaningPrefix + k }

// MeaningOf is the criteria kind a rule kind is read by, when it is one (criteria:card is card).
func MeaningOf(kind string) (string, bool) {
	k, ok := strings.CutPrefix(kind, MeaningPrefix)
	if !ok || len(k) > 40 || !meaningName.MatchString(k) {
		return "", false
	}

	return k, true
}

// IsKind reports whether kind is one a rule decides: one of Kinds, or a kind read by meaning.
func IsKind(kind string) bool {
	for _, k := range Kinds {
		if k == kind {
			return true
		}
	}

	_, ok := MeaningOf(kind)

	return ok
}

// CriteriaCheck is the check zmina's checker ran on the draft, as zmina kept it and read its files again: its number, the
// criteria version and the sum of the text the checker read, the sum that version's file has now, the draft's sum the checker
// read, the outcome and the numbers of the criteria not met, the checker's family and the author's.
type CriteriaCheck struct {
	N            int
	Version      int
	Sum          string
	VersionSum   string // the version file's sum now; "" when it does not read
	DraftSum     string
	Outcome      string // pass, fail or error (internal/criteria's)
	Problem      string
	Items        int
	Failed       []int
	Family       string
	AuthorFamily string
	Author       string
	// Bounds is what held the checker to a spend cap and to the criteria and the draft alone; "" when nothing did.
	Bounds string
}

// CriteriaFacts are what zmina read for a draft of a kind read by meaning: the ask's marks, the kind's latest criteria version,
// the draft's text as it was asked about and as it is now, the check zmina ran, and how many earlier checks of that very text did
// not pass.
type CriteriaFacts struct {
	Decide, Security bool
	// Latest is the kind's newest criteria version (0: none written).
	Latest int
	// NotOwners says why the latest version is not one the owner's zmina criteria set wrote, "" when it is.
	NotOwners string
	// Asked is the draft's sum when the ask was made, Now its sum as read now ("" when the draft does not read).
	Asked, Now string
	// Check is the check zmina ran for the ask (nil: none ran: no criteria, no item, no draft, or the check was not kept).
	Check *CriteriaCheck
	// NoCheck is why no check ran, when none did.
	NoCheck string
	// EarlierMisses are earlier checks of the same kind on the same draft text, under the same version, that failed: a pass
	// after them may be the checker's noise.
	EarlierMisses int
}

// CriteriaVersion is the meaning rule's version, as the verdict and closed_by name it.
const CriteriaVersion = 1

// Criteria is the meaning rule for kind (criteria:<k>): yes only when the ask is not marked decide or security, the kind has
// criteria and the latest version is one the owner's zmina criteria set wrote, zmina's checker of the other model family than
// the author's, held to a spend cap and to the two texts, held the draft to the latest version and found every criterion met, the version's file is still the text it read, the draft is still the text the ask named and the checker read,
// and no earlier check of that text failed.
func Criteria(kind string, f CriteriaFacts) Verdict {
	facts := []Fact{
		{Name: "ask marks", Want: "neither --decide nor --security", Got: askMarks(f.Decide, f.Security), Held: !f.Decide && !f.Security},
		criteriaFact(f),
		ownersFact(f),
	}

	c := f.Check
	if c == nil {
		got := "none ran"
		if f.NoCheck != "" {
			got = "none ran: " + f.NoCheck
		}

		facts = append(facts, Fact{Name: "check", Want: "a check zmina ran on the draft", Got: got})

		return verdict(kind, CriteriaVersion, facts)
	}

	facts = append(facts,
		Fact{Name: "check", Want: "a check zmina ran on the draft", Got: fmt.Sprintf("check %d: %s", c.N, c.Outcome),
			Held: c.Outcome == "pass" || c.Outcome == "fail"},
		Fact{Name: "checker", Want: "of another model family than the author's", Got: fmt.Sprintf("%s for %s (%s)", dash(c.Family),
			dash(c.Author), dash(c.AuthorFamily)), Held: c.Family != "" && c.AuthorFamily != "" && c.Family != c.AuthorFamily},
		Fact{Name: "checker bounds", Want: "held to a spend cap and to the criteria and the draft alone", Got: dash(c.Bounds),
			Held: c.Bounds != ""},
		Fact{Name: "version", Want: "the latest, v" + strconv.Itoa(f.Latest), Got: "v" + strconv.Itoa(c.Version),
			Held: f.Latest > 0 && c.Version == f.Latest},
		Fact{Name: "criteria sum", Want: "the text the checker read, " + short(c.Sum), Got: dash(short(c.VersionSum)),
			Held: c.Sum != "" && c.VersionSum == c.Sum},
		draftFact(f),
		metFact(c),
		Fact{Name: "first try", Want: "no earlier check of this text that failed", Got: strconv.Itoa(f.EarlierMisses) + " failed",
			Held: f.EarlierMisses == 0},
	)

	return verdict(kind, CriteriaVersion, facts)
}

// ownersFact holds when the latest version is one the owner's zmina criteria set wrote: its record there, with the file's sum.
func ownersFact(f CriteriaFacts) Fact {
	want := "written by the owner's zmina criteria set"

	switch {
	case f.Latest == 0:
		return Fact{Name: "criteria by", Want: want, Got: "none written"}
	case f.NotOwners != "":
		return Fact{Name: "criteria by", Want: want, Got: f.NotOwners}
	}

	return Fact{Name: "criteria by", Want: want, Got: "v" + strconv.Itoa(f.Latest) + " by zmina criteria set", Held: true}
}

func criteriaFact(f CriteriaFacts) Fact {
	got := "none written"
	if f.Latest > 0 {
		got = "v" + strconv.Itoa(f.Latest)
	}

	return Fact{Name: "criteria", Want: "the owner's criteria for the kind", Got: got, Held: f.Latest > 0}
}

// draftFact holds when the draft is the text the ask named, the checker read, and the file holds now.
func draftFact(f CriteriaFacts) Fact {
	want := "the text asked about, " + short(f.Asked)

	switch c := f.Check; {
	case f.Asked == "":
		return Fact{Name: "draft", Want: "the text asked about", Got: "no sum kept on the ask"}
	case f.Now == "":
		return Fact{Name: "draft", Want: want, Got: "does not read"}
	case c.DraftSum != f.Asked:
		return Fact{Name: "draft", Want: want, Got: "checked " + short(c.DraftSum)}
	case f.Now != f.Asked:
		return Fact{Name: "draft", Want: want, Got: "now " + short(f.Now)}
	}

	return Fact{Name: "draft", Want: want, Got: short(f.Now), Held: true}
}

func metFact(c *CriteriaCheck) Fact {
	want := "every criterion met"

	switch {
	case c.Outcome == "error":
		return Fact{Name: "met", Want: want, Got: "no answer: " + dash(c.Problem)}
	case c.Items == 0:
		return Fact{Name: "met", Want: want, Got: "no criterion answered"}
	case len(c.Failed) > 0 || c.Outcome != "pass":
		nums := make([]string, 0, len(c.Failed))
		for _, n := range c.Failed {
			nums = append(nums, strconv.Itoa(n))
		}

		return Fact{Name: "met", Want: want, Got: fmt.Sprintf("%d of %d met; not %s", c.Items-len(c.Failed), c.Items,
			dash(strings.Join(nums, ", ")))}
	}

	return Fact{Name: "met", Want: want, Got: fmt.Sprintf("%d of %d met", c.Items, c.Items), Held: true}
}

func dash(s string) string {
	if s == "" {
		return "-"
	}

	return s
}
