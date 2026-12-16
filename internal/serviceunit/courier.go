// Package serviceunit locates ticker and courier services and coordinates the courier process lock.
package serviceunit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
)

// CourierLock is what a look at courier.lock found.
type CourierLock struct {
	// Held is that a courier holds the lock now.
	Held bool
	// PID is the pid the holder wrote into the file, for a message; 0 when there is none to read.
	PID int
	// Since is when the holder wrote it (the file's time of change: at its start, and never again while it lives); zero when
	// nobody holds the lock.
	Since time.Time
}

// ProbeCourierLock says whether a courier holds the lock at path without taking it for longer than the call: one
// non-blocking shared lock, let go at once. It never makes, writes, truncates or removes the file, so a file that is not
// there is a lock nobody holds, and the holder's pid is read only to be named. The one cost is that a courier that tries
// for the lock in the instant the probe holds it finds it taken and ends with "already running"; its supervisor
// starts it again.
func ProbeCourierLock(path string) (CourierLock, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return CourierLock{}, nil
	}

	if err != nil {
		return CourierLock{}, err
	}

	defer func() { _ = f.Close() }()

	err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if err == nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)

		return CourierLock{}, nil
	}

	if !errors.Is(err, syscall.EWOULDBLOCK) {
		return CourierLock{}, fmt.Errorf("lock: %w", err)
	}

	held := CourierLock{Held: true}

	if raw, err := os.ReadFile(path); err == nil {
		held.PID, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
	}

	if st, err := f.Stat(); err == nil {
		held.Since = st.ModTime()
	}

	return held, nil
}

// CourierRunning is a courier that is already running for the crew.
type CourierRunning struct{ pid int }

func (e *CourierRunning) Error() string {
	if e.pid > 0 {
		return "courier: already running for this crew (pid " + strconv.Itoa(e.pid) + "); nothing to do"
	}

	return "courier: already running for this crew; nothing to do"
}

// LockCourier takes courier.lock in dir without waiting, for as long as the courier lives: the system lets it go when
// the process ends, however it ends. The file names the pid that holds it, for the message of a second courier.
func LockCourier(dir string) (release func(), err error) {
	path := crew.Layout{Dir: dir}.CourierLock()

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("courier: %w", err)
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		held := &CourierRunning{}
		if raw, rerr := os.ReadFile(path); rerr == nil {
			held.pid, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
		}

		_ = f.Close()

		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, held
		}

		return nil, fmt.Errorf("courier: lock: %w", err)
	}

	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)

	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
