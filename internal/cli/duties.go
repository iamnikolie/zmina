package cli

import (
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/duty"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/shift"
)

// ClaimTTL is how long a crew keeps a duty its machine's crews share without asking again: its beats ask each minute, so a
// crew that stopped hands the duty on after this.
const ClaimTTL = 10 * time.Minute

// ZminaHome is where the crews of this machine keep what they share.
func ZminaHome() string { return crew.ExpandHome("~/.zmina") }

// MachineDuties is shift.Duties for one crew of this machine (internal/duty over ~/.zmina). The crew is told apart from the others by
// its state directory, which no two share.
type MachineDuties struct {
	Crew *crew.Crew
	Now  func() time.Time
	// Log records what Release closed in another crew's todo, in this crew's event log.
	Log func(events.Event)
}

func (m MachineDuties) Hold(what string) (bool, error) {
	got, err := duty.Hold(ZminaHome(), what, m.Crew.StateDir(), m.Now(), ClaimTTL)

	return got.Kept, err
}

func (m MachineDuties) OwnerClosed(cond string) (bool, error) {
	return duty.Closed(ZminaHome(), cond, m.Now())
}

func (m MachineDuties) NoteOwnerClosed(cond string) error {
	return duty.NoteClosed(ZminaHome(), cond, m.Now())
}

func (m MachineDuties) Reopen(cond string) error { return duty.Reopen(ZminaHome(), cond, m.Now()) }

// Release closes, in the todo of each other crew of this machine, the open items of cond, which that crew made while it held the
// duty this crew holds now, and forgets their marks. A crew is taken only if its state lock is free this moment: this crew holds its
// own lock, so waiting for another's could wait for a crew that waits for this one. A busy crew keeps its item until its own beat
// closes it (a crew that keeps the duty no longer closes what it has), and so does one whose todo does not read.
func (m MachineDuties) Release(cond string) {
	for _, other := range localnode.LocalCrews("") {
		c, err := crew.Load(other.Path)
		if err != nil || c.StateDir() == m.Crew.StateDir() {
			continue
		}

		l, err := shift.TryLockAs(c.StateDir(), shift.LockOpts{Verb: "housekeeping"})
		if err != nil {
			continue
		}

		closed, err := shift.Yield(AskStore(c), l.State, cond, m.Now())
		if err == nil {
			err = l.Save()
		}

		l.Release()

		if err != nil {
			continue
		}

		for _, it := range closed {
			if m.Log != nil {
				m.Log(events.Event{Event: "housekeeping-closed", Detail: it.ID + " of crew " + other.Key + ": " + it.Title +
					": another crew of this machine keeps it now"})
			}
		}
	}
}
