package tasking

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/findings"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
)

// minorsTitle heads the one item of the parked list that keeps the minor findings of the accepted reviews of a repository.
const minorsTitle = "Minor review findings: "

// minorsKey is the key of the parked item that keeps the minor findings of the reviews of root's repository (later.Item.Key): the
// repository's resolved path, so two repositories with one base name have an item each.
func minorsKey(c *crew.Crew, root task.Task) string {
	return "review-minors:" + crew.ResolvePath(c.Dir, root.Repo)
}

// parkMinors keeps the minor findings of review rev, which accepted root, in the parked list, one open item for the repository
// of root (later.Store.Append): each is a line, the reviewed task, the place the finding names and what it says. It files each
// review's minors once (the state remembers it), and files nothing when the review has no F line marked minor. A result that does not
// read or does not split never holds the verdict back: the event says so and the loop goes on. An accept that says it deferred
// minors, with no F line marked minor to park, says so too (minorsNamed). It says what it parked, one line.
func (a *area) parkMinors(s *shift.Shift, root, rev task.Task) []string {
	minors, said, err := a.acceptMinors(s, rev)
	if err != nil {
		s.Log(rev.Role, "review-minors", rev.ID, "not read, nothing parked: "+cli.RefusalReason(err))

		return nil
	}

	if len(minors) == 0 {
		a.minorsNamed(s, rev, said)

		return nil
	}

	// A review whose minors are filed is marked, so that a retry of the accept (its telling failed) files nothing again, even when
	// the item was taken meanwhile.
	key := "review-minors/" + rev.ID
	if s.State.RecordNotified[key] {
		return nil
	}

	s.MarkNoted(key)

	lines := make([]string, 0, len(minors))
	for _, m := range minors {
		lines = append(lines, m.Line(root.ID))
	}

	base := "no repository"
	if root.Repo != "" {
		base = filepath.Base(crew.ResolvePath(s.Crew.Dir, root.Repo))
	}

	it, added, err := cli.LaterStore(s.Crew).Append(later.Item{Text: minorsTitle + base, Key: minorsKey(s.Crew, root), By: "zmina"}, lines, s.Now())
	if err != nil {
		s.Log(rev.Role, "review-minors", rev.ID, fmt.Sprintf("%d minor %s not parked: %s", len(minors), txt.Plural(len(minors), "finding", "findings"), err))

		return nil
	}

	if added == 0 {
		s.Log(rev.Role, "review-minors", rev.ID, fmt.Sprintf("minor findings of %s are in %s (%s) already", root.ID, it.ID, base))

		return nil
	}

	parked := fmt.Sprintf("%d minor %s of %s parked in %s", added, txt.Plural(added, "finding", "findings"), root.ID, it.ID)
	s.Log(rev.Role, "review-minors", rev.ID, parked+" ("+base+")")

	return []string{parked + " (zmina later ls --full)"}
}

// acceptMinors is the minor findings of review rev's accept, read from its result's sections, else from its note; a result with
// none gives the note's. said is every text the review wrote, for minorsNamed. The error is the review's text that does not read or
// does not split; a review with no F line at all is none, no error.
func (a *area) acceptMinors(s *shift.Shift, rev task.Task) (minors []findings.Minor, said []string, err error) {
	said, err = a.reviewParts(s, rev)
	if err != nil {
		return nil, nil, err
	}

	if minors, err = splitMinors(said); err != nil {
		return nil, said, err
	}

	if note := noteAfterResult(rev); len(minors) == 0 && note != nil {
		said = append(said, note...)

		if minors, err = splitMinors(note); err != nil {
			return nil, said, err
		}
	}

	return minors, said, nil
}

// splitMinors is the minor findings of the F lines in parts; none for parts with no F line at all.
func splitMinors(parts []string) ([]findings.Minor, error) {
	found, err := findings.Split(parts...)

	switch {
	case errors.Is(err, findings.ErrNone):
		return nil, nil
	case err != nil:
		return nil, err
	}

	return findings.Minors(found), nil
}

// noteAfterResult is the note review rev was closed with when it gave a result too (reviewParts reads the result then), else none.
func noteAfterResult(rev task.Task) []string {
	if rev.Result == nil || rev.Closed == nil || strings.TrimSpace(rev.Closed.Note) == "" {
		return nil
	}

	return []string{rev.Closed.Note}
}

// minorsNamed is for an accept with no minor finding to park, whose text says it deferred some (findings.NamesMinors: "1 minor
// deferred"): the reviewer wrote them in no form zmina reads, so nothing was parked. The event `review-minors` says so, and one
// line on stderr tells the reviewer who closed the review the form. Once for each review: a retry of the accept says nothing again.
func (a *area) minorsNamed(s *shift.Shift, rev task.Task, said []string) {
	key := "review-minors-named/" + rev.ID
	if s.State.RecordNotified[key] || !findings.NamesMinors(said...) {
		return
	}

	s.MarkNoted(key)
	s.Log(rev.Role, "review-minors", rev.ID, "minors named but not in F-line form, nothing parked")
	fmt.Fprintf(a.Err, "zmina: review %s: the accept names minor findings, but none is a line in the form %s, so nothing was parked; "+
		"write each as such a line, one per line, in the note or the result\n", rev.ID, findings.MinorForm)
}
