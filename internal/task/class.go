package task

import (
	"fmt"
	"time"
)

// Class is what a task is worth against the plan it spends: when the week is spent ahead of pace, background work waits
// first, then normal work; urgent work never waits on pace. A task keeps it in Task.Class; empty there is its default
// (Task.ClassOf).
type Class string

const (
	// Urgent work never waits on pace (a hold still holds it).
	Urgent Class = "urgent"
	// Normal work waits only while the week is well ahead of pace.
	Normal Class = "normal"
	// Background work waits as soon as the week is ahead of pace: a scout's, a schedule's, a cron's.
	Background Class = "background"
)

// Classes lists every class, the most valuable first: the order paced work goes again in.
var Classes = []Class{Urgent, Normal, Background}

// ParseClass checks a class name.
func ParseClass(s string) (Class, error) {
	for _, c := range Classes {
		if string(c) == s {
			return c, nil
		}
	}

	return "", fmt.Errorf("class %q: one of urgent, normal, background", s)
}

// Rank is the class's place in Classes, 0 for the most valuable; a class this zmina does not know ranks as normal.
func (c Class) Rank() int {
	switch c {
	case Urgent:
		return 0
	case Background:
		return 2
	}

	return 1
}

// ClassOf is the task's class: the one it keeps, else its default: background for a scout's task, a scheduled run and loop
// work (task new --loop keeps it), normal for the rest. A class this zmina does not know is read as normal.
func (t Task) ClassOf() Class {
	switch t.Class {
	case Urgent, Normal, Background:
		return t.Class
	case "":
		if t.Scout != nil || t.By == "schedule" {
			return Background
		}
	}

	return Normal
}

// PacedOn is who a task that waits for its plan's pace waits on (Task.On): it is no role's name and no person's.
const PacedOn = "pace"

// Paced is a task's wait for its plan's pace: since when, and why in words (`claude 41% with 18% of the week gone: ahead of pace`).
type Paced struct {
	Since time.Time `json:"since"`
	Why   string    `json:"why"`
}

// WaitsForPace reports whether the task waits for its plan's pace now: it keeps Paced and is still waiting on it.
func (t Task) WaitsForPace() bool { return t.Paced != nil && t.State == Waiting && t.On == PacedOn }
