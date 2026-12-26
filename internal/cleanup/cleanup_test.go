package cleanup

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
)

// The ticker's pass is due a day after the pass before began, or after the block was first seen, and only on the
// block the stamp is of: a block the ticker has not seen is never due.
func TestStampDue(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)

	assert.False(t, Stamp{}.Due("b1", now), "no stamp: the block is not seen yet")
	assert.False(t, Stamp{At: now.Add(-23 * time.Hour), Block: "b1"}.Due("b1", now))
	assert.True(t, Stamp{At: now.Add(-24 * time.Hour), Block: "b1"}.Due("b1", now))
	assert.True(t, Stamp{At: now.Add(time.Hour), Block: "b1"}.Due("b1", now))
	assert.False(t, Stamp{At: now.Add(-48 * time.Hour), Block: "b1"}.Due("b2", now), "another block's stamp")
	assert.False(t, Stamp{At: now.Add(-48 * time.Hour)}.Due("", now))

	// A block still waiting for its first pass is never due by a clock that went back: it is seen anew.
	ahead := Stamp{At: now.Add(3 * time.Minute), Block: "b1", Waiting: true}
	assert.False(t, ahead.Due("b1", now))
	assert.True(t, ahead.Stale("b1", now))
	assert.False(t, Stamp{At: now.Add(-time.Hour), Block: "b1", Waiting: true}.Stale("b1", now))
	assert.True(t, Stamp{At: now.Add(-time.Hour), Block: "b1"}.Stale("b2", now))
	assert.True(t, Stamp{}.Stale("b1", now))

	dir := t.TempDir()
	assert.True(t, ReadStamp(dir).At.IsZero(), "no stamp file yet")

	require.NoError(t, Seen(dir, "b1", now))
	assert.Equal(t, Stamp{At: now, Block: "b1", Waiting: true}, ReadStamp(dir))

	done := Stamp{At: now, Block: "b1", Ended: now.Add(time.Minute), Removed: map[string]int{"db": 2}, Daily: 1}
	require.NoError(t, writeStamp(dir, done))
	assert.Equal(t, done, ReadStamp(dir))
	assert.Equal(t, "2 leftovers removed, 1 daily command ran", SummaryOf(ReadStamp(dir)))
}

// A block is named by what it says: any change of a command, a pattern or a span is another block.
func TestBlockOf(t *testing.T) {
	block := func(after, remove string) *crew.Cleanup {
		return &crew.Cleanup{After: after, Leftovers: map[string]crew.TaskLeftover{
			"db": {List: crew.Command{Shell: "ls"}, Name: "db-t{task}", Remove: crew.Command{Shell: remove}},
		}}
	}

	one := BlockOf(block("7d", "rm {name}"))
	assert.Len(t, one, 16)
	assert.Equal(t, one, BlockOf(block("7d", "rm {name}")))
	assert.NotEqual(t, one, BlockOf(block("8d", "rm {name}")))
	assert.NotEqual(t, one, BlockOf(block("7d", "rm -r {name}")))
	assert.NotEqual(t, one, BlockOf(&crew.Cleanup{Daily: []crew.Command{{Argv: []string{"true"}}}}))
}

// What is kept of a command's output is capped, and the cap being passed is said: a list cut short is not trusted.
func TestCappedSaysWhenItWasPassed(t *testing.T) {
	c := &capped{max: 8}

	n, err := c.Write([]byte("12345678"))
	require.NoError(t, err)
	assert.Equal(t, 8, n)
	assert.False(t, c.over)

	n, err = c.Write([]byte("9"))
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.True(t, c.over)
	assert.Equal(t, "12345678", c.buf.String())
}

// The lock file carries the mark of the last pass's beginning, for when the stamp could not be written: none on a
// file just made, and none after the stamp was forgotten.
func TestBeganIsTheLockFilesMark(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()

	assert.True(t, Began(dir).IsZero(), "no lock file")

	unlock, err := lock(dir)
	require.NoError(t, err)
	unlock()
	assert.True(t, Began(dir).IsZero(), "a lock file just made is no pass's")
	assert.False(t, BeganLately(dir, now))

	require.NoError(t, os.Chtimes(lockPath(dir), now, now))
	assert.True(t, BeganLately(dir, now.Add(time.Hour)))
	assert.False(t, BeganLately(dir, now.Add(25*time.Hour)))
	assert.False(t, BeganLately(dir, now.Add(-time.Hour)), "a mark dated after now does not count")

	// Taking the lock again leaves the mark.
	unlock, err = lock(dir)
	require.NoError(t, err)
	unlock()
	assert.True(t, BeganLately(dir, now.Add(time.Hour)))

	require.NoError(t, Seen(dir, "b1", now))
	Forget(dir)
	assert.True(t, ReadStamp(dir).At.IsZero())
	assert.True(t, Began(dir).IsZero())
}

// One pass at a time: a second one finds the lock held and says so, and gets it once the first is over.
func TestLockKeepsTwoPassesApart(t *testing.T) {
	dir := t.TempDir()

	unlock, err := lock(dir)
	require.NoError(t, err)

	_, err = lock(dir)
	require.ErrorIs(t, err, ErrBusy)

	unlock()

	again, err := lock(dir)
	require.NoError(t, err)
	again()
}

// A list's line is one name: trimmed, once, in the list's order, never a part of a line.
func TestLines(t *testing.T) {
	assert.Equal(t, []string{"db-t1", "db-t2 backup", "db-t3"}, lines("db-t1\n\n  db-t2 backup\ndb-t1\r\ndb-t3\n"))
	assert.Empty(t, lines(" \n"))
}

func TestAge(t *testing.T) {
	assert.Equal(t, "30d", age(30*24*time.Hour))
	assert.Equal(t, "47h", age(47*time.Hour))
	assert.Equal(t, "12m", age(12*time.Minute))
}
