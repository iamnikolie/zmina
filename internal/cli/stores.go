package cli

import (
	"cmp"
	"path/filepath"
	"time"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/autonomy"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/doc"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/later"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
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

// WorkStore is the crew's works.
func WorkStore(c *crew.Crew) *work.Store { return &work.Store{Dir: c.Layout().Works()} }

// LessonDir is where the crew keeps its lessons.
func LessonDir(c *crew.Crew) string { return filepath.Join(c.StateDir(), "lessons") }

// LessonStore is the crew's lessons.
func LessonStore(c *crew.Crew) *lesson.Store {
	return &lesson.Store{Dir: filepath.Join(LessonDir(c), "items")}
}

// DocStore is the crew's documents, next to its crew file.
func (a *App) DocStore() doc.Store {
	return doc.Store{Dir: crew.Layout{Dir: filepath.Dir(a.CrewPath())}.Docs()}
}
