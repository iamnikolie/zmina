package cli

import (
	"context"
	"time"
)

// PollClock is the time a command that waits tells and spends: the real one when nil, a fake in the tests.
type PollClock struct {
	NowFunc   func() time.Time
	SleepFunc func(time.Duration)
}

// Now is the clock's time.
func (c *PollClock) Now() time.Time {
	if c == nil || c.NowFunc == nil {
		return time.Now()
	}

	return c.NowFunc()
}

// Sleep waits d on the clock.
func (c *PollClock) Sleep(d time.Duration) {
	if c == nil || c.SleepFunc == nil {
		time.Sleep(d)

		return
	}

	c.SleepFunc(d)
}

// Wait waits d on the clock, or until ctx is done: the fake clock of a test spends no time, and answers ctx.Err() after.
func (c *PollClock) Wait(ctx context.Context, d time.Duration) error {
	if c != nil && c.SleepFunc != nil {
		c.SleepFunc(d)

		return ctx.Err()
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// TaskWaitSync is how long a wait on a task of another node (zmina task wait) leaves between two rounds of the mesh
// with that node (App.SyncNode); a variable so a test makes it short.
var TaskWaitSync = 15 * time.Second
