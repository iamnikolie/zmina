package tasking

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/findings"
	"github.com/iamnikolie/zmina/internal/plant"
	"github.com/iamnikolie/zmina/internal/review"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/worktree"
)

// PlantDraw is auto_review's plant's random draw: PlantDraw(k) is in [0, k). Tests set it.
var PlantDraw = rand.IntN

// PlantCopyKey names the directory a review copy is made in: random, so that the path says nothing of the review. Tests set it.
var PlantCopyKey = func() string { return fmt.Sprintf("%08x", rand.Uint32()) }

// plantPrepare readies the count for a round-1 review of root that is about to be made and, when the draw plants this one, makes
// its review copy with the defect in it. A plant made for a review that could not be made waits in plants/pending and is taken
// again by the next try, with no new draw and no new copy. nil: the plant is off or this is no round-1 review. A ready with no
// Rec: no plant (not drawn, nothing in the change to plant in, or a step that failed, which is logged and leaves the window
// open); the review then reads the work itself.
func (a *area) plantPrepare(s *shift.Shift, root task.Task, round int) *review.PlantReady {
	every := s.Crew.AutoReviewPlant()
	if every == 0 || round != 1 || root.Closed == nil || root.Closed.Review == nil || !isDir(root.Worktree) {
		return nil
	}

	head := root.Closed.Review.Head
	if !worktree.IsSHA(head) || root.Base == "" {
		return nil
	}

	count, err := review.LoadPlantCount(s)
	if err != nil {
		s.Log("", "review-plant", root.ID, "no plant: the count does not read: "+err.Error())

		return nil
	}

	n := count.Seen + 1
	window := plant.Window(n, every)
	taken := count.Window != nil && *count.Window == window
	ready := &review.PlantReady{Count: count, N: n, Window: window}

	if r, ok, _ := review.LoadPlantFile(review.PlantPendingPath(s, root.ID), root.ID); ok {
		if r.Head == head && !taken && worktree.IsCopy(r.Copy) == nil {
			ready.Rec = &r

			return ready
		}

		review.DropPending(s, r)
	}

	if !plant.Due(n, every, taken, PlantDraw) {
		return ready
	}

	diff, err := worktree.Diff(root.Worktree, root.Base, head)
	if err != nil {
		s.Log("", "review-plant", root.ID, "no plant: the change does not read: "+err.Error())

		return ready
	}

	p, ok := plant.Pick(plant.Added(diff), PlantDraw)
	if !ok {
		return ready
	}

	dst := review.PlantCopyPath(s, root, PlantCopyKey())

	planted, err := review.MakePlantCopy(root, dst, head, p)
	if err == nil {
		r := review.PlantRecord{Of: root.ID, Round: round, Copy: dst, Head: head, Planted: planted, Plant: p, Made: s.Now()}
		if err = review.SavePlantJSON(review.PlantPendingPath(s, root.ID), r); err == nil {
			ready.Rec = &r

			return ready
		}
	}

	_ = review.RemovePlantCopy(dst)

	s.Log("", "review-plant", root.ID, "no plant: "+err.Error())

	return ready
}

// plantDecide records what became of the plant of review rev once the review is closed (caught, missed, unread, or void when
// it ended with no verdict) and takes its copy away; an accept's findings are read too, a minor one may name the plant. A review that is not planted, still open, or
// decided already: nothing.
func (a *area) plantDecide(s *shift.Shift, rev task.Task) []string {
	r, ok, err := review.LoadPlant(s, rev.ID)
	if err != nil || !ok || r.Outcome != "" || rev.State.Active() {
		return nil
	}

	if rev.Review == nil || rev.Review.Verdict == "" {
		r.Outcome, r.Why = review.PlantVoid, "closed with no verdict ("+string(rev.State)+")"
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
			r.Outcome, r.Finding = review.PlantCaught, c.ID
		case accept:
			r.Outcome, r.Why = review.PlantMissed, "accepted"
		case err != nil:
			r.Outcome, r.Why = review.PlantUnread, cli.RefusalReason(err)
		default:
			r.Outcome, r.Why = review.PlantMissed, fmt.Sprintf("rejected, %d %s, none at %s", len(found), txt.Plural(len(found), "finding", "findings"),
				r.Plant.Where())
		}

	}

	now := s.Now()
	r.Decided = &now

	if err := review.SavePlant(s, r); err != nil {
		return []string{rev.ID + ": plant: " + err.Error()}
	}

	detail := fmt.Sprintf("%s: %s at %s, by %s (%s)", r.Outcome, r.Plant.Kind, r.Plant.Where(), r.Seat, r.Model)

	switch {
	case r.Finding != "":
		detail += " in " + r.Finding
	case r.Why != "":
		detail += ": " + r.Why
	}

	if err := review.RemovePlantCopy(r.Copy); err != nil {
		detail += "; its copy stays: " + err.Error()
	} else if err := review.RetirePlant(s, r); err != nil {
		detail += "; its record stays: " + err.Error()
	}

	s.Log(rev.Role, "review-plant", rev.ID, detail)

	return []string{fmt.Sprintf("plant in review %s %s", rev.ID, r.Outcome)}
}

// plantSweep decides the plants of reviews that were closed and that the loop did not reach (a review of a task reopened by
// hand, one dropped or parked), voids those of reviews that are gone, takes away the copies of the decided ones and moves their
// records to done, and takes away the plants made for reviews that were never made.
func (a *area) plantSweep(s *shift.Shift) []string {
	var said []string

	for _, r := range review.PlantRecords(s) {
		if !review.PlantSwept(s, r) {
			continue
		}

		if r.Outcome != "" {
			if err := review.RemovePlantCopy(r.Copy); err != nil {
				said = append(said, r.Review+": plant copy: "+err.Error())
			} else if err := review.RetirePlant(s, r); err != nil {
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

	for _, r := range review.ReadPlants(filepath.Join(s.Crew.Layout().Plants(), "pending")) {
		if review.PendingStale(s, r) {
			review.DropPending(s, r)
			s.Log("", "review-plant", r.Of, "a plant made for a review that was never made is taken away")
		}
	}

	return said
}
