package execution

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

func Stream(t task.Task) string { return cmp.Or(t.Execution, t.ID) }

func Load(root string, t task.Task) (State, error) {
	j, err := Read(root, Stream(t))
	if err != nil {
		return State{}, err
	}
	if len(j.Events) == 0 && t.Execution != "" {
		return State{}, fmt.Errorf("missing execution journal for %s", t.Execution)
	}
	return j.Replay(false)
}

// A per-execution lock spans the external call. The crew lock never does.
// A crash releases this lock, leaving an unresolved start in the stream.
func Acquire(root, id string) (func(), error) {
	if !task.ValidID(id) {
		return nil, errors.New("invalid execution task")
	}
	dir := filepath.Join(root, "executions")
	if err := fsx.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, id+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("execution %s busy: %w", id, err)
	}
	return func() { _ = f.Close() }, nil
}

// Inputs resolve just the local records explicitly watched, plus the task
// and its direct works. Decisions are pinned by content and author.
type Inputs struct {
	Crew *crew.Crew
	Task func(string) (task.Task, error)
}

var watchID = regexp.MustCompile(`^[TAW]-[0-9]+$`)

func taskIntent(t task.Task) string {
	return Digest([]any{t.ID, t.Role, t.Asked, t.Brief, t.Repo, t.Branch, t.Base, t.Worktree, t.Fork, t.Title, t.Criteria, t.Refs, t.Check, t.Works, t.Project, t.URL, t.Budget})
}

func (in Inputs) pin(t task.Task, id string) (string, error) {
	if id == Stream(t) {
		return taskIntent(t), nil
	}
	if !watchID.MatchString(id) {
		return "", fmt.Errorf("use a local task, work or decision ID, got %q", id)
	}
	switch id[0] {
	case 'T':
		dep, err := in.Task(id)
		if err != nil {
			return "", err
		}
		return Digest([]any{taskIntent(dep), dep.State, dep.Note, dep.Closed, dep.Reached, dep.Result}), nil
	case 'W':
		w, err := (&work.Store{Dir: in.Crew.Layout().Works()}).Get(id)
		if err != nil {
			return "", err
		}
		var wait any
		if x := w.Wait; x != nil {
			wait = []any{x.On, x.What, x.Until, x.Every, x.Since}
		}
		return Digest([]any{w.ID, w.Title, w.Why, w.DoneWhen, w.Parents, w.Delivery, w.Closed, w.Out, w.Budget, w.State.Open(), wait, w.Acceptance, w.AcceptanceTurn, w.PriorOut, w.Retract, w.Project, w.Review}), nil
	default:
		a, err := (&asks.Store{Dir: in.Crew.Layout().Asks()}).Get(id)
		if err != nil {
			return "", err
		}
		return Digest([]any{a.ID, a.Text, a.State, a.Rec, a.Answer, a.ClosedBy, a.Action, a.Options, a.Task, a.Work}), nil
	}
}

func (in Inputs) Capture(t task.Task, cursor, next string, watch []string) (*Checkpoint, error) {
	cp := &Checkpoint{Cursor: cursor, Next: next, Pins: map[string]string{}}
	for _, id := range append(slices.Clone(watch), Stream(t)) {
		v, err := in.pin(t, id)
		if err != nil {
			return nil, fmt.Errorf("pin %s: %w", id, err)
		}
		cp.Pins[id] = v
	}
	for _, id := range t.Works {
		if work.ValidID(id) {
			v, err := in.pin(t, id)
			if err != nil {
				return nil, err
			}
			cp.Pins[id] = v
		}
	}
	if t.Checkpoint != nil {
		cp.Handoff = t.Checkpoint.Revision
		if _, err := record.Load(in.Crew.StateDir(), "checkpoint", cmp.Or(t.Checkpoint.Task, t.ID), cp.Handoff); err != nil {
			return nil, err
		}
	}
	return cp, nil
}

func (in Inputs) Stale(t task.Task, st State) []string {
	var out []string
	if k := st.Uncertain(); k != "" {
		out = append(out, "unknown outcome of "+k)
	}
	cp := st.Checkpoint
	if cp == nil {
		return out
	}
	for _, id := range slices.Sorted(maps.Keys(cp.Pins)) {
		v, err := in.pin(t, id)
		if err != nil {
			out = append(out, id+" unreadable: "+err.Error())
			continue
		}
		if cp.Pins[id] != v {
			out = append(out, id+" changed")
		}
	}
	if cp.Handoff != "" || t.Checkpoint != nil {
		if t.Checkpoint == nil || cp.Handoff != t.Checkpoint.Revision {
			out = append(out, "handoff changed")
		} else if _, err := record.Load(in.Crew.StateDir(), "checkpoint", cmp.Or(t.Checkpoint.Task, t.ID), cp.Handoff); err != nil {
			out = append(out, "saved handoff unavailable")
		}
	}
	return out
}

func (in Inputs) Check(t task.Task, st State) error {
	if stale := in.Stale(t, st); len(stale) > 0 {
		return fmt.Errorf("%s execution needs review: %s (zmina execution resume %s)", t.ID, strings.Join(stale, ", "), t.ID)
	}
	return nil
}
