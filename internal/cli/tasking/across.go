package tasking

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/crewline"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// farTaskRe is a task's id as a far id may write it: T-14, t14 (an address <node>/<crew> is not one).
var farTaskRe = regexp.MustCompile(`^(?i)t-?[0-9]{1,9}$`)

// closeAcross sends a close, drop or reopen of task ref.id kept on ref.node, from the calling role: only --note goes with it;
// the node there checks the caller filed it.
func (a *area) closeAcross(ref peercli.FarRef, st task.State, o taskChange) error {
	if st != task.Done && st != task.Dropped && st != task.Open {
		return fmt.Errorf("%s/%s is kept on %s: from here it is closed (done, dropped) or opened again (open), nothing else",
			ref.Node, ref.ID, ref.Node)
	}

	if o.Role != "" || o.On != "" || o.Title != "" || o.Project != "" || o.URL != "" ||
		len(o.Refs) > 0 || len(o.Unrefs) > 0 || o.Budget != "" || o.Force ||
		o.Verdict != "" || o.NoReview || o.Findings != nil || o.SetCriteria != nil || o.Check != nil || o.ClearCheck ||
		o.Handoff != "" {
		return fmt.Errorf("%s/%s is kept on %s: a close of it from here carries only --note", ref.Node, ref.ID, ref.Node)
	}

	head := string(st) + " " + ref.ID
	if o.Note != "" {
		head += ": " + o.Note
	}

	return a.FarSend(a.App, ref, "a close of it", mesh.KindTaskClose, mesh.TaskClose{TaskID: ref.ID, State: string(st), Note: o.Note}, head)
}

// taskForAnotherCrew refuses task new <crew>/<role> or <node>/<crew>/<role> for another crew's role: a task is its own crew's
// ledger's, and none is carried between crews. The role itself is reached by a line, which zmina carries to its node: the refusal
// names that send, never a dispatcher to pass the task on. Nil when arg names no other crew: a role of this crew (with its crew,
// or its node and crew, too: createTaskNew reads it as the role or its copy on that node).
func (a *area) taskForAnotherCrew(arg, asked string) error {
	if !strings.Contains(arg, "/") {
		return nil
	}

	text := txt.QuoteArg(asked)
	if strings.TrimSpace(asked) == "" {
		text = `"<text>"`
	}

	parts := strings.Split(arg, "/")

	var crewKey string

	switch len(parts) {
	case 2:
		crewKey = parts[0]
	case 3:
		crewKey = parts[1]
	default:
		return fmt.Errorf("task new %s: a role is <role>, <crew>/<role> or <node>/<crew>/<role>", arg)
	}

	if crewKey == a.CrewKey() {
		return nil
	}

	return fmt.Errorf("task new %s: a task is its own crew's ledger's, and none is carried between crews; the role is reached by "+
		"a line, which zmina carries to its node: zmina send %s %s", arg, cli.ShellWord(arg), text)
}

// taskAcrossFlags are the flags a task for a role on another node carries; any other is set on that node, where the task is made.
var taskAcrossFlags = []string{"title", "project", "repo", "worktree", "criteria", "note", "wait"}

// routePickFlags are the flags task new --route reads to pick the seat; a review's own (--of, --branch, --rereview) are not among
// them: a review is filed on the node that holds what it reviews.
var routePickFlags = []string{"route", "kind", "after"}

// taskAcross checks and queues a task for role's copy on node ("" for the node the crew file places it on, another
// one), from the calling role: the flags it may carry, its repo named as the crew there names it, then the record and the
// envelope. nil, nil when the task is not one that crosses (acrossOf): the caller refuses it as before. away is the line
// that refuses it here (PlacedAway's, or AwayCopy's for role@node).
func (a *area) taskAcross(s *shift.Shift, cmd *cobra.Command, role, node, asked, away string, n ledger.NewTask) (*peercli.AcrossLine, error) {
	x, err := crewline.AcrossOf(a.CrewKey(), s, role, node, "a task for it")

	// The owner's hand, or a role not placed here: the way it had, its dispatcher there, is said with why this one is not.
	if fr, rerr := s.Role(s.By); err != nil && (rerr != nil || !s.Crew.PlacedHere(fr)) {
		return nil, fmt.Errorf("%s; a task for it from here goes from a role of this crew placed here, as itself ($ZMINA_ROLE), "+
			"and %q is none", away, s.By)
	}

	if x == nil || err != nil {
		return nil, err
	}

	var others []string

	// With --route the routes picked the seat: the flags they read are spent on the pick, and carry nothing there.
	routed, _ := cmd.Flags().GetBool("route")

	// The command's own flags set on its line; the root's (--crew) say where it runs, not what the task is.
	cmd.LocalFlags().VisitAll(func(f *pflag.Flag) {
		if routed && slices.Contains(routePickFlags, f.Name) {
			return
		}

		if f.Changed && !slices.Contains(taskAcrossFlags, f.Name) {
			others = append(others, "--"+f.Name)
		}
	})

	if len(others) > 0 {
		return nil, fmt.Errorf("%s is placed on %s: a task for it carries only --%s; drop %s here, or set them where the task is "+
			"made, on %s (zmina task new %s … %s, run there)", role, x.Node, strings.Join(taskAcrossFlags, ", --"),
			strings.Join(others, ", "), x.Node, role, strings.Join(others, " "))
	}

	// --wait: the closure's outcome carries the answer, which this node's command is holding for.
	wait, _ := cmd.Flags().GetDuration("wait")

	p := mesh.TaskRequest{Asked: asked, Title: n.Title, Project: n.Project, Repo: n.Repo, Worktree: n.Worktree, Note: n.Note, Wait: wait > 0}
	if err := crewline.CheckTaskRequest(&p, n.Criteria); err != nil {
		return nil, fmt.Errorf("%s is placed on %s: %w", role, x.Node, err)
	}

	head := asked
	if p.Title != "" {
		head = p.Title
	}

	line, err := crewline.QueueAcross(s, x, role, mesh.KindTaskRequest, p, head, "")
	if err != nil {
		return nil, err
	}

	s.Log(x.From, "task-across", "", fmt.Sprintf("%s for %s on %s: %s", line.Rec.RequestID, role, x.Node, line.Rec.Head))

	return line, nil
}
