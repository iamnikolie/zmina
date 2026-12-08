package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"time"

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

func plantRecordPath(s *shift.Shift, review string) string {
	return filepath.Join(s.Crew.Layout().Plants(), review+".json")
}

func plantCountPath(s *shift.Shift) string {
	return filepath.Join(s.Crew.Layout().Plants(), "count.json")
}

// loadPlant is the plant record of review; ok is false when the review was not planted.
func loadPlant(s *shift.Shift, review string) (r plantRecord, ok bool, err error) {
	raw, err := os.ReadFile(plantRecordPath(s, review))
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

// plantReady is a plant made ready for a review that is not made yet: its copy is at a temporary path until the review has its id.
type plantReady struct {
	tmp    string
	rec    plantRecord
	count  plantCount
	window int
}

// plantCopyPath is where the review copy of review id reads from: in the crew's worktrees, named as a task's worktree is.
func plantCopyPath(s *shift.Shift, root task.Task, id string) string {
	return filepath.Join(s.Crew.Layout().Worktrees(), filepath.Base(root.Repo)+"-"+id)
}

// plantPrepare counts a round-1 review of root that is about to be made and, when the draw plants this one, makes its review
// copy with the defect in it. nil: no plant (off, a later round, not drawn, nothing in the change to plant in, or a step that
// failed, which is logged and leaves the window open); the review then reads the work itself.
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

	count.Seen = n
	if err := savePlantJSON(plantCountPath(s), count); err != nil {
		s.Log("", "review-plant", root.ID, "no plant: the count is not saved: "+err.Error())

		return nil
	}

	if !plant.Due(n, every, taken, plantDraw) {
		return nil
	}

	diff, err := worktree.Diff(root.Worktree, root.Base, head)
	if err != nil {
		s.Log("", "review-plant", root.ID, "no plant: the change does not read: "+err.Error())

		return nil
	}

	p, ok := plant.Pick(plant.Added(diff), plantDraw)
	if !ok {
		return nil
	}

	tmp := filepath.Join(s.Crew.Layout().Worktrees(), ".plant-"+root.ID)

	planted, err := makePlantCopy(root, tmp, head, p)
	if err != nil {
		_ = worktree.RemoveCopy(tmp)

		s.Log("", "review-plant", root.ID, "no plant: "+err.Error())

		return nil
	}

	return &plantReady{tmp: tmp, count: count, window: window, rec: plantRecord{Of: root.ID, Round: round, Head: head, Planted: planted,
		Plant: p, Made: s.Now()}}
}

// makePlantCopy makes the review copy of root's head at dst and plants p in it; it returns the copy's head.
func makePlantCopy(root task.Task, dst, head string, p plant.Plant) (string, error) {
	// A copy a crash left at the temporary path is made again.
	if err := worktree.RemoveCopy(dst); err != nil {
		return "", err
	}

	if err := worktree.MakeCopy(root.Worktree, dst, head, root.Base); err != nil {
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

// copyFor is the path the text of the review names for the work, given the review's id; nil without a plant.
func (r *plantReady) copyFor(s *shift.Shift, root task.Task) func(id string) string {
	if r == nil {
		return nil
	}

	return func(id string) string { return plantCopyPath(s, root, id) }
}

// done puts the copy where the review's text says and records the plant for review t; a review that was not made takes the
// copy away. A failure is logged: the review stands, unplanted in the scores.
func (r *plantReady) done(s *shift.Shift, root, t task.Task) {
	if r == nil {
		return
	}

	if t.ID == "" {
		_ = worktree.RemoveCopy(r.tmp)

		return
	}

	r.rec.Review, r.rec.Seat, r.rec.Copy = t.ID, t.Role, plantCopyPath(s, root, t.ID)
	r.rec.Model, r.rec.Family = seatModel(s, t.Role)

	err := os.Rename(r.tmp, r.rec.Copy)
	if err == nil {
		err = savePlant(s, r.rec)
	}

	if err == nil {
		r.count.Window = &r.window
		err = savePlantJSON(plantCountPath(s), r.count)
	}

	if err != nil {
		s.Log("", "review-plant", root.ID, "no plant: "+err.Error())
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
