package cmd

import (
	"errors"
	"fmt"
	"path/filepath"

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
// read or does not split never holds the verdict back: the event says so and the loop goes on. It says what it parked, one line.
func (a *app) parkMinors(s *shift.Shift, root, rev task.Task) []string {
	found, err := a.reviewFindings(s, rev)

	switch {
	case errors.Is(err, findings.ErrNone):
		return nil
	case err != nil:
		s.Log(rev.Role, "review-minors", rev.ID, "not read, nothing parked: "+refusalReason(err))

		return nil
	}

	minors := findings.Minors(found)

	// A review whose minors are filed is marked, so that a retry of the accept (its telling failed) files nothing again, even when
	// the item was taken meanwhile.
	key := "review-minors/" + rev.ID
	if len(minors) == 0 || s.State.RecordNotified[key] {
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

	it, added, err := laterStore(s.Crew).Append(later.Item{Text: minorsTitle + base, Key: minorsKey(s.Crew, root), By: "zmina"}, lines, s.Now())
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
