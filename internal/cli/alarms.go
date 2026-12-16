package cli

import (
	"fmt"

	"github.com/iamnikolie/zmina/internal/alarm"
	"github.com/iamnikolie/zmina/internal/shift"
)

// WhenHelp is what every --until and <when> takes.
const WhenHelp = "morning (the next working day's start), today, tomorrow, a weekday (thu), a date (2026-11-08), " +
	"any of them followed by 09:00, 09:00 alone, or +90m / +3h / +2d; on the crew's timezone, a day at its day_start"

// AlarmRole checks a role an alarm is for: one of the crew, not a copy (gone once down).
func AlarmRole(s *shift.Shift, name string) error {
	if _, _, ok := shift.SplitInstance(name); ok {
		return fmt.Errorf("%s is a copy, gone once down: set the alarm for its role", name)
	}

	_, err := s.Crew.Role(name)

	return err
}

// MoveAlarm sets a pending alarm to the time words say; the caller holds the lock.
func MoveAlarm(s *shift.Shift, id, words string) (string, error) {
	when, err := alarm.When(words, s.Now(), s.Clock())
	if err != nil {
		return "", err
	}

	al, err := AlarmStore(s.Crew).Move(id, when, words, s.Now())
	if err != nil {
		return "", err
	}

	s.Log(al.Role, "alarm", al.Later, al.ID+" moved to "+AlarmTime(s, al.At))

	return al.ID + " · " + al.For() + " · " + AlarmTime(s, al.At), nil
}

func AlarmOff(s *shift.Shift, id string) (string, error) {
	al, err := AlarmStore(s.Crew).TakeOff(id, s.Now())
	if err != nil {
		return "", err
	}

	s.Log(al.Role, "alarm", al.Later, al.ID+" off: "+al.Text)

	return al.ID + " · off", nil
}
