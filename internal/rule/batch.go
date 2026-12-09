package rule

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// BatchFacts is what the accept rule's batch form is given: an integration branch of landed tasks into local main, as one
// question about the branch rather than about a task. The caller gathers each fact from the ask (branch, head and base, read
// when it was made), the ledger (the tasks landed into the branch, their states, criteria, checks and decided items, the
// branch's reviews), git (the commits between base and head, what each member's landing reaches) and one gate run on base
// and head; a fact it could not gather stays at its zero value, which never holds.
type BatchFacts struct {
	// Decide and Security are the role's own marks on the ask: such an ask is always the owner's.
	Decide   bool
	Security bool

	// Branch is the integration branch, Head its commit and Base the commit it goes onto, all as the ask stored them.
	Branch string
	Head   string
	Base   string
	// Commits is every commit in base..head.
	Commits []string

	// Landed is every task landed into a branch the caller found; the rule takes as members those landed into Branch at a
	// commit in Commits, and ignores the rest.
	Landed []BatchMember
	// Landing is every task's landing under way: written before its branch moved and not recorded since. One into Branch at a
	// commit in Commits may have put work there whose author no member names: it holds the batch until it is recorded.
	Landing []BatchMember

	// Review is the last review of the whole branch; nil when it has none. Reviews is the head of every review of the
	// branch: those in base..head are its rounds. MaxRounds is the crew file's auto_review rounds; 0 bounds nothing, and
	// so does not pass.
	Review    *BatchReview
	Reviews   []string
	MaxRounds int
	// HeadReviews is every review of the branch of exactly Head, Review among them: with two seats reviewing one head, the one
	// filed last does not outvote a reject (or an open review) of the other.
	HeadReviews []BatchReview

	// Gate is the one run of the merge of head onto base and the crew's done_check on it; nil when it did not run. It stands
	// for both the check at the head and the verify: a batch has no check per slice.
	Gate *BatchGate

	// Diff is every file the merge of head onto base changes.
	Diff []Change

	// Unreadable names each task or ask file of the ledger that did not load: a member, its author or a review may be one of
	// them, so the rest of the facts cannot be trusted and this one never holds.
	Unreadable []string

	// Filed is what the item stored of the ledger when it was filed, nil when it stored nothing (an item older than that, or a
	// ledger that did not read whole then): the caller takes Landed, Landing and the reviews from it. Now is the same read again
	// from the ledger at the pass, nil when it could not be. Any difference between the two holds the batch.
	Filed, Now *BatchRecord
	// Repo is the repository every git fact was read in: the one Filed names, once it opened and held head and base. RepoUnread is
	// why it was not read (it does not open, a commit is not in it): a replace ref, another repository holding the same commits or
	// a search for one never stands in for it.
	Repo, RepoUnread string
	// Was is the crew's old names now, old name to role (was:): every name on the author side and the reviewer's count as stored
	// and as the role they stand for now, and a match either way holds the batch.
	Was map[string]string
}

// BatchRecord is the ledger of a batch as its item keeps it: the repository, the members, the branch's reviews within base..head
// in round order (the newest of a round last) and the landings into the branch still under way.
type BatchRecord struct {
	Repo     string
	Members  []BatchMember
	Reviews  []BatchReview
	Landings []BatchMember
}

// BatchMember is one task landed into an integration branch.
type BatchMember struct {
	// Task is its id, Status its state ("done" is the only one that passes).
	Task   string
	Status string
	// Seat is the seat the task is given to, Closer the seat that closed it when that is another one ("" for the owner or
	// zmina): both are the batch's author side.
	Seat   string
	Closer string
	// Into is the branch the task landed into, Commit the commit it set that branch to and Prev the commit the branch had before
	// ("" in an item filed before it was kept): a landing is made on base or on another member's landing, never on a commit that
	// came into the branch some other way.
	Into   string
	Commit string
	Prev   string
	// Reaches is every commit of base..head its landing commit reaches (itself and its ancestors there).
	Reaches []string
	// Criteria and Check are whether the task has criteria and a check of its own, CriteriaBy and CheckBy who set them.
	Criteria   bool
	CriteriaBy string
	Check      bool
	CheckBy    string
	// CriteriaSum and CheckSum are digests of the criteria's text and the check's spec ("" in an item filed before they were kept),
	// CheckSetBy who set the check as it stands now (CheckBy is the setter of the check that ran at the close, when one did).
	CriteriaSum string
	CheckSum    string
	CheckSetBy  string
	// OpenDecided is the seat of every decided item on the task still open in the owner's list (typed accept items left out).
	OpenDecided []string
	// Repo is the repository the task names when it is not the batch's ("" for the batch's own, or none named): its landing is
	// not this batch's to judge.
	Repo string
	// Resolved is, for a landing under way, that the caller found its commit a full id of a commit in the repository: only such
	// a commit can be proved outside base..head, and one that is not holds the batch.
	Resolved bool
}

// BatchReview is the facts of a review of the branch: its task, who closed it and whether bound to its hand-out (as
// AcceptReview), whether it passes, and the branch head it was of.
type BatchReview struct {
	Task     string
	Reviewer string
	Assignee string
	Bound    bool
	Passes   bool
	Head     string
	Round    int
}

// BatchGate is one gate run: the base and head it merged, whether that merge was clean, whether it brought nothing (Empty: the
// head is in the base already), the crew's done_check command line ("" when the crew has none) and its run on the merge, nil
// when it did not run.
type BatchGate struct {
	Base   string
	Head   string
	Clean  bool
	Empty  bool
	By     string
	Verify *CheckRun
}

// AcceptBatch decides whether an integration branch may go into local main without the owner. Yes only when every fact
// holds: the ask is not marked --decide or --security; branch, head and base are known; at least one task landed into the
// branch within base..head; every commit there is reached by a member's landing; every member is done and has a seat; the
// branch's last review passed exactly the head, by its own seat, bound, none of the author side (every member's seat and
// closer, copies counting as their role); its rounds are within auto_review; no member's criteria or check were set by the
// author side; the author side has no decided item open on a member; the gate merged that head onto that base cleanly and
// the crew's done_check passed on it; and the diff touches no stored format and nothing of the rules.
func AcceptBatch(f BatchFacts) Verdict {
	in := make(map[string]bool, len(f.Commits))
	for _, c := range f.Commits {
		in[c] = true
	}

	var members []BatchMember

	for _, m := range f.Landed {
		if f.Branch != "" && m.Into == f.Branch && in[m.Commit] {
			members = append(members, m)
		}
	}

	side := authorSide(members, f.Was)

	facts := []Fact{
		{
			Name: "ask marks", Want: "neither --decide nor --security", Got: askMarks(f.Decide, f.Security),
			Held: !f.Decide && !f.Security,
		},
		{
			Name: "branch", Want: "branch, head and base known", Got: branchGot(f.Branch, f.Head, f.Base),
			Held: f.Branch != "" && f.Head != "" && f.Base != "",
		},
		ledgerFact(f.Unreadable),
	}

	// A repository that was not read leaves nothing read again to compare: the repo fact alone says it.
	if f.RepoUnread == "" {
		facts = append(facts, sinceFilingFact(f.Filed, f.Now, f.Was))
	}

	facts = append(facts,
		repoFact(f.Filed, f.Repo, f.RepoUnread, members),
		landingFact(f.Branch, f.Landing, in),
		membersFact(f.Branch, members),
		coveredFact(f.Commits, members),
		batchStateFact(members),
		Fact{Name: "author side", Want: "a seat for every member", Got: authorGot(side, members), Held: sideKnown(members)},
	)

	facts = append(facts, batchReviewFacts(f, in, side)...)
	facts = append(facts,
		batchSetBy("criteria", members, side, f.Was, func(m BatchMember) (bool, string) { return m.Criteria, m.CriteriaBy }),
		batchSetBy("check", members, side, f.Was, func(m BatchMember) (bool, string) { return m.Check, m.CheckBy }),
		batchDecidedFact(members, side, f.Was),
	)
	facts = append(facts, gateFacts(f.Gate, f.Base, f.Head)...)
	facts = append(facts, diffFacts(f.Diff)...)

	return verdict(KindAccept, AcceptVersion, facts)
}

// authorSide is every member's seat and closer as roles (a copy counts as its role), as stored and as the role each stands for now
// under was, sorted, each once.
func authorSide(members []BatchMember, was map[string]string) []string {
	var side []string

	for _, m := range members {
		for _, s := range []string{seat(m.Seat), seat(m.Closer), renamed(was, m.Seat), renamed(was, m.Closer)} {
			if s != "" && !slices.Contains(side, s) {
				side = append(side, s)
			}
		}
	}

	slices.Sort(side)

	return side
}

// renamed is the role name stands for now under was (old name to role): an old name's role, any other name's own seat.
func renamed(was map[string]string, name string) string { return seat(nameNow(was, name)) }

// nameNow is name as it stands now under was: an old name is its role, an instance of one (old#2) the role's instance.
func nameNow(was map[string]string, name string) string {
	b, n, copied := strings.Cut(strings.TrimSpace(name), "#")
	if r, ok := was[b]; ok && copied {
		return r + "#" + n
	} else if ok {
		return r
	}

	return name
}

// onSide reports whether name, as stored or as the role it stands for now, is on the author side.
func onSide(side []string, was map[string]string, name string) bool {
	return slices.Contains(side, seat(name)) || slices.Contains(side, renamed(was, name))
}

// sinceFilingFact is the fact that the ledger reads at the pass as the item stored it when it was filed: a member reopened, given
// to another seat and closed again, a criteria or check set anew, a review or landing come or gone, all move what the rule judges.
// Names are compared as they stand now under was: a rename alone moves nothing (the author side and the reviewer are judged under
// it). An item that stored nothing, one filed before the criteria's text and the check's spec were kept, or a ledger not read
// again, never holds.
func sinceFilingFact(filed, now *BatchRecord, was map[string]string) Fact {
	f := Fact{Name: "since filing", Want: "members, seats, reviews as filed"}
	unstored := -1
	if filed != nil {
		unstored = slices.IndexFunc(filed.Members, func(m BatchMember) bool { return m.CriteriaSum == "" || m.CheckSum == "" })
	}

	switch {
	case filed == nil:
		f.Got = "nothing stored at filing"
	case now == nil:
		f.Got = "not read again"
	case unstored >= 0:
		f.Got = orNone(filed.Members[unstored].Task) + " criteria/check not stored at filing"
	default:
		members := func(m BatchMember) []recField { return memberFields(m, was) }
		reviews := func(r BatchReview) []recField { return reviewFields(r, was) }
		f.Got = cmp.Or(listMoved("member", filed.Members, now.Members, members), listMoved("review", filed.Reviews, now.Reviews, reviews),
			listMoved("landing", filed.Landings, now.Landings, landingFields))
		if f.Got == "" {
			f.Got, f.Held = "unchanged", true
		}
	}

	return f
}

// repoFact is the fact that the git facts were read in the repository the item stored at filing, that it held head and base, and
// that no member's task names another one.
func repoFact(filed *BatchRecord, repo, unread string, members []BatchMember) Fact {
	f := Fact{Name: "repo", Want: "the repository stored at filing, holding head and base, every member's"}

	var elsewhere []string

	for _, m := range members {
		if m.Repo != "" {
			elsewhere = append(elsewhere, orNone(m.Task)+" of "+m.Repo)
		}
	}

	switch {
	case filed == nil || filed.Repo == "":
		f.Got = "none stored"
	case unread != "":
		f.Got = filed.Repo + ": " + unread
	case repo != filed.Repo:
		f.Got = "not read"
	case len(elsewhere) > 0:
		f.Got = hits(elsewhere)
	default:
		f.Got, f.Held = repo, true
	}

	return f
}

// recField is one named value of a stored record, as text; a digest is said changed, not shown.
type recField struct {
	name, value string
	digest      bool
}

// listMoved is the first field of filed that reads otherwise in now, matched by the first field (the task): "T-1 seat designer
// now dev", one gone or one added; "" when the two lists read alike.
func listMoved[T any](what string, filed, now []T, fields func(T) []recField) string {
	key := func(x T) string { return fields(x)[0].value }

	for _, a := range filed {
		i := slices.IndexFunc(now, func(b T) bool { return key(b) == key(a) })
		if i < 0 {
			return what + " " + orNone(key(a)) + " gone"
		}

		for j, fb := range fields(now[i]) {
			fa := fields(a)[j]
			if fa.value == fb.value {
				continue
			}

			if fa.digest {
				return orNone(key(a)) + " " + fa.name + " changed"
			}

			return orNone(key(a)) + " " + fa.name + " " + orNone(fa.value) + " now " + orNone(fb.value)
		}
	}

	for _, b := range now {
		if !slices.ContainsFunc(filed, func(a T) bool { return key(a) == key(b) }) {
			return what + " " + orNone(key(b)) + " added"
		}
	}

	return ""
}

func memberFields(m BatchMember, was map[string]string) []recField {
	decided := make([]string, 0, len(m.OpenDecided))
	for _, by := range m.OpenDecided {
		decided = append(decided, nameNow(was, by))
	}

	return []recField{{"task", m.Task, false}, {"status", m.Status, false}, {"seat", nameNow(was, m.Seat), false},
		{"closer", nameNow(was, m.Closer), false}, {"commit", short(m.Commit), false}, {"prev", short(m.Prev), false},
		{"criteria", fmt.Sprint(m.Criteria), false},
		{"criteria by", nameNow(was, m.CriteriaBy), false}, {"criteria", m.CriteriaSum, true}, {"check", fmt.Sprint(m.Check), false},
		{"check by", nameNow(was, m.CheckBy), false}, {"check", m.CheckSum, true}, {"check set by", nameNow(was, m.CheckSetBy), false},
		{"open decided", strings.Join(decided, ", "), false}, {"repo", m.Repo, false}}
}

func reviewFields(r BatchReview, was map[string]string) []recField {
	return []recField{{"task", r.Task, false}, {"head", short(r.Head), false}, {"round", fmt.Sprint(r.Round), false},
		{"seat", nameNow(was, r.Assignee), false}, {"closer", nameNow(was, r.Reviewer), false}, {"bound", fmt.Sprint(r.Bound), false},
		{"passes", fmt.Sprint(r.Passes), false}}
}

func landingFields(m BatchMember) []recField {
	return []recField{{"task", m.Task, false}, {"commit", short(m.Commit), false}}
}

func sideKnown(members []BatchMember) bool {
	if len(members) == 0 {
		return false
	}

	for _, m := range members {
		if seat(m.Seat) == "" {
			return false
		}
	}

	return true
}

func authorGot(side []string, members []BatchMember) string {
	var none []string

	for _, m := range members {
		if seat(m.Seat) == "" {
			none = append(none, orNone(m.Task)+" has no seat")
		}
	}

	if len(none) > 0 {
		return hits(none)
	}

	return orNone(strings.Join(side, ", "))
}

// landingFact is the fact that no landing into the branch at a commit within base..head is left unrecorded: its move may have
// happened, and its task is then a member the ledger does not name. A landing whose commit was not read is not proved outside.
func landingFact(branch string, landing []BatchMember, in map[string]bool) Fact {
	var open []string

	for _, m := range landing {
		switch {
		case branch == "" || m.Into != branch:
		case !m.Resolved:
			open = append(open, orNone(m.Task)+" commit "+orNone(short(m.Commit))+" not read")
		case in[m.Commit]:
			open = append(open, orNone(m.Task)+" "+short(m.Commit))
		}
	}

	f := Fact{Name: "landings", Want: "every landing into the branch recorded or read outside base..head", Got: "all recorded", Held: len(open) == 0}
	if !f.Held {
		f.Got = "not recorded: " + hits(open)
	}

	return f
}

func membersFact(branch string, members []BatchMember) Fact {
	f := Fact{Name: "members", Want: "at least one task landed into " + orNone(branch) + " within base..head", Got: "none"}

	if len(members) > 0 {
		ids := make([]string, 0, len(members))
		for _, m := range members {
			ids = append(ids, orNone(m.Task))
		}

		f.Got, f.Held = strings.Join(ids, ", "), true
	}

	return f
}

// coveredFact is the fact that every commit in base..head is reached by a member's landing, and that each landing was made on
// base or on another member's landing (its Prev outside base..head, or a member's commit): a commit no landing reaches came into
// the branch some other way (a stray commit), and so did the commit a landing was made on when it is neither, though the
// landing reaches it. The rule cannot say whose either is.
func coveredFact(commits []string, members []BatchMember) Fact {
	f := Fact{Name: "covered", Want: "every commit in base..head reached by a member's landing, each landing made on base or on a member's"}

	in := make(map[string]bool, len(commits))
	for _, c := range commits {
		in[c] = true
	}

	landed := map[string]bool{}
	reached := map[string]bool{}

	for _, m := range members {
		landed[m.Commit] = true

		for _, c := range m.Reaches {
			reached[c] = true
		}
	}

	var stray, made []string

	for _, m := range members {
		switch {
		case m.Prev == "":
			made = append(made, orNone(m.Task)+" made on a commit not kept")
		case in[m.Prev] && !landed[m.Prev]:
			made = append(made, orNone(m.Task)+" made on "+short(m.Prev))
		}
	}

	for _, c := range commits {
		if !reached[c] {
			stray = append(stray, short(c))
		}
	}

	switch {
	case len(commits) == 0:
		f.Got = "no commits"
	case len(made) > 0:
		f.Got = "not on a member's landing: " + hits(made)
	case len(stray) > 0:
		f.Got = "not reached: " + hits(stray)
	default:
		f.Got, f.Held = fmt.Sprintf("all %d", len(commits)), true
	}

	return f
}

func batchStateFact(members []BatchMember) Fact {
	f := Fact{Name: "task state", Want: "every member done", Got: "no members"}

	if len(members) == 0 {
		return f
	}

	var open []string

	for _, m := range members {
		if m.Status != "done" {
			open = append(open, orNone(m.Task)+" "+orNone(m.Status))
		}
	}

	if len(open) > 0 {
		f.Got = hits(open)

		return f
	}

	f.Got, f.Held = fmt.Sprintf("all %d done", len(members)), true

	return f
}

// batchReviewFacts is the branch review's three facts: it passed exactly the head, its verdict came from its own seat, bound,
// none of the author side, and the branch's reviews within base..head are within auto_review's rounds.
func batchReviewFacts(f BatchFacts, in map[string]bool, side []string) []Fact {
	rounds := 0

	for _, h := range f.Reviews {
		if in[h] {
			rounds++
		}
	}

	roundsFact := Fact{
		Name: "review rounds", Want: roundsWant(f.MaxRounds), Got: fmt.Sprint(rounds),
		Held: f.MaxRounds > 0 && rounds >= 1 && rounds <= f.MaxRounds,
	}

	r := f.Review
	if r == nil {
		return []Fact{
			{Name: "review", Want: "a review of " + orNone(f.Branch) + " accepted the head", Got: "none"},
			{Name: "reviewer", Want: "not the author side", Got: "none"},
			roundsFact,
		}
	}

	accepted := Fact{Name: "review", Want: "a review of " + orNone(f.Branch) + " accepted the head " + orNone(short(f.Head)) +
		", none of it not accepted"}

	switch {
	case !r.Passes:
		accepted.Got = "not accepted"
	case r.Head == "":
		accepted.Got = "accepted, head unknown"
	default:
		accepted.Got = "accepted " + short(r.Head)
		accepted.Held = f.Head != "" && r.Head == f.Head
	}

	if accepted.Held {
		var not []string

		for _, x := range f.HeadReviews {
			if !x.Passes {
				not = append(not, orNone(x.Task)+" "+orNone(x.Assignee))
			}
		}

		if len(not) > 0 {
			accepted.Got, accepted.Held = "not accepted at the head by "+hits(not), false
		}
	}

	reviewer := reviewerFact(&AcceptReview{Reviewer: r.Reviewer, Assignee: r.Assignee, Bound: r.Bound}, strings.Join(side, ", "))
	if now := renamed(f.Was, r.Reviewer); reviewer.Held && onSide(side, f.Was, r.Reviewer) {
		reviewer.Got, reviewer.Held = r.Reviewer+", now "+now, false
	}

	return []Fact{accepted, reviewer, roundsFact}
}

// batchSetBy is the fact that no member's criteria (or check) was set by the author side. A member with none set holds; one
// set by nobody known does not.
func batchSetBy(what string, members []BatchMember, side []string, was map[string]string,
	get func(BatchMember) (bool, string),
) Fact {
	f := Fact{Name: what + " set by", Want: "not the author side"}

	if len(members) == 0 {
		f.Got = "no members"

		return f
	}

	var bad []string

	for _, m := range members {
		set, by := get(m)

		switch {
		case !set:
		case strings.TrimSpace(by) == "":
			bad = append(bad, orNone(m.Task)+" unknown")
		case onSide(side, was, by):
			bad = append(bad, orNone(m.Task)+" "+by)
		}
	}

	if len(bad) > 0 {
		f.Got = hits(bad)

		return f
	}

	f.Got, f.Held = "none by the author side", true

	return f
}

func batchDecidedFact(members []BatchMember, side []string, was map[string]string) Fact {
	f := Fact{Name: "open decided", Want: "none of the author side's on a member"}

	var open []string

	for _, m := range members {
		for _, by := range m.OpenDecided {
			if onSide(side, was, by) {
				open = append(open, orNone(m.Task)+" "+by)
			}
		}
	}

	f.Got, f.Held = fmt.Sprint(len(open)), len(open) == 0
	if len(open) > 0 {
		f.Got += ": " + hits(open)
	}

	return f
}

// gateFacts is the gate run's two facts: it merged exactly this head onto this base, cleanly, and the crew's done_check passed
// on that merge.
func gateFacts(g *BatchGate, base, head string) []Fact {
	merge := Fact{Name: "merge with main", Want: "clean, " + orNone(short(head)) + " onto " + orNone(short(base))}

	if g == nil {
		merge.Got = "not tried"
		v := verifyFact(nil, "")
		v.Got = "did not run"

		return []Fact{merge, v}
	}

	switch {
	case g.Head != head || g.Base != base:
		merge.Got = orNone(short(g.Head)) + " onto " + orNone(short(g.Base))
	case !g.Clean:
		merge.Got = "conflict"
	case g.Empty:
		merge.Got = nothingToMerge
	default:
		merge.Got, merge.Held = "clean", head != "" && base != ""
	}

	return []Fact{merge, verifyFact(g.Verify, g.By)}
}

func branchGot(branch, head, base string) string {
	return orNone(branch) + " at " + orNone(short(head)) + " onto " + orNone(short(base))
}
