package review

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/plant"
	"github.com/iamnikolie/zmina/internal/route"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// The outcomes of a planted review.
const (
	// PlantCaught: a finding of the reject names the plant.
	PlantCaught = "caught"
	// PlantMissed: the review accepted, or rejected with no finding that names it.
	PlantMissed = "missed"
	// PlantUnread: the reject's findings did not split, so whether one names it is not known.
	PlantUnread = "unread"
	// PlantVoid: the review ended with no verdict (dropped, parked, closed by force): it scores nothing.
	PlantVoid = "void"
)

// PlantRecord is one planted review, kept in the crew's plants directory and not on the task, so that the review's own task show
// says nothing of it: which review of which task, the seat and its model, the copy it reads, the defect, and once the review is
// closed what became of it.
type PlantRecord struct {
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

// PlantCount is how many round-1 reviews zmina has made while the plant was on, and the window of the last one planted (nil:
// none yet): what decides the next draw (plant.Due).
type PlantCount struct {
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

// PlantPendingPath is where a plant made for the round-1 review of task of waits until the review is made.
func PlantPendingPath(s *shift.Shift, of string) string {
	return filepath.Join(s.Crew.Layout().Plants(), "pending", of+".json")
}

func plantCountPath(s *shift.Shift) string {
	return filepath.Join(s.Crew.Layout().Plants(), "count.json")
}

// LoadPlant is the plant record of review, open or done; ok is false when the review was not planted.
func LoadPlant(s *shift.Shift, review string) (r PlantRecord, ok bool, err error) {
	r, ok, err = LoadPlantFile(plantRecordPath(s, review), review)
	if ok || err != nil {
		return r, ok, err
	}

	return LoadPlantFile(plantDonePath(s, review), review)
}

// LoadPlantFile is LoadPlant from the record's path.
func LoadPlantFile(path, review string) (r PlantRecord, ok bool, err error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return PlantRecord{}, false, nil
	}

	if err != nil {
		return PlantRecord{}, false, err
	}

	if err := json.Unmarshal(raw, &r); err != nil {
		return PlantRecord{}, false, fmt.Errorf("plant record of %s: %w", review, err)
	}

	return r, true, nil
}

// SavePlantJSON writes v as indented JSON at path, making its directory.
func SavePlantJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}

	if err := fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	return fsx.WriteFile(path, append(raw, '\n'), 0o600)
}

// SavePlant writes the record of a planted review where its review is looked for (PlantRecord).
func SavePlant(s *shift.Shift, r PlantRecord) error {
	return SavePlantJSON(plantRecordPath(s, r.Review), r)
}

// RetirePlant moves the record of a decided plant whose copy is gone to plants/done.
func RetirePlant(s *shift.Shift, r PlantRecord) error {
	if err := SavePlantJSON(plantDonePath(s, r.Review), r); err != nil {
		return err
	}

	return os.Remove(plantRecordPath(s, r.Review))
}

// LoadPlantCount is the plant's count; zero when none is kept yet.
func LoadPlantCount(s *shift.Shift) (PlantCount, error) {
	var c PlantCount

	raw, err := os.ReadFile(plantCountPath(s))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}

	if err != nil {
		return c, err
	}

	return c, json.Unmarshal(raw, &c)
}

// PlantReady is a round-1 review about to be made while the plant is on: N is its number in the count, and Rec its plant when
// the draw planted it, its copy made at the path the review's text names (nil: the review reads the work). Nothing is counted
// until the review is made (Done).
type PlantReady struct {
	Count     PlantCount
	N, Window int
	Rec       *PlantRecord
}

// PlantCopyPath is where a review copy of root's work is made: under the crew's worktrees, in a directory of its own named by
// key, with the base name of root's worktree, so that the path reads as the work's and names no review.
func PlantCopyPath(s *shift.Shift, root task.Task, key string) string {
	return filepath.Join(s.Crew.Layout().Worktrees(), ".review", key, filepath.Base(root.Worktree))
}

// RemovePlantCopy takes review copy dir away, and the directory of its own it was made in.
func RemovePlantCopy(dir string) error {
	if err := worktree.RemoveCopy(dir); err != nil {
		return err
	}

	if err := os.Remove(filepath.Dir(dir)); err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTEMPTY) {
		return err
	}

	return nil
}

// DropPending takes away a plant that waited for a review that was not made, and its copy.
func DropPending(s *shift.Shift, r PlantRecord) {
	_ = RemovePlantCopy(r.Copy)
	_ = os.Remove(PlantPendingPath(s, r.Of))
}

// MakePlantCopy makes the review copy of root's head at dst and plants p in it; it returns the copy's head.
func MakePlantCopy(root task.Task, dst, head string, p plant.Plant) (string, error) {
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

// Copy is the review copy the text of the review names for the work; zero without a plant.
func (r *PlantReady) Copy() Copy {
	if r == nil || r.Rec == nil {
		return Copy{}
	}

	return Copy{Dir: r.Rec.Copy, Head: r.Rec.Planted}
}

// Done counts review t once it is made, and records its plant: the review's own record replaces the pending one. A review that
// was not made counts nothing, and its plant waits for the next try. A record that cannot be saved is logged and told to the
// dispatcher once: the review reads a planted copy that nothing will score or take away.
func (r *PlantReady) Done(s *shift.Shift, root, t task.Task) {
	if r == nil || t.ID == "" {
		return
	}

	r.Count.Seen = r.N

	if r.Rec != nil {
		r.Rec.Review, r.Rec.Seat = t.ID, t.Role
		r.Rec.Model, r.Rec.Family = seatModel(s, t.Role)

		if err := SavePlant(s, *r.Rec); err != nil {
			s.Log("", "review-plant", root.ID, "the plant of "+t.ID+" is not recorded: "+err.Error())
			_, _ = s.NoteOnce("plant-unsaved/"+t.ID, "zmina", fmt.Sprintf("review %s of %s reads a review copy with a planted defect at "+
				"%s, and its record is not saved (%v): the plant's finding will reach the author; remove %s when the review is closed",
				t.ID, root.ID, r.Rec.Plant.Where(), err, r.Rec.Copy), false)
		} else {
			_ = os.Remove(PlantPendingPath(s, root.ID))
		}

		r.Count.Window = &r.Window
	}

	if err := SavePlantJSON(plantCountPath(s), r.Count); err != nil {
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

// PlantOnly is why a reject whose only finding named the plant passes: nothing is left to verify, and the work passes as one whose
// every finding was held back.
const PlantOnly = "its only finding named the defect zmina planted in the copy it read"

// PlantFilter takes out of found the finding that is surely the plant's of review rev (plant.Catch's Tight), so that neither the
// verifier nor the author reads it; planted says rev is a planted review. A finding that only comes near the plant goes to
// verify like any: the verifier checks it against the work, where the plant is not.
func PlantFilter(s *shift.Shift, rev task.Task, found []task.Finding) (rest []task.Finding, planted bool) {
	r, ok, err := LoadPlant(s, rev.ID)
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

// PlantNote is what the author's note adds when a planted review's reject reaches the author as the reviewer wrote it (its
// findings did not split, so the plant's could not be taken out): which line of the copy was not the work's. "" for any other.
func PlantNote(s *shift.Shift, rev task.Task) string {
	r, ok, err := LoadPlant(s, rev.ID)
	if err != nil || !ok {
		return ""
	}

	return fmt.Sprintf(" This review read a copy of the work in which zmina planted a defect at %s (%q where the work has %q): a note "+
		"about that line is not about your work.", r.Plant.Where(), strings.TrimSpace(r.Plant.After), strings.TrimSpace(r.Plant.Before))
}

// PlantRecords are the crew's plant records that are not done (open, or decided with their copy still there), in no order.
func PlantRecords(s *shift.Shift) []PlantRecord {
	return ReadPlants(s.Crew.Layout().Plants())
}

// ReadPlants are the plant records in dir, a crew's plants directory or its done one; a record that does not read is left out.
func ReadPlants(dir string) []PlantRecord {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var out []PlantRecord

	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".json" || name == "count.json" {
			continue
		}

		if r, ok, err := LoadPlantFile(filepath.Join(dir, name), strings.TrimSuffix(name, ".json")); err == nil && ok {
			out = append(out, r)
		}
	}

	return out
}

// AllPlants are every plant record of the crew whose plants directory is dir: open and done.
func AllPlants(dir string) []PlantRecord {
	return append(ReadPlants(dir), ReadPlants(filepath.Join(dir, "done"))...)
}

// PlantSwept reports whether a plant record waits for the sweep: undecided while its review is closed or gone, or decided (its
// copy to take away, its record to move to done).
func PlantSwept(s *shift.Shift, r PlantRecord) bool {
	if r.Outcome != "" {
		return true
	}

	rev, err := s.Tasks.Get(r.Review)

	return err != nil || !rev.State.Active()
}

// PendingStale reports whether a plant made for a review that was not made waits for nothing any more: its task is gone, no
// longer waits for its round-1 review of that head, or the wait was given up long ago.
func PendingStale(s *shift.Shift, r PlantRecord) bool {
	root, err := s.Tasks.Get(r.Of)
	if err != nil || root.Closed == nil || root.Closed.Review == nil {
		return true
	}

	return root.Closed.Review.Round != 1 || root.Closed.Review.Head != r.Head || s.Now().Sub(r.Made) > 2*reviewSeatWait
}

// PlantsWait reports whether any plant record waits for the sweep; it reads nothing when the crew never planted, and only the
// records of open reviews and the pending plants otherwise.
func PlantsWait(s *shift.Shift) bool {
	for _, r := range PlantRecords(s) {
		if PlantSwept(s, r) {
			return true
		}
	}

	for _, r := range ReadPlants(filepath.Join(s.Crew.Layout().Plants(), "pending")) {
		if PendingStale(s, r) {
			return true
		}
	}

	return false
}
