package move

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/mesh"
)

// CallOf is the call a terminal request of a move step makes of this node itself, by hand.
func CallOf(req mesh.TerminalRequest) mesh.MoveCall {
	return mesh.MoveCall{Crew: req.Crew, Role: req.Role, Action: req.Action, Move: req.Move, Base: req.Base, Force: req.Force,
		Payload: req.Payload, By: "hand"}
}

// CompareFacts is the preflight of a move: what the two ends say of themselves, each mismatch a refusal that names the field. Nothing is
// trusted that was not asked of both nodes.
func CompareFacts(role, target string, src, dst Facts, force bool) error {
	switch {
	case !src.Spread:
		return errors.New("the crew file declares no nodes: on " + src.Node + ": there is nowhere to move a role to")
	case !src.Known:
		return fmt.Errorf("no role %q in the crew file on %s", role, src.Node)
	case src.Moving != "":
		return fmt.Errorf("%s already has a move open on %s (%s): zmina seat move %s %s --resume %s finishes it, --abort %s calls it off",
			role, src.Node, src.Moving, role, target, src.Moving, src.Moving)
	case !PlacedOn(src, src.Node):
		return fmt.Errorf("placed: the file on %s places %s on %s, not on %s: a move starts where the role runs", src.Node, role, PlacesSaid(src), src.Node)
	case PlacedOn(src, target):
		return fmt.Errorf("placed: the file on %s places a copy of %s on %s already", src.Node, role, target)
	case !dst.Spread:
		return fmt.Errorf("nodes: the crew file on %s declares no nodes:: zmina crew push %s", dst.Node, dst.Node)
	case !dst.Listed:
		return fmt.Errorf("nodes: the crew file on %s does not list %s", dst.Node, dst.Node)
	case !dst.Known:
		return fmt.Errorf("no role %q in the crew file on %s", role, dst.Node)
	case src.Sum != dst.Sum:
		return fmt.Errorf("crew file differs: %s holds %s, %s holds %s: zmina crew push %s, then move", src.Node, short12(src.Sum), dst.Node,
			short12(dst.Sum), dst.Node)
	case !PlacedOn(dst, src.Node) || PlacedOn(dst, dst.Node):
		return fmt.Errorf("placed: the file on %s places %s on %s", dst.Node, role, PlacesSaid(dst))
	case dst.Moving != "":
		return fmt.Errorf("%s has a move open on %s (%s)", role, dst.Node, dst.Moving)
	case dst.Taking != "":
		return fmt.Errorf("%s holds a take of %s (%s) that was not finished: zmina seat move %s %s --abort %s takes away what it made", dst.Node, role, dst.Taking,
			role, src.Node, dst.Taking)
	case src.Dir != dst.Dir:
		return fmt.Errorf("crew dir differs: %s on %s, %s on %s (a crew's directory is the same place on both nodes)", src.Dir, src.Node, dst.Dir, dst.Node)
	case src.Namespace != dst.Namespace:
		return fmt.Errorf("namespace differs: %s on %s, %s on %s", src.Namespace, src.Node, dst.Namespace, dst.Node)
	}

	for _, sr := range src.Repos {
		i := slices.IndexFunc(dst.Repos, func(d RepoFact) bool { return d.Top == sr.Top })

		switch {
		case !sr.Found:
			return fmt.Errorf("repo %s is no repository's top level on %s", sr.Top, src.Node)
		case sr.Origin == "":
			return fmt.Errorf("repo %s has no origin on %s: a move carries a branch by origin (git remote add origin <url>)", sr.Top, src.Node)
		case i < 0 || !dst.Repos[i].Found:
			return fmt.Errorf("repo %s is no repository's top level on %s (a crew's repositories are at the same place on both nodes)", sr.Top, dst.Node)
		case dst.Repos[i].Origin != sr.Origin:
			return fmt.Errorf("repo %s: origin differs: %s on %s, %s on %s", sr.Top, sr.Origin, src.Node, orNone(dst.Repos[i].Origin), dst.Node)
		case dst.Repos[i].Push != sr.Push:
			return fmt.Errorf("repo %s: the URL pushes to origin go to differs (a pushurl, or a url rewrite): %s on %s, %s on %s", sr.Top, orNone(sr.Push),
				src.Node, orNone(dst.Repos[i].Push), dst.Node)
		}
	}

	// What cannot travel at all is refused whatever --force says: it drops the queue and leaves a directory's work, it cannot make a merge in
	// progress or a nested repository into files.
	if len(src.Unfit) > 0 {
		return fmt.Errorf("%s holds work a move cannot carry: %s", role, strings.Join(src.Unfit, "; "))
	}

	if !force {
		switch {
		case src.Queued > 0:
			return fmt.Errorf("%s has %d queued lines that a move does not carry: let them be delivered first, or --force drops them and tells "+
				"the dispatcher which", role, src.Queued)
		case len(src.Dirty) > 0:
			return fmt.Errorf("%s holds uncommitted work that a move does not carry: %s; commit it, or --force leaves it where it is", role,
				strings.Join(src.Dirty, ", "))
		}
	}

	return nil
}

// CheckBundle is what the owner asks of the work the source hands over, against what its own preflight recorded of the source: the
// move, the role, the nodes and the file it was made from are this move's; each task is one the source said it holds, each repository
// one that was compared on both nodes; and the crew's directory and namespace are the ones compared. A move trusts the source for the
// content of the work (its texts, its checkpoint, the commits), not for which tasks and repositories it speaks of. A record the owner made
// again after it was lost (not Recorded) is checked for the first four only.
func CheckBundle(d Drive, b Bundle) error {
	switch {
	case b.Move != d.ID:
		return fmt.Errorf("the work is of move %s, not %s", b.Move, d.ID)
	case b.Role != d.Role:
		return fmt.Errorf("the work is of role %s, not %s", b.Role, d.Role)
	case b.From != d.From || b.To != d.To:
		return fmt.Errorf("the work goes from %s to %s, not from %s to %s", b.From, b.To, d.From, d.To)
	case d.Base != "" && b.Base != d.Base:
		return fmt.Errorf("the work was made from the crew file %s, not the one the move began with (%s)", short12(b.Base), short12(d.Base))
	case !d.Recorded:
		return nil
	case b.Dir != d.Dir || b.Namespace != d.Namespace:
		return fmt.Errorf("the work names the crew directory %s and namespace %s, not the ones compared (%s, %s)", b.Dir, b.Namespace, d.Dir, d.Namespace)
	}

	for _, t := range b.Tasks {
		switch {
		case !slices.Contains(d.Holds, t.ID):
			return fmt.Errorf("%s handed over %s, which it did not say it holds (%s)", d.From, t.ID, orNone(strings.Join(d.Holds, ", ")))
		case t.Repo != "" && !slices.Contains(d.Repos, t.Repo):
			return fmt.Errorf("%s names the repository %s, which was not among the ones compared on both nodes (%s)", t.ID, t.Repo,
				orNone(strings.Join(d.Repos, ", ")))
		}
	}

	return nil
}

// CheckTaken is what the owner asks of the answer of the node that took the work: it is the receipt of this move and role at that node,
// and names the tasks the bundle carried, none other.
func CheckTaken(b Bundle, ta TakeAnswer, target string) error {
	switch {
	case ta.Move != b.Move || ta.Role != b.Role:
		return fmt.Errorf("it is the receipt of move %s of %s, not of %s of %s", ta.Move, ta.Role, b.Move, b.Role)
	case ta.Node != target:
		return fmt.Errorf("it is from %s, not %s", ta.Node, target)
	case len(ta.Tasks) != len(b.Tasks):
		return fmt.Errorf("it took %d tasks of the %d the bundle carried", len(ta.Tasks), len(b.Tasks))
	}

	for _, t := range ta.Tasks {
		if !slices.ContainsFunc(b.Tasks, func(bt BTask) bool { return bt.ID == t.From }) || !ValidTask(t.To) {
			return fmt.Errorf("it took %s as %s", t.From, t.To)
		}
	}

	return nil
}

// PlacedOn is whether what a node says of itself places a copy of the role on node: one of its places, or, from a node that says only
// one, that one.
func PlacedOn(f Facts, node string) bool {
	if len(f.Places) > 0 {
		return slices.Contains(f.Places, node)
	}

	return f.Placed == node
}

// PlacesSaid is where a node says the role runs, for a refusal.
func PlacesSaid(f Facts) string {
	if len(f.Places) > 0 {
		return strings.Join(f.Places, ", ")
	}

	return f.Placed
}

// Rotate is the list started at the turn-th element, round.
func Rotate[T any](list []T, turn int) []T {
	if len(list) < 2 {
		return list
	}

	i := turn % len(list)

	return append(append([]T(nil), list[i:]...), list[:i]...)
}

func short12(sum string) string {
	if len(sum) > 12 {
		return sum[:12]
	}

	return sum
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}

	return s
}
