package cockpit

import (
	"errors"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todoanswer"
)

// todoActions are what the page may do to an item of the todo or the parked list.
var todoActions = map[string]bool{"yes": true, "done": true, "answer": true, "park": true, "ignore": true, "back": true,
	"drop": true, "mine": true}

// localTodoAct is the page's answer to an item of one of this node's crews: the answer goes to that crew's dispatcher;
// «mine» changes the task itself. It is also what a peer's cockpit asks of this node (todo/act).
func (a *area) localTodoAct(key, action, id, text string) (string, error) {
	if !todoActions[action] {
		return "", errors.New("action: yes, done, answer, park, ignore, back, drop or mine")
	}

	c, err := a.crewArea(key)
	if err != nil {
		return "", err
	}

	var line string

	err = c.WithState(func(s *shift.Shift) error {
		var err error
		if action == "mine" {
			line, err = c.takeBack(s, id)
		} else {
			// A cockpit yes carries the original recommendation in Text through both
			// local and peer routes. Older clients sent an empty string.
			var sum string
			if action == "yes" && text != "" {
				sum, text = asks.RecSum(text), ""
			}
			line, err = todoanswer.AnswerTodo(s, "ui", "", action, id, text, sum)
		}

		return err
	})

	return line, err
}

// localAlarmAct is the page's set, move and off for an alarm of one of this node's crews, and a peer cockpit's
// (alarm/act).
func (a *area) localAlarmAct(key, action, id, when, text, role string) (string, error) {
	c, err := a.crewArea(key)
	if err != nil {
		return "", err
	}

	var line string

	err = c.WithState(func(s *shift.Shift) error {
		s.By = "ui"

		var err error
		line, err = alarmAction(s, action, id, when, text, role)

		return err
	})

	return line, err
}
