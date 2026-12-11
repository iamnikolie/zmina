// Package work is the owner's side of the ledger: one JSON file per work under works/ next to the tasks. A work is an
// outcome the owner receives (a released version, a sent letter, a finished document). Its steps are tasks of the crew
// (one role each) that name it, and its parts are other works that name it as their parent, in this crew or another.
// The store keeps what the owner and the roles said of the work; what it is now (going, waiting, done) is worked out
// from its steps and parts (Derive), and zmina's sweep writes that back.
package work

import (
	"encoding/json"
	"errors"
	"fmt"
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

// State is where a work is.
type State string

const (
	// Going works have a step in hand, or one to come.
	Going State = "going"
	// Waiting works wait on someone or something (Wait says on what).
	Waiting State = "waiting"
	// Done works were received by the owner: every step and part is done.
	Done State = "done"
	// Dropped works are not wanted any more.
	Dropped State = "dropped"
)

// States lists every state, in order.
var States = []State{Going, Waiting, Done, Dropped}

// Open reports whether the work is still going or waiting; a state this zmina does not know counts as open.
func (s State) Open() bool { return s != Done && s != Dropped }

// What a work waits on (Wait.On).
const (
	// OnOwner: an answer or a yes of the owner.
	OnOwner = "owner"
	// OnOutside: an answer from outside the crews (a client, a bank, a contractor), with a follow-up date.
	OnOutside = "outside"
	// OnWork: another work (Wait.What is its reference).
	OnWork = "work"
	// OnDate: a date (Wait.Until).
	OnDate = "date"
)

// WaitOns lists what a work may wait on.
var WaitOns = []string{OnOwner, OnOutside, OnWork, OnDate}

// Wait is what a work was set to wait on, by hand (zmina work wait): the owner, an answer from outside, another work or a
// date. A work also waits, with no Wait, while its steps do (Derive).
type Wait struct {
	On string `json:"on"`
	// What is who or what it waits on, in plain words, or a work's reference for OnWork.
	What string `json:"what,omitempty"`
	// Until is the follow-up date of an answer from outside, or the date waited on.
	Until time.Time `json:"until,omitzero"`
	// Every is how long one follow-up waits on the next; 0: the time from Since to the first Until.
	Every time.Duration `json:"every,omitempty"`
	// Reminders is how many follow-ups zmina has made for an answer from outside.
	Reminders int       `json:"reminders,omitempty"`
	Since     time.Time `json:"since"`
}

// RemindersMax is how many follow-ups an answer from outside gets before the work goes to the owner.
const RemindersMax = 2

// Outward is one thing that went outside for a work: what, to whom, when, who sent it, and the owner's yes (an ask he
// answered, with his words when he wrote some).
type Outward struct {
	What   string    `json:"what"`
	To     string    `json:"to"`
	At     time.Time `json:"at"`
	By     string    `json:"by,omitempty"`
	Yes    string    `json:"yes"`
	Answer string    `json:"answer,omitempty"`
}

// Closure is how a work was closed: by whom (a role, "hand" for the owner, "zmina" for the sweep), when, as what, and why.
type Closure struct {
	// Acceptance pins the independent observations approved at automatic delivery.
	Acceptance string `json:"acceptance,omitempty"`
	// Proof is the record of an automatic completion. Receipt identifies one
	// top-level close across retries. Notice is set after its ask is durable.
	Proof   []StepProof `json:"proof,omitempty"`
	Receipt string      `json:"receipt,omitempty"`
	Notice  string      `json:"notice,omitempty"`
	OutYes  string      `json:"out_yes,omitempty"`
	By      string      `json:"by"`
	At      time.Time   `json:"at"`
	State   State       `json:"state"`
	Note    string      `json:"note,omitempty"`
	// From is the node the owner closed it from, when he did so from another node over the mesh (work/act); Yes the ask of that
	// node whose yes a role closed it on, Answer the owner's words on it. All optional: a closure made here has none.
	From   string `json:"from,omitempty"`
	Yes    string `json:"yes,omitempty"`
	Answer string `json:"answer,omitempty"`
}

// Retraction is the outstanding correction to a previous automatic close.
// The work reopens first. Its old result is retired on the same or a later beat.
type Retraction struct {
	Receipt string `json:"receipt,omitempty"`
	Why     string `json:"why"`
}

// Work is one outcome the owner receives.
type Work struct {
	ID string `json:"id"`
	// Acceptance points to an immutable local plan and its observations. Reopening
	// keeps the intent and baseline, but invalidates every earlier review.
	Acceptance     string `json:"acceptance,omitempty"`
	AcceptanceTurn int    `json:"acceptance_turn,omitempty"`
	// Title says what changes for the owner, not what is being done; Why is why it is wanted, and by whom; DoneWhen is a
	// check anyone can run that says it is done.
	Title    string `json:"title"`
	Why      string `json:"why"`
	DoneWhen string `json:"done_when"`
	// Delivery is the evidence required before the beat can close the work.
	// PriorOut prevents a previous opening's approval from satisfying a new one.
	Delivery string      `json:"delivery,omitempty"`
	PriorOut string      `json:"prior_out,omitempty"`
	Retract  *Retraction `json:"retract,omitempty"`
	// Parents are the works this one is a part of: W-<n> in this crew, <node>/<crew>/W-<n> or <crew>/W-<n> in another.
	Parents []string `json:"parents,omitempty"`
	State   State    `json:"state"`
	Wait    *Wait    `json:"wait,omitempty"`
	// Now is the "now" line someone set (a role, the owner): what is happening and what comes next. Derive says one of its
	// own when this one is older than the work's latest step.
	Now   string    `json:"now,omitempty"`
	NowAt time.Time `json:"now_at,omitzero"`
	// Project is the product or project the work is for; Budget what it may cost in API-equivalent dollars before it goes to
	// the owner (0: none).
	Project string  `json:"project,omitempty"`
	Budget  float64 `json:"budget,omitempty"`
	// Review is how its steps are reviewed: "" as the crew file says (auto_review), "off" not at all, "1" to "5" at most
	// that many rounds, never more than the crew file's.
	Review string `json:"review,omitempty"`
	// Lang is the language the owner reads the work in, when it was filed in one.
	Lang    string    `json:"lang,omitempty"`
	By      string    `json:"by,omitempty"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	Closed  *Closure  `json:"closed,omitempty"`
	// Told are the things told of the work once, so a sweep tells each once: to the owner (budget, stuck, reminders) or to the
	// dispatcher (idle: and held: stretches, IdleKey).
	Told []string `json:"told,omitempty"`
	// Out is what went outside for the work (sent, published, paid), each with the owner's yes it went on.
	Out []Outward `json:"out,omitempty"`
	// Trees are the branches and worktrees of its steps and what its close as done did with each: removed once its landing is
	// recorded and its worktree is clean, else kept with why. TreesAt is when zmina last looked at them; zero: not yet since the
	// close. A reopen clears both. An older zmina drops them from a work file it rewrites.
	Trees   []Tree    `json:"trees,omitempty"`
	TreesAt time.Time `json:"trees_at,omitzero"`
	// Adopted are the branches and worktrees made outside its steps that the work owns: an integration branch a step landed
	// in, one adopted by hand, one the pass over the ownerless put here. A step's own branch and worktree are on its task. An
	// older zmina drops it from a work file it rewrites.
	Adopted []Owned `json:"adopted,omitempty"`
}

// What became of a branch and worktree a work owns when it closed (Tree.State).
const (
	// TreeWent: the branch and its worktree were removed (or were gone already).
	TreeWent = "went"
	// TreeStayed: they stay; Tree.Why says why (not landed, uncommitted changes, another branch builds on it, a step still open).
	TreeStayed = "stayed"
)

// Tree is a branch and worktree of one of a work's steps, and what the work's close did with it: the step (Task), the
// repository, branch and worktree, whether it went or stayed, why, and when zmina said so.
type Tree struct {
	Task     string    `json:"task"`
	Repo     string    `json:"repo"`
	Branch   string    `json:"branch"`
	Worktree string    `json:"worktree,omitempty"`
	State    string    `json:"state"`
	Why      string    `json:"why,omitempty"`
	At       time.Time `json:"at"`
}

// Stays reports whether any of the work's trees stayed when it was last looked at.
func (w Work) Stays() bool {
	for _, t := range w.Trees {
		if t.State == TreeStayed {
			return true
		}
	}

	return false
}

// Reopen opens a closed work again, as every reopen does (here or from another node): going, no closure, its branches not
// looked at since a close, so the next close as done looks at them again, and no idle stretch told (IdleKey).
func (w *Work) Reopen(now time.Time) {
	if w.Acceptance != "" {
		w.AcceptanceTurn++
	}
	w.State, w.Closed, w.Updated = Going, nil, now
	w.Trees, w.TreesAt = nil, time.Time{}
	if len(w.Out) > 0 {
		w.PriorOut = w.Out[len(w.Out)-1].Yes
	}

	// An idle stretch told before the close is not this one: the dispatcher hears again of the work opened again.
	w.Told = slices.DeleteFunc(w.Told, func(k string) bool { return strings.HasPrefix(k, IdlePrefix) || strings.HasPrefix(k, HeldPrefix) })
}

// WasTold reports whether what was told (Told).
func (w Work) WasTold(what string) bool { return slices.Contains(w.Told, what) }

// Tell marks what as told; it reports whether it was new.
func (w *Work) Tell(what string) bool {
	if w.WasTold(what) {
		return false
	}

	w.Told = append(w.Told, what)

	return true
}

// Has reports whether the work names parent among its parents.
func (w Work) Has(parent string) bool {
	return slices.ContainsFunc(w.Parents, func(p string) bool { return SameRef(p, parent) })
}

var (
	idRe   = regexp.MustCompile(`^W-([0-9]+)$`)
	fileRe = regexp.MustCompile(`^W-([0-9]+)\.json$`)
)

// ValidID reports whether id is a work's id as the store keeps it: W-<n>, and so never a path.
func ValidID(id string) bool { return idRe.MatchString(id) }

// Normalize turns 3, w-3 and W-3 into W-3.
func Normalize(id string) string {
	id = strings.ToUpper(strings.TrimSpace(id))
	if _, err := strconv.Atoi(id); err == nil {
		return "W-" + id
	}

	return id
}

func num(id string) int {
	v, _ := strconv.Atoi(strings.TrimPrefix(id, "W-"))

	return v
}

// Ref is a work named from anywhere: its id, and the crew (and node) it lives in when not here.
type Ref struct {
	Node string
	Crew string
	ID   string
}

// ParseRef reads W-3, <crew>/W-3 or <node>/<crew>/W-3.
func ParseRef(s string) (Ref, error) {
	parts := strings.Split(strings.TrimSpace(s), "/")

	r := Ref{ID: Normalize(parts[len(parts)-1])}
	if !ValidID(r.ID) {
		return Ref{}, fmt.Errorf("work %q: W-<n>, <crew>/W-<n> or <node>/<crew>/W-<n>", s)
	}

	switch len(parts) {
	case 1:
	case 2:
		r.Crew = parts[0]
	case 3:
		r.Node, r.Crew = parts[0], parts[1]
	default:
		return Ref{}, fmt.Errorf("work %q: W-<n>, <crew>/W-<n> or <node>/<crew>/W-<n>", s)
	}

	for _, p := range []string{r.Node, r.Crew} {
		if strings.ContainsAny(p, " \t\\") || p == "." || p == ".." {
			return Ref{}, fmt.Errorf("work %q: a node or crew name is one word", s)
		}
	}

	return r, nil
}

// String is the reference as written: the shortest form that names it.
func (r Ref) String() string {
	switch {
	case r.Node != "":
		return r.Node + "/" + r.Crew + "/" + r.ID
	case r.Crew != "":
		return r.Crew + "/" + r.ID
	}

	return r.ID
}

// Local reports whether the reference names a work of this crew (no crew, or this crew on this node).
func (r Ref) Local(node, crew string) bool {
	return r.Crew == "" || r.Crew == crew && (r.Node == "" || r.Node == node)
}

// SameRef reports whether two references are written alike, the id's case aside.
func SameRef(a, b string) bool {
	ra, errA := ParseRef(a)
	rb, errB := ParseRef(b)

	if errA != nil || errB != nil {
		return a == b
	}

	return ra == rb
}

// ErrNotFound is a work the store has no file of.
var ErrNotFound = errors.New("no such work")

// ErrExists is returned when a new work's file is already there.
var ErrExists = errors.New("work file already exists")

// Store keeps the works of one crew. Callers hold zmina's state lock while they write.
type Store struct {
	Dir string
}

// Add gives w the next id (above every W-<n>.json in the directory, readable or not), fills its times and state, and
// writes it. It never replaces an existing file.
func (s *Store) Add(w Work, now time.Time) (Work, error) {
	n, err := s.highest()
	if err != nil {
		return w, err
	}

	w.ID = "W-" + strconv.Itoa(n+1)
	if w.State == "" {
		w.State = Going
	}

	w.Created, w.Updated = now, now

	return w, s.write(w, true)
}

// Put writes a work over its file.
func (s *Store) Put(w Work) error { return s.write(w, false) }

func (s *Store) write(w Work, fresh bool) error {
	if !ValidID(w.ID) {
		return fmt.Errorf("work: bad id %q", w.ID)
	}

	if err := fsx.MkdirAll(s.Dir, 0o700); err != nil {
		return fmt.Errorf("work: %w", err)
	}

	raw, err := json.MarshalIndent(w, "", "  ")
	if err != nil {
		return err
	}

	path := filepath.Join(s.Dir, w.ID+".json")

	if fresh {
		if err := fsx.CreateFile(path, raw, 0o600); err != nil {
			if errors.Is(err, os.ErrExist) {
				return fmt.Errorf("work %s: %w", w.ID, ErrExists)
			}

			return fmt.Errorf("work: %w", err)
		}

		return nil
	}

	if err := fsx.WriteFile(path, raw, 0o600); err != nil {
		return fmt.Errorf("work: %w", err)
	}

	return nil
}

func (s *Store) highest() (int, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("work: %w", err)
	}

	n := 0

	for _, e := range entries {
		if m := fileRe.FindStringSubmatch(e.Name()); m != nil {
			if v, _ := strconv.Atoi(m[1]); v > n {
				n = v
			}
		}
	}

	return n, nil
}

// Get reads one work; "3" and "w-3" mean W-3.
func (s *Store) Get(id string) (Work, error) {
	id = Normalize(id)
	if !ValidID(id) {
		return Work{}, fmt.Errorf("no work %s: %w", id, ErrNotFound)
	}

	w, err := read(filepath.Join(s.Dir, id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return w, fmt.Errorf("no work %s: %w", id, ErrNotFound)
	}

	return w, err
}

func read(path string) (Work, error) {
	var w Work

	raw, err := os.ReadFile(path)
	if err != nil {
		return w, err
	}

	name := strings.TrimSuffix(filepath.Base(path), ".json")

	if err := json.Unmarshal(raw, &w); err != nil {
		return w, fmt.Errorf("work %s: %w", name, err)
	}

	if w.ID != name {
		return w, fmt.Errorf("work %s: the file says it is %q", name, w.ID)
	}

	return w, nil
}

// Scan reads every work, oldest first, and says which files it could not read.
func (s *Store) Scan() (works []Work, problems []string, err error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}

	if err != nil {
		return nil, nil, fmt.Errorf("work: %w", err)
	}

	for _, e := range entries {
		if !fileRe.MatchString(e.Name()) {
			continue
		}

		w, err := read(filepath.Join(s.Dir, e.Name()))
		if err != nil {
			problems = append(problems, err.Error())

			continue
		}

		works = append(works, w)
	}

	sort.Slice(works, func(i, j int) bool { return num(works[i].ID) < num(works[j].ID) })

	return works, problems, nil
}

// All reads every readable work, oldest first.
func (s *Store) All() ([]Work, error) {
	works, _, err := s.Scan()

	return works, err
}

// Close closes an open work as done or dropped.
func (s *Store) Close(id string, st State, by, note string, now time.Time) (Work, error) {
	if st != Done && st != Dropped {
		return Work{}, fmt.Errorf("work: close as done or dropped, not %q", st)
	}

	w, err := s.Get(id)
	if err != nil {
		return w, err
	}

	w.State, w.Wait = st, nil
	w.Closed = &Closure{By: by, At: now, State: st, Note: note}
	w.Updated = now

	return w, s.Put(w)
}

// Remove takes away work id's file: only for a work filed a moment ago whose first step could not be made.
func (s *Store) Remove(id string) error {
	id = Normalize(id)
	if !ValidID(id) {
		return fmt.Errorf("%q: %w", id, ErrNotFound)
	}

	return os.Remove(filepath.Join(s.Dir, id+".json"))
}

// ReviewRounds is how many review rounds a step of works ws gets, crew being the crew file's: the fewest any of them
// allows, 0 when one says off.
func ReviewRounds(ws []Work, crew int) int {
	for _, w := range ws {
		switch {
		case w.Review == "off":
			return 0
		case len(w.Review) == 1 && w.Review[0] >= '1' && w.Review[0] <= '5':
			crew = min(crew, int(w.Review[0]-'0'))
		}
	}

	return crew
}

// ValidReview reports whether v is a work's review setting: "", off, or 1 to 5.
func ValidReview(v string) bool {
	return v == "" || v == "off" || len(v) == 1 && v[0] >= '1' && v[0] <= '5'
}
