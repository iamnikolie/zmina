package crew

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// defaultPauseAfter is how many of a scout's tasks closed with nothing in a row pause it.
const defaultPauseAfter = 3

// WatchTask is a watch's task: block. A watch that has one is a scout: the news of one run becomes one task, handed to the seat
// the routes pick (or role:), with the scout's memory file in it, and no note goes to the dispatcher. The source stays a
// detector with no model: it decides whether there is anything to do at all.
type WatchTask struct {
	// Asked is what the task asks of its seat; the run's news follows it.
	Asked string `yaml:"asked"`
	// Title is the task's title (default: "<watch>: <the news>").
	Title string `yaml:"title,omitempty"`
	// Role names the seat by hand; the routes are asked all the same, as task new <role> asks them. Empty: the routes pick.
	Role string `yaml:"role,omitempty"`
	// Repo, Worktree, Project and Kind are what the routes are asked with and what the task is made with, as task new's
	// --repo, --worktree, --project and --kind.
	Repo     string `yaml:"repo,omitempty"`
	Worktree bool   `yaml:"worktree,omitempty"`
	Project  string `yaml:"project,omitempty"`
	Kind     string `yaml:"kind,omitempty"`
	// Criteria are the task's criteria.
	Criteria []string `yaml:"criteria,omitempty"`
	// Memory is the scout's memory file (default: scouts/<watch>.md beside the crew file): the task carries what it says when
	// the task is made, and the seat writes it back before it closes the task.
	Memory string `yaml:"memory,omitempty"`
	// PauseAfter is how many of its tasks closed with nothing (dropped) in a row pause the scout: a number, or off (default 3).
	PauseAfter string `yaml:"pause_after,omitempty"`
	// Class is the class of the scout's tasks against their plan's pace: urgent, normal or background (default background).
	Class string `yaml:"class,omitempty"`

	memory     string
	pauseAfter int
}

// MemoryPath is the scout's memory file, resolved.
func (t *WatchTask) MemoryPath() string { return t.memory }

// PauseAfterN is how many empty closes in a row pause the scout; 0 never.
func (t *WatchTask) PauseAfterN() int { return t.pauseAfter }

// check validates a scout's task: block and resolves its paths.
func (t *WatchTask) check(c *Crew, name string) error {
	t.Asked = strings.TrimSpace(t.Asked)
	if t.Asked == "" {
		return errors.New("needs asked: what the task asks of its seat")
	}

	if t.Role != "" {
		if _, ok := c.Roles[t.Role]; !ok {
			return fmt.Errorf("role %q is no role of the crew file", t.Role)
		}

		if t.Role == c.Dispatcher {
			return errors.New("role: the dispatcher hands work out; name the seat that does it, or leave role out for the routes")
		}
	} else if len(c.RouteTable().Rules) == 0 {
		return errors.New("needs role:, or routes: in the crew file to pick the seat")
	}

	if t.Worktree && t.Repo == "" {
		return errors.New("worktree: true needs a repo")
	}

	t.Repo = ExpandHome(t.Repo)

	switch t.Class = strings.TrimSpace(t.Class); t.Class {
	case "", "urgent", "normal", "background":
	default:
		return fmt.Errorf("class: urgent, normal or background, not %q", t.Class)
	}

	switch v := strings.TrimSpace(t.PauseAfter); v {
	case "":
		t.pauseAfter = defaultPauseAfter
	case "off", "0":
		t.pauseAfter = 0
	default:
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			return fmt.Errorf("pause_after: a number from 1 to 100, or off, not %q", t.PauseAfter)
		}

		t.pauseAfter = n
	}

	t.memory = c.Layout().ScoutMemory(name)
	if t.Memory != "" {
		t.memory = anchor(c.Layout().Dir, ExpandHome(t.Memory))
	}

	return nil
}
