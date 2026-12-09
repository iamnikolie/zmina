package rule

import (
	"strings"
	"testing"
)

// sha is a fake forty-character commit made of one name, so the twelve the facts show still read as that name.
func sha(name string) string {
	return name + strings.Repeat("0", 40-len(name))
}

// goodBatch is three tasks landed into next, one after another (each landing a merge that reaches the slice and every landing
// before it), the branch reviewed once at its head by a seat that built none of them, and a green gate on base and head.
func goodBatch() BatchFacts {
	var (
		base    = sha("base")
		commits = []string{sha("c1"), sha("l1"), sha("c2"), sha("l2"), sha("c3"), sha("l3")}
		head    = sha("l3")
	)

	member := func(task, seat, landed, prev string, reaches int) BatchMember {
		return BatchMember{
			Task: task, Status: "done", Seat: seat, Closer: "lead", Into: "next", Commit: landed, Prev: prev,
			Reaches: commits[:reaches], Criteria: true, CriteriaBy: "dispatcher",
		}
	}

	return BatchFacts{
		Branch:  "next",
		Head:    head,
		Base:    base,
		Commits: commits,
		Landed: []BatchMember{
			member("T-1", "dev", sha("l1"), base, 2),
			member("T-2", "dev#2", sha("l2"), sha("l1"), 4),
			member("T-3", "ops", sha("l3"), sha("l2"), 6),
		},
		Review:      &BatchReview{Reviewer: "reviewer", Assignee: "reviewer", Bound: true, Passes: true, Head: head},
		Reviews:     []string{head},
		MaxRounds:   2,
		HeadReviews: []BatchReview{{Task: "T-4", Reviewer: "reviewer", Assignee: "reviewer", Bound: true, Passes: true, Head: head}},
		Gate:        &BatchGate{Base: base, Head: head, Clean: true, By: "make check", Verify: &CheckRun{Head: "m1", Pass: true}},
		Diff: []Change{
			{Path: "internal/route/route.go", Lines: []string{"\treturn b", "\treturn a"}},
			{Path: "cmd/skill.md", Lines: []string{"A line."}, Headings: []string{"zmina — agent reference", "Routes"}},
		},
		Filed: record(),
		Now:   record(),
		Repo:  "/src/api",
	}
}

// record is a stored batch: two members, one review, one landing under way, the repository.
func record() *BatchRecord {
	return &BatchRecord{
		Repo: "/src/api",
		Members: []BatchMember{
			{Task: "T-1", Status: "done", Seat: "dev", Closer: "lead", Commit: sha("l1"), Criteria: true, CriteriaBy: "dispatcher",
				CriteriaSum: "c1", CheckSum: "none"},
			{Task: "T-2", Status: "done", Seat: "ops", Commit: sha("l2"), CriteriaSum: "none", CheckSum: "none",
				OpenDecided: []string{"reviewer"}},
		},
		Reviews:  []BatchReview{{Task: "T-4", Reviewer: "reviewer", Assignee: "reviewer", Bound: true, Passes: true, Head: sha("l2"), Round: 1}},
		Landings: []BatchMember{{Task: "T-5", Commit: sha("old")}},
	}
}

// The ledger read again at the pass must give what the item stored: each change names the first field that moved; nothing stored,
// or nothing read again, never holds.
func TestSinceFilingFact(t *testing.T) {
	cases := []struct {
		name string
		edit func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord)
		got  string
	}{
		{"unchanged", nil, "unchanged"},
		{"nothing stored", func(_, now *BatchRecord) (*BatchRecord, *BatchRecord) { return nil, now }, "nothing stored at filing"},
		{"not read again", func(filed, _ *BatchRecord) (*BatchRecord, *BatchRecord) { return filed, nil }, "not read again"},
		{"seat", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			now.Members[0].Seat = "designer"
			return filed, now
		}, "T-1 seat dev now designer"},
		{"closer", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			now.Members[1].Closer = "dev"
			return filed, now
		}, "T-2 closer none now dev"},
		{"reopened", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			now.Members[1].Status = "open"
			return filed, now
		}, "T-2 status done now open"},
		{"criteria set anew", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			now.Members[0].CriteriaBy = "dev"
			return filed, now
		}, "T-1 criteria by dispatcher now dev"},
		{"check set", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			now.Members[1].Check, now.Members[1].CheckBy = true, "ops"
			return filed, now
		}, "T-2 check false now true"},
		// A value replaced by the same setter moves only its digest: the member and the field are named, the digests are not.
		{"criteria replaced", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			now.Members[0].CriteriaSum = "c2"
			return filed, now
		}, "T-1 criteria changed"},
		{"check replaced", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			filed.Members[1].Check, filed.Members[1].CheckBy, filed.Members[1].CheckSum = true, "ops", "k1"
			now.Members[1].Check, now.Members[1].CheckBy, now.Members[1].CheckSum = true, "ops", "k2"
			return filed, now
		}, "T-2 check changed"},
		// Who set the check as it stands is kept apart from the setter of the check that ran at the close.
		{"check setter now", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			now.Members[1].CheckSetBy = "dev"
			return filed, now
		}, "T-2 check set by none now dev"},
		// An item filed before the values were kept stored presence only: it never holds, whatever the ledger reads now.
		{"presence only", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			filed.Members[1].CriteriaSum, filed.Members[1].CheckSum = "", ""
			return filed, now
		}, "T-2 criteria/check not stored at filing"},
		{"decided closed", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			now.Members[1].OpenDecided = nil
			return filed, now
		}, "T-2 open decided reviewer now none"},
		{"member gone", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			now.Members = now.Members[1:]
			return filed, now
		}, "member T-1 gone"},
		{"member added", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			now.Members = append(now.Members, BatchMember{Task: "T-6", Status: "done", Seat: "dev"})
			return filed, now
		}, "member T-6 added"},
		{"review verdict", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			now.Reviews[0].Passes = false
			return filed, now
		}, "T-4 passes true now false"},
		{"review added", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			now.Reviews = append(now.Reviews, BatchReview{Task: "T-7", Head: sha("l2"), Round: 2})
			return filed, now
		}, "review T-7 added"},
		{"landing recorded", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			now.Landings = nil
			return filed, now
		}, "landing T-5 gone"},
		// The ledger reads the old name as its role now: a rename alone moves nothing (see TestSinceFilingRename).
		// Members are matched by task, not by place: the same members read in another order are unchanged.
		{"order", func(filed, now *BatchRecord) (*BatchRecord, *BatchRecord) {
			now.Members[0], now.Members[1] = now.Members[1], now.Members[0]
			return filed, now
		}, "unchanged"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			filed, now := record(), record()
			if tc.edit != nil {
				filed, now = tc.edit(filed, now)
			}

			f := sinceFilingFact(filed, now, nil)
			if f.Name != "since filing" || f.Want != "members, seats, reviews as filed" || f.Got != tc.got || f.Held != (tc.got == "unchanged") {
				t.Fatalf("fact %+v, want got %q", f, tc.got)
			}

			b := goodBatch()
			b.Filed, b.Now = filed, now

			if v := AcceptBatch(b); (v.Answer == Yes) != f.Held {
				t.Fatalf("answer %q with since filing held %v", v.Answer, f.Held)
			}
		})
	}
}

// A seat renamed after filing (was:) reads in the ledger as its role now: compared under the rename, nothing moved; a seat that
// really moved still does, and a copy keeps its number.
func TestSinceFilingRename(t *testing.T) {
	was := map[string]string{"dev": "builder", "reviewer": "qa"}
	filed, now := record(), record()
	now.Members[0].Seat, now.Reviews[0].Reviewer, now.Reviews[0].Assignee = "builder", "qa", "qa"

	if f := sinceFilingFact(filed, now, was); !f.Held {
		t.Fatalf("rename alone: %+v", f)
	}

	if f := sinceFilingFact(filed, now, nil); f.Held || f.Got != "T-1 seat dev now builder" {
		t.Fatalf("without the rename: %+v", f)
	}

	filed.Members[1].Seat, now.Members[1].Seat = "dev#2", "builder#3"
	if f := sinceFilingFact(filed, now, was); f.Held || f.Got != "T-2 seat builder#2 now builder#3" {
		t.Fatalf("a copy that moved: %+v", f)
	}
}

// Names as they stand now under the crew's old names (was:): a reviewer or a criteria setter that is the author side either way,
// as stored or as its role now, holds the batch; a rename that keeps them apart does not.
func TestAcceptBatchOldNames(t *testing.T) {
	cases := []struct {
		name string
		was  map[string]string
		edit func(*BatchFacts)
		fact string
		got  string
	}{
		{"a builder's seat is the reviewer's role now", map[string]string{"ops": "reviewer"}, nil, "reviewer", "reviewer"},
		{"the reviewer's seat is a builder's role now", map[string]string{"reviewer": "dev"}, nil, "reviewer", "reviewer, now dev"},
		{"a copy of an old name", map[string]string{"reviewer": "ops"}, func(f *BatchFacts) {
			f.Review.Reviewer, f.Review.Assignee = "reviewer#2", "reviewer#2"
		}, "reviewer", "reviewer#2, now ops"},
		{"criteria by an old name of a builder", map[string]string{"qa": "dev"}, func(f *BatchFacts) { f.Landed[1].CriteriaBy = "qa" },
			"criteria set by", "T-2 qa"},
		{"open decided by an old name of the closer", map[string]string{"pm": "lead"}, func(f *BatchFacts) {
			f.Landed[0].OpenDecided = []string{"pm"}
		}, "open decided", "1: T-1 pm"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := goodBatch()
			f.Was = tc.was

			if tc.edit != nil {
				tc.edit(&f)
			}

			v := AcceptBatch(f)
			if failed := v.Failed(); v.Answer != Owner || len(failed) != 1 || failed[0].Name != tc.fact || failed[0].Got != tc.got {
				t.Fatalf("answer %q, failed %+v, want only %q got %q", v.Answer, failed, tc.fact, tc.got)
			}
		})
	}

	f := goodBatch()
	f.Was = map[string]string{"designer": "reviewer", "old": "dev"}

	if v := AcceptBatch(f); v.Answer != Yes {
		t.Fatalf("a rename that keeps them apart: answer %q, failed %+v", v.Answer, v.Failed())
	}
}

func TestAcceptBatchYes(t *testing.T) {
	v := AcceptBatch(goodBatch())
	if v.Answer != Yes {
		t.Fatalf("answer %q, failed %+v", v.Answer, v.Failed())
	}

	if v.By() != "rule accept v1" {
		t.Fatalf("by %q", v.By())
	}

	for _, f := range v.Facts {
		if !f.Held || f.Name == "" || f.Want == "" || f.Got == "" {
			t.Errorf("fact %+v: want held, with name, want and got", f)
		}
	}

	if got := factGot(v, "members"); got != "T-1, T-2, T-3" {
		t.Errorf("members got %q", got)
	}

	if got := factGot(v, "author side"); got != "dev, lead, ops" {
		t.Errorf("author side got %q: copies count as their role, the closer is on it", got)
	}
}

// TestAcceptBatchOneFactFails changes one fact of a good batch at a time: the answer is owner and the only failed fact is the
// one that changed.
func TestAcceptBatchOneFactFails(t *testing.T) {
	cases := []struct {
		name string
		fact string
		got  string
		edit func(*BatchFacts)
	}{
		{"decide", "ask marks", "--decide", func(f *BatchFacts) { f.Decide = true }},
		// A commit put on top of the last landing by hand: reviewed and gated at that head, but no member's landing reaches it.
		{"stray commit", "covered", "not reached: s1" + strings.Repeat("0", 10), func(f *BatchFacts) {
			s := sha("s1")
			f.Commits = append(f.Commits, s)
			f.Head, f.Review.Head, f.Reviews, f.Gate.Head = s, s, []string{s}, s
		}},
		// A commit put on the branch by hand between two landings: the later landing merged it in and reaches it, but was made on
		// it, and it is no member's landing.
		{"stray commit between landings", "covered", "not on a member's landing: T-3 made on s10000000000", func(f *BatchFacts) {
			s := sha("s1")
			f.Commits = append(f.Commits[:4:4], s, sha("c3"), sha("l3"))
			f.Landed[2].Prev, f.Landed[2].Reaches = s, f.Commits
		}},
		// A member stored before the commit its landing was made on was kept: the chain cannot be read.
		{"landing made on a commit not kept", "covered", "not on a member's landing: T-2 made on a commit not kept", func(f *BatchFacts) {
			f.Landed[1].Prev = ""
		}},
		// A ledger file that did not load fails on its own, whatever the facts read from the rest say.
		{"ledger not read whole", "ledger", "not read: task T-2.json", func(f *BatchFacts) { f.Unreadable = []string{"task T-2.json"} }},
		// The repository stored at filing is the only one read: gone, or no longer holding a commit, it is named; none read is unset.
		{"repo gone", "repo", "/src/api: does not open", func(f *BatchFacts) { f.Repo, f.RepoUnread = "", "does not open" }},
		{"commit not in repo", "repo", "/src/api: no commit l300000", func(f *BatchFacts) { f.Repo, f.RepoUnread = "", "no commit l300000" }},
		{"repo not read", "repo", "not read", func(f *BatchFacts) { f.Repo = "" }},
		{"another repo read", "repo", "not read", func(f *BatchFacts) { f.Repo = "/src/web" }},
		// A member whose task names another repository than the stored one: its landing there is not this batch's to judge.
		{"member of another repo", "repo", "T-2 of /src/web", func(f *BatchFacts) { f.Landed[1].Repo = "/src/web" }},
		// A landing whose move happened and whose record failed, under a later member: its author is on no member.
		{"landing not recorded", "landings", "not recorded: T-5 l20000000000", func(f *BatchFacts) {
			f.Landing = []BatchMember{{Task: "T-5", Into: "next", Commit: sha("l2"), Resolved: true}}
		}},
		// A landing whose commit the caller could not read is not proved outside base..head, wherever it would point.
		{"landing commit not read", "landings", "not recorded: T-5 commit old000000000 not read", func(f *BatchFacts) {
			f.Landing = []BatchMember{{Task: "T-5", Into: "next", Commit: sha("old")}}
		}},
		{"member not done", "task state", "T-2 open", func(f *BatchFacts) { f.Landed[1].Status = "open" }},
		{"member without seat", "author side", "T-1 has no seat", func(f *BatchFacts) { f.Landed[0].Seat = "" }},
		{"reviewer built a slice", "reviewer", "reviewer", func(f *BatchFacts) { f.Landed[2].Seat = "reviewer#2" }},
		{"lead reviews", "reviewer", "lead", func(f *BatchFacts) { f.Review.Reviewer, f.Review.Assignee = "lead", "lead" }},
		{"unbound close", "reviewer", "reviewer, closed on its name alone", func(f *BatchFacts) { f.Review.Bound = false }},
		{"review rejected", "review", "not accepted", func(f *BatchFacts) { f.Review.Passes = false }},
		// next moved after the review was filed: the review is of an older head.
		{"review of an older head", "review", "accepted l20000000000", func(f *BatchFacts) { f.Review.Head = sha("l2") }},
		// Two seats review one head: a reject filed first is not outvoted by the accept filed after it, nor is an open review.
		{"reject at head, later accept of the same head", "review", "not accepted at the head by T-5 reviewer#2", func(f *BatchFacts) {
			f.HeadReviews = append([]BatchReview{{Task: "T-5", Assignee: "reviewer#2", Passes: false, Head: f.Head}}, f.HeadReviews...)
			f.Reviews = []string{f.Head, f.Head}
		}},
		{"three rounds", "review rounds", "3", func(f *BatchFacts) {
			f.Reviews = []string{sha("l1"), sha("l2"), f.Head}
		}},
		{"auto_review off", "review rounds", "1", func(f *BatchFacts) { f.MaxRounds = 0 }},
		{"criteria by a builder", "criteria set by", "T-2 dev#3", func(f *BatchFacts) { f.Landed[1].CriteriaBy = "dev#3" }},
		{"criteria by nobody known", "criteria set by", "T-1 unknown", func(f *BatchFacts) { f.Landed[0].CriteriaBy = "" }},
		{"check by the closer", "check set by", "T-3 lead", func(f *BatchFacts) {
			f.Landed[2].Check, f.Landed[2].CheckBy = true, "lead"
		}},
		{"open decided by a builder", "open decided", "1: T-1 ops", func(f *BatchFacts) {
			f.Landed[0].OpenDecided = []string{"ops", "dispatcher"}
		}},
		{"gate not run", "merge with main", "not tried", nil},
		{"gate on another head", "merge with main", "l20000000000 onto base00000000", func(f *BatchFacts) { f.Gate.Head = sha("l2") }},
		{"gate conflict", "merge with main", "conflict", func(f *BatchFacts) { f.Gate.Clean = false }},
		{"verify red", "verify", "failed", func(f *BatchFacts) { f.Gate.Verify.Pass = false }},
		{"no done_check", "verify", "no done_check in the crew file", func(f *BatchFacts) { f.Gate.By = "" }},
		{"member touches the rules", "rules", "internal/rule/accept.go (rules engine)", func(f *BatchFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/rule/accept.go", Lines: []string{"\treturn Yes"}})
		}},
		{"member touches a stored format", "stored format", "internal/task/task.go (stored field)", func(f *BatchFacts) {
			f.Diff = append(f.Diff, Change{Path: "internal/task/task.go", Lines: []string{"\tLabel string `json:\"label\"`"}})
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := goodBatch()
			if tc.edit != nil {
				tc.edit(&f)
			} else {
				f.Gate = nil
			}

			v := AcceptBatch(f)
			if v.Answer != Owner {
				t.Fatalf("answer %q, want owner", v.Answer)
			}

			failed := v.Failed()
			if tc.name == "gate not run" {
				// No gate run fails both of its facts.
				if len(failed) != 2 || failed[0].Name != "merge with main" || failed[1].Name != "verify" || failed[1].Got != "did not run" {
					t.Fatalf("failed %+v", failed)
				}

				return
			}

			if len(failed) != 1 || failed[0].Name != tc.fact || failed[0].Got != tc.got {
				t.Fatalf("failed %+v, want only %q got %q", failed, tc.fact, tc.got)
			}
		})
	}
}

// A task landed into another branch, or into next before base (already in main), is no member of this batch: its seat is not on
// the author side and it counts for nothing; nor does a landing under way into either.
func TestAcceptBatchMembersAreLandingsWithinTheRange(t *testing.T) {
	f := goodBatch()
	f.Landed = append(f.Landed,
		BatchMember{Task: "T-4", Status: "open", Seat: "reviewer", Into: "other", Commit: sha("l2")},
		BatchMember{Task: "T-5", Status: "open", Seat: "reviewer", Into: "next", Commit: sha("old")},
	)
	f.Landing = []BatchMember{{Task: "T-6", Into: "other", Commit: sha("l2")}, {Task: "T-7", Into: "next", Commit: sha("old"), Resolved: true}}

	if v := AcceptBatch(f); v.Answer != Yes {
		t.Fatalf("answer %q, failed %+v", v.Answer, v.Failed())
	}
}

// Nothing landed: no members, nothing reached, and the rule says owner on every fact that stands on members.
func TestAcceptBatchNoMembers(t *testing.T) {
	f := goodBatch()
	f.Landed = nil

	v := AcceptBatch(f)
	if v.Answer != Owner {
		t.Fatalf("answer %q, want owner", v.Answer)
	}

	for _, name := range []string{"members", "covered", "task state", "author side", "criteria set by", "check set by"} {
		if held(v, name) {
			t.Errorf("fact %q held with no members", name)
		}
	}
}

// The branch, head or base not known: the ask cannot be judged.
func TestAcceptBatchUnknownBranch(t *testing.T) {
	for _, edit := range []func(*BatchFacts){
		func(f *BatchFacts) { f.Branch = "" },
		func(f *BatchFacts) { f.Base = "" },
	} {
		f := goodBatch()
		edit(&f)

		if v := AcceptBatch(f); v.Answer != Owner || held(v, "branch") {
			t.Errorf("answer %q, branch held %v", v.Answer, held(v, "branch"))
		}
	}
}

func factGot(v Verdict, name string) string {
	for _, f := range v.Facts {
		if f.Name == name {
			return f.Got
		}
	}

	return ""
}

func held(v Verdict, name string) bool {
	for _, f := range v.Facts {
		if f.Name == name {
			return f.Held
		}
	}

	return false
}
