package cli

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/autonomy"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/doc"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/usage"
	"github.com/iamnikolie/zmina/internal/work"
)

// ReserveUnit charges one unit of the crew's autonomy budget, refused past it.
func ReserveUnit(c *crew.Crew, now time.Time, by, unit string) error {
	return autonomy.Reserve(c.StateDir(), c.AutonomyBudget, autonomy.Charge{At: now.In(c.Location()), By: cmp.Or(by, "system"), Unit: unit})
}

// The low-level store charges schedules and inbound remote work too. A
// verified owner may assign a local task by hand past the automatic cap.
func (a *App) FilingStore(s *shift.Shift) *task.Store {
	store := TaskStore(s.Crew)
	if check := store.BeforeAdd; check != nil {
		store.BeforeAdd = func(t task.Task) error {
			if s.By == "hand" && t.By == "hand" && a.OwnerHandIn(s, "manual assignment") == nil {
				return nil
			}
			return check(t)
		}
	}
	return store
}

// LaterStore is the crew's later list.
func LaterStore(c *crew.Crew) *later.Store {
	return &later.Store{Dir: c.Layout().Later()}
}

// AlarmStore is the crew's alarms.
func AlarmStore(c *crew.Crew) *alarm.Store {
	return &alarm.Store{Dir: c.Layout().Alarms(), Rename: c.Canonical}
}

// TaskStore is the crew's tasks.
func TaskStore(c *crew.Crew) *task.Store {
	store := &task.Store{Dir: c.Layout().Tasks(), Rename: c.Canonical}
	if c.AutonomyBudget > 0 {
		store.BeforeAdd = func(t task.Task) error {
			if t.Origin != "" {
				return nil
			}
			return ReserveUnit(c, t.Created, t.By, "task/"+t.ID)
		}
	}
	return store
}

// EventLog is the crew's event log.
func EventLog(c *crew.Crew) *events.Log {
	return &events.Log{Path: c.Layout().Events()}
}

// AskStore is the crew's asks to the owner.
func AskStore(c *crew.Crew) *asks.Store {
	return &asks.Store{Dir: c.Layout().Asks(), Rename: c.Canonical}
}

// LocalCrews finds the crews: ~/.zmina/crew.yaml and every ~/.zmina/<name>/crew.yaml, looked up again on each call
// so a new crew shows without a restart; extra is a crew file given with --crew or $ZMINA_CREW.
func LocalCrews(extra string) []usage.Crew {
	var out []usage.Crew

	seen := map[string]bool{}
	add := func(key, path string) {
		if _, err := os.Stat(path); err == nil && !seen[path] {
			seen[path] = true
			out = append(out, usage.Crew{Key: key, Path: path})
		}
	}

	add("default", crew.ExpandHome("~/.zmina/crew.yaml"))

	files, _ := filepath.Glob(crew.ExpandHome("~/.zmina/*/crew.yaml"))
	sort.Strings(files)

	for _, f := range files {
		add(filepath.Base(filepath.Dir(f)), f)
	}

	if extra != "" {
		add(strings.TrimSuffix(filepath.Base(extra), filepath.Ext(extra)), extra)
	}

	return out
}

// WorkStore is the crew's works.
func WorkStore(c *crew.Crew) *work.Store { return &work.Store{Dir: c.Layout().Works()} }

// NodeHere is this machine's node name, "" when it has none.
func NodeHere() string { return mesh.NameIn(MeshDir()) }

// LessonDir is where the crew keeps its lessons.
func LessonDir(c *crew.Crew) string { return filepath.Join(c.StateDir(), "lessons") }

// LessonStore is the crew's lessons.
func LessonStore(c *crew.Crew) *lesson.Store {
	return &lesson.Store{Dir: filepath.Join(LessonDir(c), "items")}
}

// QuietRefusal is a reason a run does not go: an error by hand, nothing for the ticker.
func QuietRefusal(scheduled bool, why string) error {
	if scheduled {
		return nil
	}

	return errors.New(why)
}

// OrgStore is the organizations' declarations this node holds: ~/.zmina/orgs/<org>/org.json.
func OrgStore() org.Store { return orgops.Store() }

// DocStore is the crew's documents, next to its crew file.
func (a *App) DocStore() doc.Store {
	return doc.Store{Dir: crew.Layout{Dir: filepath.Dir(a.CrewPath())}.Docs()}
}
