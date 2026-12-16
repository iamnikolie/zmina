// Package itemview renders the item cards shared by the cockpit and text views.
package itemview

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/lesson"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

// LineCard is lineText's lines; false when the line waits for no ack and is not in the log.
func LineCard(s *shift.Shift, id string) (board.TextCard, bool) {
	if ack, ok := s.State.Acks[id]; ok {
		state := "queued for " + ack.Role + ", not delivered yet"
		if !ack.First.IsZero() {
			state = "delivered to " + ack.Role + " " + txt.Age(s.Now().Sub(ack.First)) + " ago, waits for its ack"
			if ack.Renotes > 0 {
				state += fmt.Sprintf(" (said again %d×)", ack.Renotes)
			}
		}

		return board.TextCard{Head: id + " · " + txt.Clip(cli.OneLine(ack.Text), 120), Lines: []string{"a line · " + state},
			Act: "zmina lines --role " + ack.Role}, true
	}

	evs, err := cli.EventLog(s.Crew).Read(events.Filter{})
	if err == nil {
		for _, e := range slices.Backward(evs) {
			if (e.Event == "acked" || e.Event == "ack-dropped") && strings.HasPrefix(e.Detail, id+" ") {
				text := strings.TrimPrefix(e.Detail, id+" ")
				state := e.Event + " by " + txt.Dash(e.By)
				if e.Event == "ack-dropped" {
					state = "dropped unacked (too many waiting)"
				}

				return board.TextCard{Head: id + " · " + txt.Clip(cli.OneLine(text), 120),
					Lines: []string{"a line for " + txt.Dash(e.Role) + " · " + state + " · " + e.TS.Local().Format(time.DateTime)},
					Act:   "zmina log --role " + e.Role}, true
			}
		}
	}

	return board.TextCard{Head: id + " · waits for no ack and is not in the log"}, false
}

// AlarmCard is alarmText's lines; false when the alarm does not read.
func AlarmCard(s *shift.Shift, id string) (board.TextCard, bool) {
	al, err := cli.AlarmStore(s.Crew).Get(id)
	if err != nil {
		return board.TextCard{Head: id + " · " + err.Error()}, false
	}

	when := al.At.In(s.Crew.Location()).Format("Mon 2 Jan 15:04")
	state := "rings " + when + " (in " + txt.Age(al.At.Sub(s.Now())) + ")"

	switch al.State {
	case alarm.Rang:
		state = "rang " + when + txt.IfSet(" → ", al.Ask)
	case alarm.Off:
		state = "taken off"
	case alarm.Failed:
		state = "failed, not delivered after " + alarm.Tries(al.Tries) + " · was due " + when
	default:
		if al.Owed != "" {
			state = "due " + when + ", not delivered yet (" + alarm.Tries(al.Tries) + ")"
		}
	}

	what := map[alarm.Kind]string{alarm.Later: "brings back " + al.Later}[al.Kind]
	if what == "" {
		what = string(al.Kind)
	}

	act := "zmina remind ls"
	if al.Pending() || al.State == alarm.Failed {
		act = "zmina remind off " + al.ID
	}

	return board.TextCard{Head: al.ID + " · " + txt.Clip(cli.OneLine(al.Text), 160), Lines: []string{
		what + " · for " + al.For() + " · " + state,
		txt.IfSet("error: ", al.Err),
		txt.IfSet("last try failed: ", al.TryErr),
	}, Act: act}, true
}

// LessonCard is lessonText's lines; false when the lesson does not read.
func LessonCard(s *shift.Shift, id string) (board.TextCard, bool) {
	l, err := LessonStore(s.Crew).Get(id)
	if err != nil {
		return board.TextCard{Head: id + " · " + err.Error()}, false
	}

	from := "from " + txt.Dash(l.Role)
	if l.Task != "" {
		from += " · " + l.Task
	}

	return board.TextCard{Head: l.ID + " · " + txt.Clip(cli.OneLine(l.Rule), 160), Lines: []string{
		"lesson · " + string(l.State) + " · " + txt.Age(s.Now().Sub(l.At)) + " · " + from,
		txt.IfSet("why: ", txt.Clip(cli.OneLine(l.Why), 300)),
	}, Act: "zmina lesson show " + l.ID}, true
}

// LessonDir is where the crew keeps its lessons.
func LessonDir(c *crew.Crew) string { return filepath.Join(c.StateDir(), "lessons") }

// LessonStore is the crew's lessons.
func LessonStore(c *crew.Crew) *lesson.Store {
	return &lesson.Store{Dir: filepath.Join(LessonDir(c), "items")}
}
