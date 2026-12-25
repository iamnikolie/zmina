// Package asks is what the roles ask the owner: a decision it keeps asking, with its recommendation and a
// reason, a check only the owner can do, or a decision a role took itself for him to review. An ask addressed to a role
// (To: a worker's question goes to its lead) waits on that role instead, until it answers it or lifts it to the owner.
// One JSON file per ask under asks/ next to the crew file, written alone like tasks and the parked list. An answered ask
// stays on disk with its state and the answer's words.
package asks

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// Kind is what the owner is asked for.
type Kind string

const (
	// Decision is a question with a recommendation: yes takes it.
	Decision Kind = "decision"
	// Check is something only the owner can do: done says it is done.
	Check Kind = "check"
	// Decided is a decision a role took on its own recommendation and carried on: it waits on nobody, and the owner
	// reads it afterwards (done says it is fine, an answer says what to redo).
	Decided Kind = "decided"
)

// ParseKind reads a kind; empty is a decision when there is a recommendation, else a check. Decided is only ever
// named, never read from a recommendation.
func ParseKind(s, rec string) (Kind, error) {
	switch Kind(s) {
	case Decision, Check, Decided:
		return Kind(s), nil
	case "":
		if rec != "" {
			return Decision, nil
		}

		return Check, nil
	}

	return "", fmt.Errorf("kind %q: decision, check or decided", s)
}

// Class is how a question reaches the owner. Decide (what cannot be taken back, security, money, keys and access, what
// leaves the crew) goes to him at once with its answers to tap, is told again, and never lapses. Look is the rest: it
// waits for his daily digest and, unanswered, lapses (crew ask_shelf). zmina todo add writes one of the two on every ask
// it makes. An ask with none (written by a zmina from before the classes, or made by zmina itself: a reminder, a limits
// hold, the lessons MR) never lapses: an old one may be a question that must not be answered by default, so it waits
// until it is classed (todo edit --decide or --decide=false) or answered.
type Class string

const (
	// Decide is a question only the owner may settle, now.
	Decide Class = "decide"
	// Look is a question for his digest.
	Look Class = "look"
)

// State is where an ask is.
type State string

const (
	// Open asks wait on whom they are addressed to: the owner, or the role named in To.
	Open State = "open"
	// Done: the owner did the check.
	Done State = "done"
	// Yes: the owner took the recommendation.
	Yes State = "yes"
	// Answered: the owner answered in their own words (Ask.Answer).
	Answered State = "answered"
	// Parked: put on the parked list for later.
	Parked State = "parked"
	// Ignored: the owner set it aside for good, no parked entry.
	Ignored State = "ignored"
)

// Ask is one thing waiting on the owner, or on the role it is addressed to (To).
type Ask struct {
	ID   string `json:"id"`
	Kind Kind   `json:"kind"`
	Text string `json:"text"`
	// Title is the ask in a few plain words; the page shows it, the text on expand.
	Title string `json:"title,omitempty"`
	// Project is the project it is for (default: its task's).
	Project string `json:"project,omitempty"`
	// About is the topic the ask settles, a few words (todo add --about): a later question with the same topic, on any node
	// of the organization, is refused with this one's answer (package word). Absent on an ask given none, and on an older one.
	About string `json:"about,omitempty"`
	// Rec is the recommended answer, Reason why in one line (a decided ask's reason for what it did).
	Rec    string `json:"rec,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Instead is what a decided ask's role did not do.
	Instead string `json:"instead,omitempty"`
	// Options are the answers the asker offers, each a few words (--option, repeated): a phone shows them as buttons.
	// An older ask has none, and reads as before.
	Options []string `json:"options,omitempty"`
	// Role is who asks, Task the task it is about, Blocks the role it holds up until answered.
	Role   string `json:"role,omitempty"`
	Task   string `json:"task,omitempty"`
	Blocks string `json:"blocks,omitempty"`
	// Work is the work (W-<n>) the ask is about: while it is open the work waits on the owner. Empty on an ask of no work,
	// and on every ask written before it was kept.
	Work string `json:"work,omitempty"`
	// To is whom the ask is addressed to: a role of the crew (a worker's question goes to its lead, who answers it or lifts
	// it to the owner). Empty is the owner, as on every ask written before it was kept, which reads and behaves as before.
	To string `json:"to,omitempty"`
	// Security marks a question about security (a secret in the open, a leak, access): it heads the owner's list after
	// what holds a role up.
	Security bool `json:"security,omitempty"`
	// Class is decide or look (see Class); empty is unclassed, which never lapses. A question about security decides
	// whatever it says. Looked is when it was made a look by an edit: its shelf counts from then, not from Created.
	Class  Class     `json:"class,omitempty"`
	Looked time.Time `json:"looked,omitzero"`
	// Until is when the asker wants it answered by (todo add --until), an absolute time; absent on an older ask and on
	// one given no time, which read as before.
	Until time.Time `json:"until,omitzero"`
	// Passed is when a beat found the ask open past its Until and acted on it, once: a decision with a recommendation was
	// closed with it (yes, recorded as a decided item for the owner to redo), one without stays open and its asker and the
	// dispatcher were told. Absent on every other ask, and on an older one, which read as before.
	Passed time.Time `json:"passed,omitzero"`
	// State is open until answered; an unknown state is taken as open, so nothing is lost.
	State  State  `json:"state"`
	Answer string `json:"answer,omitempty"`
	// By is who asked. ClosedBy is who closed it: owner (in a terminal or the cockpit), plugin <name>, role <name>; empty
	// when zmina closed it itself, or for an ask closed before this was kept.
	By       string `json:"by,omitempty"`
	ClosedBy string `json:"closed_by,omitempty"`
	// Entered is set on an ask added from a session of another crew, working this crew's files by hand: "dispatcher of crew
	// default". A close made so says it in ClosedBy.
	Entered string    `json:"entered,omitempty"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	// Lapse is what a look that lapsed still owes once it is closed: its task settled, the dispatcher told. It is written
	// with the close, in the same file, and cleared when both are done; until then each beat tries what is left. An answer a
	// worker's lead gave from another node owes the worker its line the same way (CloseOwing). Absent on every other ask, and
	// on an ask closed before this was kept.
	Lapse *Lapse `json:"lapse,omitempty"`
	// Action is what zmina itself runs on the owner's yes to this ask, bound to the content it showed (zmina todo add
	// --action); absent on every other ask.
	Action *Action `json:"action,omitempty"`
	// Rule is a typed ask's kind and the rule's verdict on it (see Rule); absent on every other ask, and on an older one, which
	// read and behave as before.
	Rule *Rule `json:"rule,omitempty"`
	// Budgeted marks a question a role put to the owner itself (zmina todo add from a session of a role of this crew, not a
	// typed ask, not one to its lead): it counts against the ask_budget of By's role for 7 days from Created, whatever
	// becomes of it. Absent on every other ask, and on one made before it was kept, which counts against nothing.
	Budgeted bool `json:"budgeted,omitempty"`
	// Quiet marks a notice for the owner's list that no plugin is told of: a work zmina reports done waits there for his
	// look, and his phone is kept for what needs an answer. Absent on every other ask, and on an older one, which read and
	// behave as before.
	Quiet bool `json:"quiet,omitempty"`
	// Receipt identifies one automatic work completion or stretch of skipped runs, including after this look closes.
	Receipt string `json:"receipt,omitempty"`
	// Cond is the condition an item of zmina's own housekeeping stands for (By "zmina housekeeping"): a key that stays while the
	// same thing lasts, never its words or a count. One open item holds each condition; zmina updates its words, and closes it
	// when the condition clears. A schedule's skipped runs (By "zmina schedule") key theirs by the schedule (shift.ScheduleKey).
	// Absent on every other ask, and on an older one, which read and behave as before.
	Cond string `json:"cond,omitempty"`
	// Stuck are the works (W-n) a question about stuck works lists: every work that stood still past the work beat's span in
	// one beat, asked as one look. An answer that drops (work.StuckDrops) drops each it names; keeping, the recommendation a
	// lapse takes, leaves them as they are. Absent on every other ask, and on an older one, which read and behave as before.
	Stuck []string `json:"stuck,omitempty"`
	// Checked is what a role that did not ask found when it compared the ask with its source (todo checked). An edit of the
	// ask's words clears it: it was said of the old ones. Absent on an ask nobody checked, and on an older one.
	Checked *Checked `json:"checked,omitempty"`
}

// The verdicts of a check: the facts of the ask hold, they are wrong, or the source could not be read.
const (
	FactsHold    = "holds"
	FactsWrong   = "wrong"
	FactsUnknown = "unknown"
)

// Checked is one check of an ask against its source: the verdict, what was read and what it said, who read it and when.
type Checked struct {
	Verdict  string    `json:"verdict"`
	Evidence string    `json:"evidence"`
	By       string    `json:"by"`
	At       time.Time `json:"at"`
}

// Line is the check in one line for whoever reads the ask; empty for an ask nobody checked.
func (c *Checked) Line(loc *time.Location) string {
	if c == nil {
		return ""
	}

	word := map[string]string{FactsHold: "facts hold", FactsWrong: "facts are wrong", FactsUnknown: "could not be checked"}[c.Verdict]
	if word == "" { // a verdict a newer zmina wrote
		word = c.Verdict
	}

	return fmt.Sprintf("%s (%s, %s): %s", word, c.By, c.At.In(loc).Format("2 Jan 15:04"), c.Evidence)
}

// BudgetWeek is how far back a role's questions count against its ask_budget.
const BudgetWeek = 7 * 24 * time.Hour

// Spent is what role's questions to the owner came to in the week before now, by the role that asked them (By, as base names
// it: an instance's with its role's): how many it put to him (Budgeted, made in the week), and how many of its questions
// lapsed unanswered in the week (spent for nothing). A question lapses at the crew's ask_shelf, a week by default, so the
// one that lapses is mostly older than the week it is counted in: lapsed is no part of asked.
func Spent(all []Ask, role string, now time.Time, base func(string) string) (asked, lapsed int) {
	for _, a := range all {
		if base(a.By) != role {
			continue
		}

		in, wasted := a.InBudgetWeek(now)
		if in {
			asked++
		}

		if wasted {
			lapsed++
		}
	}

	return asked, lapsed
}

// LapsedUnanswered reports whether the ask was closed by zmina because nobody answered it: at the crew's ask_shelf, or past
// its Until with its recommendation taken.
func (a Ask) LapsedUnanswered() bool {
	if a.Open() || a.ClosedBy != "" {
		return false
	}

	return !a.Passed.IsZero() || strings.HasPrefix(a.Answer, "lapsed after ")
}

// InBudgetWeek is how a budgeted question counts in the budget's week before now: asked, made in it; wasted, lapsed
// unanswered in it. Both are false on an ask that was never budgeted.
func (a Ask) InBudgetWeek(now time.Time) (asked, wasted bool) {
	if !a.Budgeted {
		return false, false
	}

	return now.Sub(a.Created) < BudgetWeek, a.LapsedUnanswered() && now.Sub(a.LapsedAt()) < BudgetWeek
}

// LapsedAt is when an ask that lapsed unanswered was closed: its Passed, else Updated, which the close wrote last.
func (a Ask) LapsedAt() time.Time {
	if !a.Passed.IsZero() {
		return a.Passed
	}

	return a.Updated
}

// The answers a rule gives: yes (every fact holds, nothing dangerous) or owner (the owner decides, the failed facts named). A rule
// never says no.
const (
	AnswerYes   = "yes"
	AnswerOwner = "owner"
)

// How the owner's answer to a shadow ask compared with the rule's verdict: agree, false-yes (the rule said yes, the owner otherwise)
// or missed (the rule said owner, the owner took the recommendation).
const (
	RuleAgree    = "agree"
	RuleFalseYes = "false-yes"
	RuleMissed   = "missed"
)

// Rule is what a typed ask (zmina todo add --rule <kind>) holds of its rule: the kind, the rule's version and its answer with every
// fact it read (each with what it wants and what zmina found, never the role's words), as the rule engine gives them (kind, version,
// answer, facts are its verdict's names); then the crew's mode for the kind when the ask was made, when the rule ran, and, once the
// owner answered a shadow ask, how his answer compared with it. In shadow the answer is kept from every view of the owner's until he
// answered: whatever shows an ask to him leaves it out.
type Rule struct {
	Kind    string    `json:"kind"`
	Version int       `json:"version,omitempty"`
	Answer  string    `json:"answer,omitempty"`
	Facts   []Fact    `json:"facts,omitempty"`
	Mode    string    `json:"mode,omitempty"`
	At      time.Time `json:"at,omitzero"`
	Agreed  string    `json:"agreed,omitempty"`
	// Look is the look zmina put to the owner when today's decider (a role, a lead) and the rule disagreed, once; Of, on that
	// look, is the item it is about: the owner's answer to it is the baseline for that item.
	Look string `json:"look,omitempty"`
	Of   string `json:"of,omitempty"`
	// Draft and DraftSum are the draft a typed ask of a kind read by meaning (criteria:<kind>) is about, its path and the sha256 of
	// its text when the ask was made: the ask open is the draft's mark, its readers' sign that it is not accepted yet. Check is
	// the number of the check zmina ran on it (criteria/<kind>/checks/<n>.json). Sample marks a look zmina put to the owner on a
	// draft a rule accepted (the first ten, then every fifth): his answer other than yes demotes the kind.
	Draft    string `json:"draft,omitempty"`
	DraftSum string `json:"draft_sum,omitempty"`
	Check    int    `json:"check,omitempty"`
	Sample   bool   `json:"sample,omitempty"`
	// Branch and Head are set on a typed ask about a branch rather than a task (an integration branch into main): the branch, and
	// its commit when the ask was made. Base is the commit the work goes onto, read then too. zmina reads all three itself, never
	// from the role's words, and the rule gathers on them, so a pass after the merge still sees the work's own changes. Absent
	// on an older ask, which reads as before.
	Branch string `json:"branch,omitempty"`
	Head   string `json:"head,omitempty"`
	Base   string `json:"base,omitempty"`
	// Snapshot is what zmina read of the ledger and git for a typed ask about a branch when it was made (see Snapshot); absent
	// on an older ask, on one whose ledger did not read whole then, and on every other ask.
	Snapshot *Snapshot `json:"snapshot,omitzero"`
}

// Fact is one fact a rule read: its name, what the rule wants, what zmina found, and whether it held.
type Fact struct {
	Name string `json:"name"`
	Want string `json:"want,omitempty"`
	Got  string `json:"got,omitempty"`
	Held bool   `json:"held"`
}

// Lapse is a lapsed ask's effects that are not done yet: Note for the dispatcher, Task to settle (Yes: as answered, else
// as set aside), Line for Asker, the role that asked (a lapse at Until; absent on one at the shelf), and which are done.
type Lapse struct {
	Note      string    `json:"note"`
	Task      string    `json:"task,omitempty"`
	Yes       bool      `json:"yes,omitempty"`
	At        time.Time `json:"at"`
	TaskDone  bool      `json:"task_done,omitempty"`
	NoteDone  bool      `json:"note_done,omitempty"`
	Asker     string    `json:"asker,omitempty"`
	Line      string    `json:"line,omitempty"`
	AskerDone bool      `json:"asker_done,omitempty"`
}

// RecSum is the sum of a recommendation as it was shown: a yes given from what was shown carries it, and is refused when
// the ask's recommendation is no longer that one. The first 16 hex digits of its SHA-256.
func RecSum(rec string) string {
	h := sha256.Sum256([]byte(rec))

	return hex.EncodeToString(h[:8])
}

// Decides reports whether the ask is of the class decide: named so, or about security.
func (a Ask) Decides() bool { return a.Class == Decide || a.Security }

// Looks reports whether the ask is of the class look: named so, and not about security. An unclassed ask is neither.
func (a Ask) Looks() bool { return a.Class == Look && !a.Security }

// ShelfStart is when a look's shelf began: when it was made a look, or asked as one.
func (a Ask) ShelfStart() time.Time {
	if a.Looked.After(a.Created) {
		return a.Looked
	}

	return a.Created
}

// ActionCrewPush is the one action an ask carries: this crew's file sent to one node of its nodes:, in place of the file
// there (zmina crew push).
const ActionCrewPush = "crew-push"

// ActionPushing is the result of an action whose yes is being run.
const ActionPushing = "pushing"

// Action is a crew push the owner is asked to say yes to, as zmina built it: the node and the crew, the sum of the file to
// send (Source), the sum and the content of the file it replaces there (Target, TargetFile), the diff between the two the
// owner is shown, and Sum, which binds all of them to this ask. Nothing in it is taken on trust when the yes comes: every
// field is checked again against the files themselves (cmd: actionYes). Result is how the one try ended.
type Action struct {
	Kind       string `json:"kind"`
	Node       string `json:"node"`
	Crew       string `json:"crew"`
	Source     string `json:"source"`
	Target     string `json:"target"`
	TargetFile []byte `json:"target_file"`
	Diff       string `json:"diff"`
	// Whole says the diff is the whole difference, as the files hold it, and fits a plugin's event: only then is a plugin offered
	// its yes. It is checked again against the files when the yes comes.
	Whole  bool   `json:"whole,omitempty"`
	Sum    string `json:"sum"`
	Result string `json:"result,omitempty"`
}

// ActionSum is the sum a yes to the action of ask id names: the SHA-256 of the ask's id, the action's kind, crew, node, both
// file sums and the diff shown, so a yes given to one ask, or to another diff, names another sum.
func ActionSum(id string, a Action) string {
	d := sha256.Sum256([]byte(a.Diff))
	h := sha256.New()

	for _, part := range []string{"zmina action v1", id, a.Kind, a.Crew, a.Node, a.Source, a.Target, hex.EncodeToString(d[:])} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}

	return hex.EncodeToString(h.Sum(nil))
}

// Addressee is the role the ask is addressed to, or "" when it is the owner's (see To).
func (a Ask) Addressee() string {
	return strings.TrimSpace(a.To)
}

// ForOwner reports whether the ask is addressed to the owner: it has no To, or one of blanks only.
func (a Ask) ForOwner() bool {
	return a.Addressee() == ""
}

// Open reports whether the ask still waits on an answer: the owner's, or its addressee's (To).
func (a Ask) Open() bool {
	return a.State != Done && a.State != Yes && a.State != Answered && a.State != Parked && a.State != Ignored
}

// Answerable is nil when the ask takes an answer, else why not: the first answer wins, whoever answers, and an ask closed already
// is refused with how it was closed.
func (a Ask) Answerable() error {
	switch {
	case a.Open():
		return nil
	case !a.Passed.IsZero():
		return fmt.Errorf("%s is already %s, its recommendation taken unanswered at its time: answer the decided item "+
			"that records it to change it", a.ID, a.State)
	default:
		return fmt.Errorf("%s is already %s (an ask takes its first answer)", a.ID, a.State)
	}
}

var (
	idRe   = regexp.MustCompile(`^A-([0-9]+)$`)
	fileRe = regexp.MustCompile(`^A-([0-9]+)\.json$`)
)

// Store keeps one crew's asks. Callers hold zmina's state lock while they write.
type Store struct {
	Dir string
	// Rename, when set, is the name a role's old name stands for now (crew.Crew.Canonical): an ask read is addressed to
	// (To) and asked by (Role) the role an old name stands for, and saved so the next time it is written. By, who
	// recorded it, is kept as it was.
	Rename func(string) string
}

// Add gives the ask the next id — above every A-<n>.json in the directory, readable or not — and writes it. It
// never replaces an existing file.
func (s *Store) Add(it Ask, now time.Time) (Ask, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return it, fmt.Errorf("asks: %w", err)
	}

	n := 0

	for _, e := range entries {
		if m := fileRe.FindStringSubmatch(e.Name()); m != nil {
			if v, _ := strconv.Atoi(m[1]); v > n {
				n = v
			}
		}
	}

	it.ID = "A-" + strconv.Itoa(n+1)
	it.State = Open
	it.Created, it.Updated = now, now

	return it, s.write(it, true)
}

// Put writes an ask over its file.
func (s *Store) Put(it Ask) error { return s.write(it, false) }

func (s *Store) write(it Ask, fresh bool) error {
	if !idRe.MatchString(it.ID) {
		return fmt.Errorf("asks: bad id %q", it.ID)
	}

	if err := fsx.MkdirAll(s.Dir, 0o700); err != nil {
		return fmt.Errorf("asks: %w", err)
	}

	raw, err := json.MarshalIndent(it, "", "  ")
	if err != nil {
		return err
	}

	path := filepath.Join(s.Dir, it.ID+".json")

	write := fsx.WriteFile
	if fresh {
		// A new one takes its name with its content, and only when the name is free.
		write = fsx.CreateFile
	}

	if err := write(path, raw, 0o600); err != nil {
		return fmt.Errorf("asks: %w", err)
	}

	return nil
}

// Get reads one ask; "3", "a-3" and "A-3" are A-3.
func (s *Store) Get(id string) (Ask, error) {
	id = Normalize(id)
	if !idRe.MatchString(id) {
		return Ask{}, fmt.Errorf("no ask %s", id)
	}

	it, err := read(filepath.Join(s.Dir, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return it, fmt.Errorf("no ask %s", id)
	}

	return s.renamed(it), err
}

// renamed is it with its addressee and its asker under Rename.
func (s *Store) renamed(it Ask) Ask {
	if s.Rename == nil {
		return it
	}

	if to := strings.TrimSpace(it.To); to != "" {
		if now := s.Rename(to); now != to {
			it.To = now
		}
	}

	if it.Role != "" {
		it.Role = s.Rename(it.Role)
	}

	return it
}

func read(path string) (Ask, error) {
	var it Ask

	raw, err := os.ReadFile(path)
	if err != nil {
		return it, err
	}

	name := strings.TrimSuffix(filepath.Base(path), ".json")

	if err := json.Unmarshal(raw, &it); err != nil {
		return it, fmt.Errorf("ask %s: %w", name, err)
	}

	if it.ID != name {
		return it, fmt.Errorf("ask %s: the file says it is %q", name, it.ID)
	}

	return it, nil
}

// Scan reads every ask, oldest first, and names the files it could not read.
func (s *Store) Scan() (items []Ask, problems []string, err error) {
	items, bad, err := s.scan()

	for _, name := range slices.Sorted(maps.Keys(bad)) {
		problems = append(problems, bad[name])
	}

	return items, problems, err
}

// Unreadable names each ask file that does not read (by its file name) with why. Such an ask is on no list: the
// ticker tells the dispatcher and doctor names it.
func (s *Store) Unreadable() (map[string]string, error) {
	_, bad, err := s.scan()

	return bad, err
}

func (s *Store) scan() (items []Ask, unreadable map[string]string, err error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}

	if err != nil {
		return nil, nil, fmt.Errorf("asks: %w", err)
	}

	for _, e := range entries {
		if !fileRe.MatchString(e.Name()) {
			continue
		}

		it, err := read(filepath.Join(s.Dir, e.Name()))
		if err != nil {
			if unreadable == nil {
				unreadable = map[string]string{}
			}

			unreadable[e.Name()] = err.Error()

			continue
		}

		items = append(items, s.renamed(it))
	}

	sort.Slice(items, func(i, j int) bool { return num(items[i].ID) < num(items[j].ID) })

	return items, unreadable, nil
}

// Pending is every ask still waiting on an answer, oldest first: the owner's and those addressed to a role (Ask.ForOwner tells them apart).
func (s *Store) Pending() []Ask {
	all, _, _ := s.Scan()

	var out []Ask

	for _, it := range all {
		if it.Open() {
			out = append(out, it)
		}
	}

	return out
}

// Close takes an open ask off the list as done, yes, answered or parked; answer, when given, is the owner's words.
func (s *Store) Close(id string, st State, answer string, now time.Time) (Ask, error) {
	return s.CloseBy(id, st, answer, "", now)
}

// CloseBy is Close that keeps who closed the ask. The first answer wins: an ask that is not open any more is refused,
// whoever answers, with how it was closed.
func (s *Store) CloseBy(id string, st State, answer, by string, now time.Time) (Ask, error) {
	it, err := s.Get(id)
	if err != nil {
		return it, err
	}

	if err := it.Answerable(); err != nil {
		return it, err
	}

	it.State, it.Updated, it.ClosedBy = st, now, by
	if answer != "" {
		it.Answer = answer
	}

	it.Settle()

	return it, s.Put(it)
}

// CloseOwing is CloseBy for a close that owes its asker a line (l: Asker, Line), written in the same write as the close: an
// answer a lead gave from another node to a worker that may be down, or whose queue may be full, reaches it by the beats that
// follow (cmd's settleLapses), though the ask is closed.
func (s *Store) CloseOwing(id string, st State, answer, by string, l Lapse, now time.Time) (Ask, error) {
	it, err := s.Get(id)
	if err != nil {
		return it, err
	}

	if !it.Open() {
		return it, fmt.Errorf("%s is already %s (an ask takes its first answer)", it.ID, it.State)
	}

	it.State, it.Updated, it.ClosedBy, it.Lapse = st, now, by, &l
	if answer != "" {
		it.Answer = answer
	}

	it.Settle()

	return it, s.Put(it)
}

// CloseLapsed closes an open ask that lapsed, with what it still owes (Lapse) in the same write: a close is never kept
// without its effects, nor its effects without the close.
func (s *Store) CloseLapsed(id string, st State, answer string, l Lapse, now time.Time) (Ask, error) {
	return s.closeLapsed(id, st, answer, l, now, false)
}

// ClosePassed is CloseLapsed for an ask whose Until passed: it takes its recommendation (yes) and keeps when (Passed).
func (s *Store) ClosePassed(id, answer string, l Lapse, now time.Time) (Ask, error) {
	return s.closeLapsed(id, Yes, answer, l, now, true)
}

func (s *Store) closeLapsed(id string, st State, answer string, l Lapse, now time.Time, passed bool) (Ask, error) {
	it, err := s.Get(id)
	if err != nil {
		return it, err
	}

	if !it.Open() {
		return it, fmt.Errorf("%s is already %s (an ask takes its first answer)", it.ID, it.State)
	}

	it.State, it.Updated, it.ClosedBy, it.Answer, it.Lapse = st, now, "", answer, &l
	if passed {
		it.Passed = now
	}

	return it, s.Put(it)
}

// Normalize turns 3, a-3 and A-3 into A-3.
func Normalize(id string) string {
	id = strings.ToUpper(strings.TrimSpace(id))
	if _, err := strconv.Atoi(id); err == nil {
		return "A-" + id
	}

	return id
}

func num(id string) int {
	v, _ := strconv.Atoi(strings.TrimPrefix(id, "A-"))

	return v
}
