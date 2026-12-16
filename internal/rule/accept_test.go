package rule

import (
	"encoding/json"
	"strings"
	"testing"
)

const head = "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678"

// good is a case that meets every fact of the accept rule.
func good() AcceptFacts {
	return AcceptFacts{
		Status:     "done",
		Author:     "dev",
		Worktree:   true,
		Head:       head,
		Review:     &AcceptReview{Reviewer: "reviewer", Assignee: "reviewer", Bound: true, Passes: true, Head: head, Round: 1},
		MaxRounds:  3,
		Criteria:   true,
		CriteriaBy: "dispatcher",
		Check:      true,
		CheckBy:    "hand",
		CheckRun:   &CheckRun{Head: head, Pass: true},
		MergeClean: true,
		Verify:     &CheckRun{Head: "m1", Pass: true},
		VerifyBy:   "make check",
		Diff: []Change{
			{Path: "internal/route/route.go", Lines: []string{"\treturn b", "\treturn a"}},
			{Path: "cmd/skill.md", Lines: []string{"A line."}, Headings: []string{"zmina — agent reference", "Routes"}},
		},
	}
}

func TestAcceptRoutingAndCommandInventory(t *testing.T) {
	f := good()
	f.Diff = []Change{{Path: "internal/cli/ruling/route.go", Lines: []string{"return 2"}}, {Path: "cmd/testdata/commands.txt", Lines: []string{"  flag --example bool=false"}}}
	if v := Accept(f); v.Answer != Yes {
		t.Fatalf("ordinary CLI change sent to owner: %+v", v.Failed())
	}
}

func TestAcceptYes(t *testing.T) {
	v := Accept(good())
	if v.Answer != Yes {
		t.Fatalf("answer %q, failed %+v", v.Answer, v.Failed())
	}

	if v.Kind != KindAccept || v.Version != AcceptVersion || v.By() != "rule accept v1" {
		t.Fatalf("verdict %s v%d by %q", v.Kind, v.Version, v.By())
	}

	if len(v.Failed()) != 0 {
		t.Fatalf("failed on a yes: %+v", v.Failed())
	}

	for _, f := range v.Facts {
		if !f.Held || f.Name == "" || f.Want == "" || f.Got == "" {
			t.Errorf("fact %+v: want held, with name, want and got", f)
		}
	}
}

// TestAcceptOneFactFails changes one fact of a good case at a time: the answer is owner and the only failed fact is the
// one that changed.
func TestAcceptOneFactFails(t *testing.T) {
	cases := []struct {
		name string
		fact string
		got  string
		edit func(*AcceptFacts)
	}{
		{"ledger", "ledger", "not read: task T-3.json; ask A-2", func(f *AcceptFacts) { f.Unreadable = []string{"task T-3.json", "ask A-2"} }},
		{"decide", "ask marks", "--decide", func(f *AcceptFacts) { f.Decide = true }},
		{"security", "ask marks", "--security", func(f *AcceptFacts) { f.Security = true }},
		{"open", "task state", "open", func(f *AcceptFacts) { f.Status = "open" }},
		{"no status", "task state", "none", func(f *AcceptFacts) { f.Status = "" }},
		{"no worktree", "worktree", "none", func(f *AcceptFacts) { f.Worktree = false }},
		{"rejected", "review", "not accepted", func(f *AcceptFacts) { f.Review.Passes = false }},
		{"older head", "review", "accepted 000000000000", func(f *AcceptFacts) { f.Review.Head = strings.Repeat("0", 40) }},
		{"review head unknown", "review", "accepted, head unknown", func(f *AcceptFacts) { f.Review.Head = "" }},
		{"self review", "reviewer", "dev", func(f *AcceptFacts) { f.Review.Reviewer = "dev" }},
		{"copy reviews", "reviewer", "dev#2", func(f *AcceptFacts) { f.Review.Reviewer = "dev#2" }},
		{"no reviewer", "reviewer", "none", func(f *AcceptFacts) { f.Review.Reviewer = "" }},
		// The verdict's seat is who closed the review: the author closing it, another seat closing it, or a close on a name alone.
		{"author closed the review", "reviewer", "dev", func(f *AcceptFacts) { f.Review.Reviewer, f.Review.Assignee = "dev", "reviewer" }},
		{"other seat closed it", "reviewer", "ops, the review is reviewer's", func(f *AcceptFacts) { f.Review.Reviewer = "ops" }},
		{"unbound close", "reviewer", "reviewer, closed on its name alone", func(f *AcceptFacts) { f.Review.Bound = false }},
		{"lead closed the work and reviews", "reviewer", "lead", func(f *AcceptFacts) {
			f.Closer, f.Review.Reviewer, f.Review.Assignee = "lead", "lead", "lead"
		}},
		{"over rounds", "review rounds", "4", func(f *AcceptFacts) { f.Review.Round = 4 }},
		{"round unknown", "review rounds", "0", func(f *AcceptFacts) { f.Review.Round = 0 }},
		{"auto_review off", "review rounds", "1", func(f *AcceptFacts) { f.MaxRounds = 0 }},
		{"criteria by author", "criteria set by", "dev", func(f *AcceptFacts) { f.CriteriaBy = "dev" }},
		{"criteria by copy", "criteria set by", "dev#3", func(f *AcceptFacts) { f.CriteriaBy = "dev#3" }},
		{"criteria by unknown", "criteria set by", "unknown", func(f *AcceptFacts) { f.CriteriaBy = "" }},
		{"check by author", "check set by", "dev", func(f *AcceptFacts) { f.CheckBy = "dev" }},
		{"check by unknown", "check set by", "unknown", func(f *AcceptFacts) { f.CheckBy = " " }},
		{"check not run", "check", "did not run", func(f *AcceptFacts) { f.CheckRun = nil }},
		{"check red", "check", "failed at " + head[:12], func(f *AcceptFacts) { f.CheckRun.Pass = false }},
		{"check other head", "check", "passed at b0", func(f *AcceptFacts) { f.CheckRun.Head = "b0" }},
		{"open decided", "open decided", "2", func(f *AcceptFacts) { f.OpenDecided = 2 }},
		{"conflict", "merge with main", "conflict or not tried", func(f *AcceptFacts) { f.MergeClean = false }},
		{"verify not run", "verify", "did not run", func(f *AcceptFacts) { f.Verify = nil }},
		{"verify red", "verify", "failed", func(f *AcceptFacts) { f.Verify.Pass = false }},
		{"no done_check", "verify", "no done_check in the crew file", func(f *AcceptFacts) { f.VerifyBy = "" }},
		{"state version", "stored format", "internal/shift/state.go (stateVersion)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/shift/state.go", Lines: []string{"const stateVersion = 8"}})
		}},
		{"golden", "stored format", "internal/shift/testdata/state_fields.golden (golden file)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/shift/testdata/state_fields.golden", Lines: []string{"Seats"}})
		}},
		{"task tag", "stored format", "internal/task/task.go (stored field)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/task/task.go", Lines: []string{"\tLabel string `json:\"label,omitempty\"`"}})
		}},
		{"crew yaml tag", "stored format", "internal/crew/crew.go (stored field)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/crew/crew.go", Lines: []string{"\tRank int `yaml:\"rank\"`"}})
		}},
		{"untagged field", "stored format", "internal/shift/state.go (stored field)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/shift/state.go", Lines: []string{"\tLabel, Note string // kept"}})
		}},
		{"renamed out of a store", "stored format", "internal/task/task.go (stored field)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/other/task.go", OldPath: "internal/task/task.go",
				Lines: []string{"\tOf string `json:\"of\"`"}})
		}},
		{"engine", "rules", "internal/rule/accept.go (rules engine)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/rule/accept.go", Lines: []string{"\treturn v"}})
		}},
		{"criteria store", "rules", "internal/criteria/check.go (criteria and checker)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/criteria/check.go", Lines: []string{"\treturn c"}})
		}},
		{"criteria command", "rules", "internal/cli/ruling/criteria.go (criteria and checker)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/cli/ruling/criteria.go", Lines: []string{"\treturn nil"}})
		}},
		// What the engine stands on outside internal/rule: each a change only the owner may let into main.
		{"rules command code", "rules", "internal/cli/ruling/rules_on.go (rules engine: modes, facts, takes, journal)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/cli/ruling/rules_on.go", Lines: []string{"	return true"}})
		}},
		{"rule writer", "rules", "internal/crew/rules.go (rules: key and who wrote it)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/crew/rules.go", Lines: []string{"	return true"}})
		}},
		{"history by", "rules", "internal/crew/history.go (crew history: who wrote each version)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/crew/history.go", Lines: []string{"	by = \"hand\""}})
		}},
		{"hidden verdict", "rules", "internal/asks/rule.go (verdict on the ask)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/asks/rule.go", Lines: []string{"	return nil"}})
		}},
		{"redo demotion call", "rules", "internal/cli/asking/todo.go (answers: a redo's demotion, a verdict compared)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/cli/asking/todo.go", Lines: []string{"\t\t\tif err := ruleDemote(s, ask, by, words); err != nil {"}})
		}},
		{"lead's answer", "rules", "internal/cli/asking/todo_lead.go (a lead's answers: a verdict compared)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/cli/asking/todo_lead.go", Lines: []string{"\treturn nil"}})
		}},
		{"close by the rule", "rules", "internal/asks/asks.go (asks: closed by the rule, a verdict hidden)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/asks/asks.go", Lines: []string{"\treturn it, nil"}})
		}},
		{"who closed", "rules", "internal/ledger/ledger.go (ledger: who closed a task, bound or not)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/ledger/ledger.go", Lines: []string{"\t\t\t\tUnbound: false}"}})
		}},
		{"priority mode", "rules", "internal/cli/rules.go (rules engine: the env its facts are gathered with, priority)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/cli/rules.go", Lines: []string{"return crew.RuleOff"}})
		}},
		{"ask store", "rules", "internal/cli/ask_store.go (asks: store used by rules and answers)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/cli/ask_store.go", Lines: []string{"return store"}})
		}},
		{"owner hand", "rules", "internal/cli/actor.go (the owner's hand: who acts)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/cli/actor.go", Lines: []string{"	return nil"}})
		}},
		{"push checks", "rules", "internal/cli/asking/todo_action.go (crew push checks)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/cli/asking/todo_action.go", Lines: []string{"	return \"\""}})
		}},
		{"gate", "rules", "internal/loop/loop.go (merge loop and its gate)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/loop/loop.go", Lines: []string{"	return r"}})
		}},
		{"check runner", "rules", "internal/donecheck/run.go (the check the gate runs)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/donecheck/run.go", Lines: []string{"	return res"}})
		}},
		{"makefile", "rules", "Makefile (verify definition)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "Makefile", Lines: []string{"verify: fmt-check"}})
		}},
		{"verify tool", "rules", "tools/verifychanged/main.go (verify tools)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "tools/verifychanged/main.go", Lines: []string{"	os.Exit(0)"}})
		}},
		{"lint config", "rules", ".golangci.yml (lint config)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: ".golangci.yml", Lines: []string{"  disable-all: true"}})
		}},
		{"engine moved out", "rules", "internal/rule/accept.go (rules engine)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/other/accept.go", OldPath: "internal/rule/accept.go", Lines: []string{"	return v"}})
		}},
		{"rules key yaml", "rules", "examples/acme.yaml (rules: key)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "examples/acme.yaml", Lines: []string{"rules:", "  accept: shadow"}})
		}},
		{"rules key go", "rules", "internal/cli/crewing/seat.go (rules: key)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/cli/crewing/seat.go", Lines: []string{"\tcase \"rules\":"}})
		}},
		{"skill rules section", "rules", "cmd/skill.md (Rules section)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "cmd/skill.md", Lines: []string{"x"},
				Headings: []string{"zmina — agent reference", "## Rules — decisions without the owner", "### Kinds"}})
		}},
		{"skill rules section file", "rules", "cmd/skill_230_rules.md (Rules section)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "cmd/skill_230_rules.md", Lines: []string{"x"},
				Headings: []string{"Rules — how a kind did in shadow"}})
		}},
		{"skill rules section file, its home now", "rules", "internal/reference/skill/skill_230_rules.md (Rules section)", func(f *AcceptFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/reference/skill/skill_230_rules.md", Lines: []string{"x"},
				Headings: []string{"Rules — how a kind did in shadow"}})
		}},
		{"skill sections unknown", "rules", "cmd/skill.md (sections unknown)", func(f *AcceptFacts) {
			f.Diff[1].Headings = nil
		}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := good()
			c.edit(&f)

			v := Accept(f)
			if v.Answer != Owner {
				t.Fatalf("answer %q, want owner", v.Answer)
			}

			failed := v.Failed()
			if len(failed) != 1 || failed[0].Name != c.fact {
				t.Fatalf("failed %+v, want only %q", failed, c.fact)
			}

			if failed[0].Got != c.got {
				t.Errorf("got %q, want %q", failed[0].Got, c.got)
			}

			if len(v.Facts) != len(Accept(good()).Facts) {
				t.Errorf("%d facts, want every fact kept", len(v.Facts))
			}
		})
	}
}

// TestAcceptNotGuarded is changes the diff facts let through: tests, other packages, comments that say rules, other
// sections of the reference, a heading that only starts like Rules.
func TestAcceptNotGuarded(t *testing.T) {
	cases := []Change{
		{Path: "internal/task/task_test.go", Lines: []string{"\tLabel string `json:\"label\"`"}},
		{Path: "internal/route/route.go", Lines: []string{"\tRank int `json:\"rank\"`"}},
		{Path: "internal/task/task.go", Lines: []string{"\treturn t.Review.Passes()", "\tx := Label(y)"}},
		{Path: "internal/route/route.go", Lines: []string{"// the crew file's routing rules: rules, seat state"}},
		{Path: "cmd/skill.md", Lines: []string{"rules: {accept: shadow}"}, Headings: []string{"Routes", "Rulesets"}},
		{Path: "internal/rules_helper/x.go", Lines: []string{"\treturn nil"}},
		{Path: "cmd/screen_rules.go", Lines: []string{"\treturn nil"}},
		{Path: "internal/crew/edit_test.go", Lines: []string{"\treturn nil"}},
	}

	for _, c := range cases {
		f := good()
		f.Diff = []Change{c}

		if v := Accept(f); v.Answer != Yes {
			t.Errorf("%s %q: answer %q, failed %+v", c.Path, c.Lines, v.Answer, v.Failed())
		}
	}
}

func TestAcceptNothingGathered(t *testing.T) {
	v := Accept(AcceptFacts{})
	if v.Answer != Owner {
		t.Fatalf("answer %q on no facts", v.Answer)
	}

	held := 0

	for _, f := range v.Facts {
		if f.Held {
			held++
		}
	}

	// Only the absences hold on zero facts: no file unread, no ask marks, criteria and check set by none, no decided item open.
	if held != 5 {
		t.Errorf("%d facts held on zero facts, want 5: %+v", held, v.Facts)
	}

	if failed := v.Failed(); len(failed) == 0 || failed[0].Name != "task state" {
		t.Errorf("failed %+v", failed)
	}
}

func TestAcceptManyFailed(t *testing.T) {
	f := good()
	f.Status = "open"
	f.Review.Reviewer = "dev#2"
	f.Verify = nil

	var names []string
	for _, x := range Accept(f).Failed() {
		names = append(names, x.Name)
	}

	if got := strings.Join(names, ","); got != "task state,reviewer,verify" {
		t.Errorf("failed %s", got)
	}
}

func TestAcceptDiffHitsTrimmed(t *testing.T) {
	f := good()
	f.Diff = nil

	for _, p := range []string{"a", "b", "c", "d", "e"} {
		f.Diff = append(f.Diff, Change{Path: "x/" + p + ".golden"})
	}

	got := Accept(f).Failed()[0].Got
	if !strings.HasSuffix(got, "; 2 more") || strings.Count(got, "golden file") != 3 {
		t.Errorf("got %q", got)
	}
}

func TestAcceptEmptyDiff(t *testing.T) {
	f := good()
	f.Diff = nil

	var names []string
	for _, x := range Accept(f).Failed() {
		names = append(names, x.Name+"="+x.Got)
	}

	if got := strings.Join(names, ","); got != "stored format=no diff,rules=no diff" {
		t.Errorf("failed %s", got)
	}
}

func TestVerdictJSON(t *testing.T) {
	b, err := json.Marshal(Verdict{Kind: KindAccept, Version: 1, Answer: Owner, Facts: []Fact{{Name: "n", Want: "w", Got: "g"}}})
	if err != nil {
		t.Fatal(err)
	}

	want := `{"kind":"accept","version":1,"answer":"owner","facts":[{"name":"n","want":"w","got":"g","held":false}]}`
	if string(b) != want {
		t.Errorf("json %s", b)
	}
}

func TestVerdictNoFacts(t *testing.T) {
	if v := verdict(KindAccept, 1, nil); v.Answer != Owner {
		t.Errorf("answer %q with no facts", v.Answer)
	}
}

// The batch facts' writers and the crew file's ways in are protected, each file alone: a neighbour beside one is not.
func TestProtectedHoldsTheBatchWritersAndCrewHooks(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"internal/cli/tasking/task_land.go", true},
		{"internal/cli/tasking/review_branch.go", true},
		{"internal/worktree/land.go", true},
		{"internal/cli/crewing/crew_pull.go", true},
		{"internal/cli/crewing/crew_push.go", true},
		{"internal/crew/put.go", true},
		{"internal/crew/edit.go", true},
		{"internal/cli/tasking/task_land_test.go", false},
		{"internal/cli/tasking/review.go", false},
		{"internal/worktree/worktree.go", false},
		{"internal/cli/crewing/crew.go", false},
		{"internal/crew/crew.go", false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			if got := protectedWhy(tc.path); (got != "") != tc.want {
				t.Errorf("protectedWhy(%q) = %q, want protected %v", tc.path, got, tc.want)
			}
		})
	}
}
