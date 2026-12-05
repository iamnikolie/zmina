package rule

import (
	"strings"
	"testing"
)

const (
	critSum  = "c0ffee0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	draftSum = "d00d000123456789abcdef0123456789abcdef0123456789abcdef0123456789"
)

// goodCriteria is a draft that meets every fact of the meaning rule.
func goodCriteria() CriteriaFacts {
	return CriteriaFacts{
		Latest: 2,
		Asked:  draftSum,
		Now:    draftSum,
		Check: &CriteriaCheck{N: 4, Version: 2, Sum: critSum, VersionSum: critSum, DraftSum: draftSum, Outcome: "pass", Items: 3,
			Family: "claude", AuthorFamily: "codex", Author: "alex", Bounds: "claude -p: spend capped at $0.50"},
	}
}

func TestCriteriaYes(t *testing.T) {
	v := Criteria(Meaning("card"), goodCriteria())
	if v.Answer != Yes {
		t.Fatalf("answer %q, failed %+v", v.Answer, v.Failed())
	}

	if v.By() != "rule criteria:card v1" {
		t.Fatalf("by %q", v.By())
	}

	if len(v.Facts) != 11 {
		t.Fatalf("facts %d, want every fact kept: %+v", len(v.Facts), v.Facts)
	}
}

func TestCriteriaOwner(t *testing.T) {
	cases := []struct {
		name, fact, got string
		edit            func(*CriteriaFacts)
	}{
		{"decide", "ask marks", "--decide", func(f *CriteriaFacts) { f.Decide = true }},
		{"security", "ask marks", "--security", func(f *CriteriaFacts) { f.Security = true }},
		{"no criteria", "criteria", "none written", func(f *CriteriaFacts) { f.Latest = 0 }},
		{"no check", "check", "none ran: the draft is empty", func(f *CriteriaFacts) { f.Check, f.NoCheck = nil, "the draft is empty" }},
		{"error", "check", "check 4: error", func(f *CriteriaFacts) { f.Check.Outcome, f.Check.Problem = "error", "deadline" }},
		{"error met", "met", "no answer: deadline", func(f *CriteriaFacts) { f.Check.Outcome, f.Check.Problem = "error", "deadline" }},
		{"same family", "checker", "codex for alex (codex)", func(f *CriteriaFacts) { f.Check.Family = "codex" }},
		{"unbounded checker", "checker bounds", "-", func(f *CriteriaFacts) { f.Check.Bounds = "" }},
		{"criteria not the owner's", "criteria by", "v2 was not written by zmina criteria set",
			func(f *CriteriaFacts) { f.NotOwners = "v2 was not written by zmina criteria set (no record of it)" }},
		{"older version", "version", "v1", func(f *CriteriaFacts) { f.Check.Version = 1 }},
		{"rewritten", "criteria sum", "0badbadbadba", func(f *CriteriaFacts) { f.Check.VersionSum = "0badbadbadbad" }},
		{"version gone", "criteria sum", "-", func(f *CriteriaFacts) { f.Check.VersionSum = "" }},
		{"draft changed", "draft", "now 0badbadbadba", func(f *CriteriaFacts) { f.Now = "0badbadbadbadbad" }},
		{"draft gone", "draft", "does not read", func(f *CriteriaFacts) { f.Now = "" }},
		{"checked other text", "draft", "checked 0badbadbadba", func(f *CriteriaFacts) { f.Check.DraftSum = "0badbadbadbadbad" }},
		{"no sum asked", "draft", "no sum kept on the ask", func(f *CriteriaFacts) { f.Asked = "" }},
		{"not met", "met", "1 of 3 met; not 1, 3", func(f *CriteriaFacts) { f.Check.Outcome, f.Check.Failed = "fail", []int{1, 3} }},
		{"no items", "met", "no criterion answered", func(f *CriteriaFacts) { f.Check.Items = 0 }},
		{"fished", "first try", "2 failed", func(f *CriteriaFacts) { f.EarlierMisses = 2 }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := goodCriteria()
			c := *f.Check
			f.Check = &c
			tc.edit(&f)

			v := Criteria(Meaning("card"), f)
			if v.Answer != Owner {
				t.Fatalf("answer %q, want owner", v.Answer)
			}

			for _, fact := range v.Failed() {
				if fact.Name == tc.fact {
					if !strings.Contains(fact.Got, tc.got) {
						t.Fatalf("%s got %q, want it to say %q", tc.fact, fact.Got, tc.got)
					}

					return
				}
			}

			t.Fatalf("no failed fact %q in %+v", tc.fact, v.Failed())
		})
	}
}

func TestMeaningKinds(t *testing.T) {
	if k, ok := MeaningOf("criteria:knowledge-card"); !ok || k != "knowledge-card" {
		t.Fatalf("MeaningOf = %q, %v", k, ok)
	}

	for _, bad := range []string{"card", "criteria:", "criteria:Card", "criteria:a b", "criteria:-x", "accept"} {
		if _, ok := MeaningOf(bad); ok {
			t.Fatalf("%q read as a meaning kind", bad)
		}
	}

	if !IsKind("accept") || !IsKind("criteria:card") || IsKind("card") || IsKind("criteria:") {
		t.Fatal("IsKind")
	}
}
