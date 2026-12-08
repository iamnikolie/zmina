package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/findings"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/plant"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// plantDraw is auto_review's plant's random draw: plantDraw(k) is in [0, k). Tests set it.
var plantDraw = rand.IntN

// The outcomes of a planted review.
const (
	// plantCaught: a finding of the reject names the plant.
	plantCaught = "caught"
	// plantMissed: the review accepted, or rejected with no finding that names it.
	plantMissed = "missed"
	// plantUnread: the reject's findings did not split, so whether one names it is not known.
	plantUnread = "unread"
	// plantVoid: the review ended with no verdict (dropped, parked, closed by force): it scores nothing.
	plantVoid = "void"
)

// plantRecord is one planted review, kept in the crew's plants directory and not on the task, so that the review's own task show
// says nothing of it: which review of which task, the seat and its model, the copy it reads, the defect, and once the review is
// closed what became of it.
type plantRecord struct {
	Review string `json:"review"`
	Of     string `json:"of"`
	Round  int    `json:"round"`
	Seat   string `json:"seat"`
	// Model is the seat's model as the crew file names it, else its family; Family is the family either way.
	Model  string `json:"model"`
	Family string `json:"family"`
	// Copy is the review copy the reviewer reads; Head the work's head it was made from, Planted the copy's head.
	Copy    string      `json:"copy"`
	Head    string      `json:"head"`
	Planted string      `json:"planted"`
	Plant   plant.Plant `json:"plant"`
	Made    time.Time   `json:"made"`
	// Outcome is caught, missed, unread or void once the review is closed; Finding the id of the finding that caught it; Why a
	// word on the outcome.
	Outcome string     `json:"outcome,omitempty"`
	Finding string     `json:"finding,omitempty"`
	Why     string     `json:"why,omitempty"`
	Decided *time.Time `json:"decided,omitempty"`
}

// plantCount is how many round-1 reviews zmina has made while the plant was on, and the window of the last one planted (nil:
// none yet): what decides the next draw (plant.Due).
type plantCount struct {
	Seen   int  `json:"seen"`
	Window *int `json:"window,omitempty"`
}

// plantRecordPath is where the record of review is kept while it is open, or decided with its copy still there.
func plantRecordPath(s *shift.Shift, review string) string {
	return filepath.Join(s.Crew.Layout().Plants(), review+".json")
}

// plantDonePath is where the record of review is kept once it is decided and its copy is gone: out of what each beat reads.
func plantDonePath(s *shift.Shift, review string) string {
	return filepath.Join(s.Crew.Layout().Plants(), "done", review+".json")
}

// plantPendingPath is where a plant made for the round-1 review of task of waits until the review is made.
func plantPendingPath(s *shift.Shift, of string) string {
	return filepath.Join(s.Crew.Layout().Plants(), "pending", of+".json")
}

func plantCountPath(s *shift.Shift) string {
	return filepath.Join(s.Crew.Layout().Plants(), "count.json")
}

// loadPlant is the plant record of review, open or done; ok is false when the review was not planted.
func loadPlant(s *shift.Shift, review string) (r plantRecord, ok bool, err error) {
	r, ok, err = loadPlantFile(plantRecordPath(s, review), review)
	if ok || err != nil {
		return r, ok, err
	}

	return loadPlantFile(plantDonePath(s, review), review)
}

// loadPlantFile is loadPlant from the record's path.
func loadPlantFile(path, review string) (r plantRecord, ok bool, err error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return plantRecord{}, false, nil
	}

	if err != nil {
		return plantRecord{}, false, err
	}

	if err := json.Unmarshal(raw, &r); err != nil {
		return plantRecord{}, false, fmt.Errorf("plant record of %s: %w", review, err)
	}

	return r, true, nil
}

func savePlantJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}

	if err := fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(path, append(raw, '\n'), 0o600)
}

func savePlant(s *shift.Shift, r plantRecord) error {
	return savePlantJSON(plantRecordPath(s, r.Review), r)
}

// retirePlant moves the record of a decided plant whose copy is gone to plants/done.
func retirePlant(s *shift.Shift, r plantRecord) error {
	if err := savePlantJSON(plantDonePath(s, r.Review), r); err != nil {
		return err
	}

	return os.Remove(plantRecordPath(s, r.Review))
}

func loadPlantCount(s *shift.Shift) (plantCount, error) {
	var c plantCount

	raw, err := os.ReadFile(plantCountPath(s))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}

	if err != nil {
		return c, err
	}

	return c, json.Unmarshal(raw, &c)
}

// plantReady is a round-1 review about to be made while the plant is on: n is its number in the count, and rec its plant when
// the draw planted it, its copy made at the path the review's text names (nil: the review reads the work). Nothing is counted
// until the review is made (done).
type plantReady struct {
	count     plantCount
	n, window int
	rec       *plantRecord
}

// plantCopyKey names the directory a review copy is made in: random, so that the path says nothing of the review. Tests set it.
var plantCopyKey = func() string { return fmt.Sprintf("%08x", rand.Uint32()) }

// plantCopyPath is where a review copy of root's work is made: under the crew's worktrees, in a directory of its own named by
// key, with the base name of root's worktree, so that the path reads as the work's and names no review.
func plantCopyPath(s *shift.Shift, root task.Task, key string) string {
	return filepath.Join(s.Crew.Layout().Worktrees(), ".review", key, filepath.Base(root.Worktree))
}

// removePlantCopy takes review copy dir away, and the directory of its own it was made in.
func removePlantCopy(dir string) error {
	if err := worktree.RemoveCopy(dir); err != nil {
		return err
	}

	if err := os.Remove(filepath.Dir(dir)); err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTEMPTY) {
		return err
	}

	return nil
}

// plantPrepare readies the count for a round-1 review of root that is about to be made and, when the draw plants this one, makes
// its review copy with the defect in it. A plant made for a review that could not be made waits in plants/pending and is taken
// again by the next try, with no new draw and no new copy. nil: the plant is off or this is no round-1 review. A ready with no
// rec: no plant (not drawn, nothing in the change to plant in, or a step that failed, which is logged and leaves the window
// open); the review then reads the work itself.
func (a *app) plantPrepare(s *shift.Shift, root task.Task, round int) *plantReady {
	every := s.Crew.AutoReviewPlant()
	if every == 0 || round != 1 || root.Closed == nil || root.Closed.Review == nil || !isDir(root.Worktree) {
		return nil
	}

	head := root.Closed.Review.Head
	if !worktree.IsSHA(head) || root.Base == "" {
		return nil
	}

	count, err := loadPlantCount(s)
	if err != nil {
		s.Log("", "review-plant", root.ID, "no plant: the count does not read: "+err.Error())

		return nil
	}

	n := count.Seen + 1
	window := plant.Window(n, every)
	taken := count.Window != nil && *count.Window == window
	ready := &plantReady{count: count, n: n, window: window}

	if r, ok, _ := loadPlantFile(plantPendingPath(s, root.ID), root.ID); ok {
		if r.Head == head && !taken && worktree.IsCopy(r.Copy) == nil {
			ready.rec = &r

			return ready
		}

		dropPending(s, r)
	}

	if !plant.Due(n, every, taken, plantDraw) {
		return ready
	}

	diff, err := worktree.Diff(root.Worktree, root.Base, head)
	if err != nil {
		s.Log("", "review-plant", root.ID, "no plant: the change does not read: "+err.Error())

		return ready
	}

	p, ok := plant.Pick(plant.Added(diff), plantDraw)
	if !ok {
		return ready
	}

	dst := plantCopyPath(s, root, plantCopyKey())

	planted, err := makePlantCopy(root, dst, head, p)
	if err == nil {
		r := plantRecord{Of: root.ID, Round: round, Copy: dst, Head: head, Planted: planted, Plant: p, Made: s.Now()}
		if err = savePlantJSON(plantPendingPath(s, root.ID), r); err == nil {
			ready.rec = &r

			return ready
		}
	}

	_ = removePlantCopy(dst)

	s.Log("", "review-plant", root.ID, "no plant: "+err.Error())

	return ready
}

// dropPending takes away a plant that waited for a review that was not made, and its copy.
func dropPending(s *shift.Shift, r plantRecord) {
	_ = removePlantCopy(r.Copy)
	_ = os.Remove(plantPendingPath(s, r.Of))
}

// makePlantCopy makes the review copy of root's head at dst and plants p in it; it returns the copy's head.
func makePlantCopy(root task.Task, dst, head string, p plant.Plant) (string, error) {
	if err := worktree.MakeCopy(root.Worktree, dst, head, root.Base, root.Branch); err != nil {
		return "", err
	}

	raw, err := os.ReadFile(filepath.Join(dst, filepath.FromSlash(p.File)))
	if err != nil {
		return "", err
	}

	text, err := plant.Apply(string(raw), p)
	if err != nil {
		return "", err
	}

	return worktree.AmendCopy(dst, p.File, text)
}

// copy is the review copy the text of the review names for the work; zero without a plant.
func (r *plantReady) copy() reviewCopy {
	if r == nil || r.rec == nil {
		return reviewCopy{}
	}

	return reviewCopy{Dir: r.rec.Copy, Head: r.rec.Planted}
}

// done counts review t once it is made, and records its plant: the review's own record replaces the pending one. A review that
// was not made counts nothing, and its plant waits for the next try. A record that cannot be saved is logged and told to the
// dispatcher once: the review reads a planted copy that nothing will score or take away.
func (r *plantReady) done(s *shift.Shift, root, t task.Task) {
	if r == nil || t.ID == "" {
		return
	}

	r.count.Seen = r.n

	if r.rec != nil {
		r.rec.Review, r.rec.Seat = t.ID, t.Role
		r.rec.Model, r.rec.Family = seatModel(s, t.Role)

		if err := savePlant(s, *r.rec); err != nil {
			s.Log("", "review-plant", root.ID, "the plant of "+t.ID+" is not recorded: "+err.Error())
			_, _ = s.NoteOnce("plant-unsaved/"+t.ID, "zmina", fmt.Sprintf("review %s of %s reads a review copy with a planted defect at "+
				"%s, and its record is not saved (%v): the plant's finding will reach the author; remove %s when the review is closed",
				t.ID, root.ID, r.rec.Plant.Where(), err, r.rec.Copy), false)
		} else {
			_ = os.Remove(plantPendingPath(s, root.ID))
		}

		r.count.Window = &r.window
	}

	if err := savePlantJSON(plantCountPath(s), r.count); err != nil {
		s.Log("", "review-plant", root.ID, "the count is not saved: "+err.Error())
	}
}

// seatModel is the model the crew file names for seat (its base role), else its family, and the family.
func seatModel(s *shift.Shift, seat string) (model, family string) {
	r, err := s.Crew.Role(route.Base(seat))
	if err != nil {
		return "", ""
	}

	family = route.Family(r.Runtime, r.Model)
	if r.Model != "" {
		return r.Model, family
	}

	return family, family
}

// plantOnly is why a reject whose only finding named the plant passes: nothing is left to verify, and the work passes as one whose
// every finding was held back.
const plantOnly = "its only finding named the defect zmina planted in the copy it read"

// plantFilter takes out of found the finding that is surely the plant's of review rev (plant.Catch's Tight), so that neither the
// verifier nor the author reads it; planted says rev is a planted review. A finding that only comes near the plant goes to
// verify like any: the verifier checks it against the work, where the plant is not.
func plantFilter(s *shift.Shift, rev task.Task, found []task.Finding) (rest []task.Finding, planted bool) {
	r, ok, err := loadPlant(s, rev.ID)
	if err != nil || !ok {
		return found, false
	}

	c, caught := plant.Caught(r.Plant, found)
	if !caught || !c.Tight {
		return found, true
	}

	rest = make([]task.Finding, 0, len(found)-1)

	for _, f := range found {
		if f.ID != c.ID {
			rest = append(rest, f)
		}
	}

	return rest, true
}

// plantDecide records what became of the plant of review rev once the review is closed (caught, missed, unread, or void when
// it ended with no verdict) and takes its copy away; an accept's findings are read too, a minor one may name the plant. A review that is not planted, still open, or
// decided already: nothing.
func (a *app) plantDecide(s *shift.Shift, rev task.Task) []string {
	r, ok, err := loadPlant(s, rev.ID)
	if err != nil || !ok || r.Outcome != "" || rev.State.Active() {
		return nil
	}

	if rev.Review == nil || rev.Review.Verdict == "" {
		r.Outcome, r.Why = plantVoid, "closed with no verdict ("+string(rev.State)+")"
	} else {
		parts, perr := a.reviewParts(s, rev)
		found, err := findings.Split(parts...)

		if perr != nil {
			err = perr
		}

		c, caught := plant.Caught(r.Plant, found)
		accept := rev.Review.Verdict == task.VerdictAccept

		switch {
		case caught:
			r.Outcome, r.Finding = plantCaught, c.ID
		case accept:
			r.Outcome, r.Why = plantMissed, "accepted"
		case err != nil:
			r.Outcome, r.Why = plantUnread, refusalReason(err)
		default:
			r.Outcome, r.Why = plantMissed, fmt.Sprintf("rejected, %d %s, none at %s", len(found), plural(len(found), "finding", "findings"),
				r.Plant.Where())
		}

	}

	now := s.Now()
	r.Decided = &now

	if err := savePlant(s, r); err != nil {
		return []string{rev.ID + ": plant: " + err.Error()}
	}

	detail := fmt.Sprintf("%s: %s at %s, by %s (%s)", r.Outcome, r.Plant.Kind, r.Plant.Where(), r.Seat, r.Model)

	switch {
	case r.Finding != "":
		detail += " in " + r.Finding
	case r.Why != "":
		detail += ": " + r.Why
	}

	if err := removePlantCopy(r.Copy); err != nil {
		detail += "; its copy stays: " + err.Error()
	} else if err := retirePlant(s, r); err != nil {
		detail += "; its record stays: " + err.Error()
	}

	s.Log(rev.Role, "review-plant", rev.ID, detail)

	return []string{fmt.Sprintf("plant in review %s %s", rev.ID, r.Outcome)}
}

// plantNote is what the author's note adds when a planted review's reject reaches the author as the reviewer wrote it (its
// findings did not split, so the plant's could not be taken out): which line of the copy was not the work's. "" for any other.
func plantNote(s *shift.Shift, rev task.Task) string {
	r, ok, err := loadPlant(s, rev.ID)
	if err != nil || !ok {
		return ""
	}

	return fmt.Sprintf(" This review read a copy of the work in which zmina planted a defect at %s (%q where the work has %q): a note "+
		"about that line is not about your work.", r.Plant.Where(), strings.TrimSpace(r.Plant.After), strings.TrimSpace(r.Plant.Before))
}

// plantRecords are the crew's plant records that are not done (open, or decided with their copy still there), in no order.
func plantRecords(s *shift.Shift) []plantRecord {
	return readPlants(s.Crew.Layout().Plants())
}

// readPlants are the plant records in dir, a crew's plants directory or its done one; a record that does not read is left out.
func readPlants(dir string) []plantRecord {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var out []plantRecord

	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".json" || name == "count.json" {
			continue
		}

		if r, ok, err := loadPlantFile(filepath.Join(dir, name), strings.TrimSuffix(name, ".json")); err == nil && ok {
			out = append(out, r)
		}
	}

	return out
}

// allPlants are every plant record of the crew whose plants directory is dir: open and done.
func allPlants(dir string) []plantRecord {
	return append(readPlants(dir), readPlants(filepath.Join(dir, "done"))...)
}

// plantSwept reports whether a plant record waits for the sweep: undecided while its review is closed or gone, or decided (its
// copy to take away, its record to move to done).
func plantSwept(s *shift.Shift, r plantRecord) bool {
	if r.Outcome != "" {
		return true
	}

	rev, err := s.Tasks.Get(r.Review)

	return err != nil || !rev.State.Active()
}

// pendingStale reports whether a plant made for a review that was not made waits for nothing any more: its task is gone, no
// longer waits for its round-1 review of that head, or the wait was given up long ago.
func pendingStale(s *shift.Shift, r plantRecord) bool {
	root, err := s.Tasks.Get(r.Of)
	if err != nil || root.Closed == nil || root.Closed.Review == nil {
		return true
	}

	return root.Closed.Review.Round != 1 || root.Closed.Review.Head != r.Head || s.Now().Sub(r.Made) > 2*reviewSeatWait
}

// plantSweep decides the plants of reviews that were closed and that the loop did not reach (a review of a task reopened by
// hand, one dropped or parked), voids those of reviews that are gone, takes away the copies of the decided ones and moves their
// records to done, and takes away the plants made for reviews that were never made.
func (a *app) plantSweep(s *shift.Shift) []string {
	var said []string

	for _, r := range plantRecords(s) {
		if !plantSwept(s, r) {
			continue
		}

		if r.Outcome != "" {
			if err := removePlantCopy(r.Copy); err != nil {
				said = append(said, r.Review+": plant copy: "+err.Error())
			} else if err := retirePlant(s, r); err != nil {
				said = append(said, r.Review+": plant record: "+err.Error())
			}

			continue
		}

		rev, err := s.Tasks.Get(r.Review)
		if err != nil {
			// The review is gone: there is no verdict to read.
			rev = task.Task{ID: r.Review, State: task.Dropped}
		}

		said = append(said, a.plantDecide(s, rev)...)
	}

	for _, r := range readPlants(filepath.Join(s.Crew.Layout().Plants(), "pending")) {
		if pendingStale(s, r) {
			dropPending(s, r)
			s.Log("", "review-plant", r.Of, "a plant made for a review that was never made is taken away")
		}
	}

	return said
}

// plantsWait reports whether any plant record waits for the sweep; it reads nothing when the crew never planted, and only the
// records of open reviews and the pending plants otherwise.
func plantsWait(s *shift.Shift) bool {
	for _, r := range plantRecords(s) {
		if plantSwept(s, r) {
			return true
		}
	}

	for _, r := range readPlants(filepath.Join(s.Crew.Layout().Plants(), "pending")) {
		if pendingStale(s, r) {
			return true
		}
	}

	return false
}
