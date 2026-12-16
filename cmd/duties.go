package cmd

import (
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/duty"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/shift"
)

// claimTTL is how long a crew keeps a duty its machine's crews share without asking again: its beats ask each minute, so a
// crew that stopped hands the duty on after this.
const claimTTL = 10 * time.Minute

// zminaHome is where the crews of this machine keep what they share.
func zminaHome() string { return crew.ExpandHome("~/.zmina") }

// machineDuties is shift.Duties for one crew of this machine (internal/duty over ~/.zmina). The crew is told apart from the others by
// its state directory, which no two share.
type machineDuties struct {
	crew *crew.Crew
	now  func() time.Time
	// log records what Release closed in another crew's todo, in this crew's event log.
	log func(events.Event)
}

func (m machineDuties) Hold(what string) (bool, error) {
	got, err := duty.Hold(zminaHome(), what, m.crew.StateDir(), m.now(), claimTTL)

	return got.Kept, err
}

func (m machineDuties) OwnerClosed(cond string) (bool, error) {
	return duty.Closed(zminaHome(), cond, m.now())
}

func (m machineDuties) NoteOwnerClosed(cond string) error {
	return duty.NoteClosed(zminaHome(), cond, m.now())
}

func (m machineDuties) Reopen(cond string) error { return duty.Reopen(zminaHome(), cond, m.now()) }

// Release closes, in the todo of each other crew of this machine, the open items of cond, which that crew made while it held the
// duty this crew holds now, and forgets their marks. A crew is taken only if its state lock is free this moment: this crew holds its
// own lock, so waiting for another's could wait for a crew that waits for this one. A busy crew keeps its item until its own beat
// closes it (a crew that keeps the duty no longer closes what it has), and so does one whose todo does not read.
func (m machineDuties) Release(cond string) {
	for _, other := range cli.LocalCrews("") {
		c, err := crew.Load(other.Path)
		if err != nil || c.StateDir() == m.crew.StateDir() {
			continue
		}

		l, err := shift.TryLockAs(c.StateDir(), shift.LockOpts{Verb: "housekeeping"})
		if err != nil {
			continue
		}

		closed, err := shift.Yield(cli.AskStore(c), l.State, cond, m.now())
		if err == nil {
			err = l.Save()
		}

		l.Release()

		if err != nil {
			continue
		}

		for _, it := range closed {
			if m.log != nil {
				m.log(events.Event{Event: "housekeeping-closed", Detail: it.ID + " of crew " + other.Key + ": " + it.Title +
					": another crew of this machine keeps it now"})
			}
		}
	}
}
