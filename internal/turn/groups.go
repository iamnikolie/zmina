package turn

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// EnvGroups names the groups file of a turn's command: tools/testturn makes one for the command it runs, and a process
// under it that starts a process group of its own (testshard: each go command it runs) notes the group there when it
// starts and again once it has seen its end. testturn's own end of a run reaches only its command's process group; what
// the groups file still names when the command has ended (testshard was killed before it could end its go commands)
// testturn kills before it gives the turn back.
const EnvGroups = "ZMINA_TEST_GROUPS"

// Group is a process group: its id, the pid of the process that leads it, and that leader's start time, which tells the
// group from a later one under the same number.
type Group struct {
	ID    int
	Start int64
}

// GroupOf is the group pid leads, with its start time.
func GroupOf(pid int) (Group, error) {
	s, err := startTime(pid)
	if err != nil {
		return Group{}, fmt.Errorf("start time of pid %d: %w", pid, err)
	}

	return Group{ID: pid, Start: s}, nil
}

// Started notes in the groups file that the group pid leads has started; without one (no testturn above) it does
// nothing.
func Started(pid int) error {
	path := os.Getenv(EnvGroups)
	if path == "" {
		return nil
	}

	g, err := GroupOf(pid)
	if err != nil {
		return err
	}

	return note(path, fmt.Sprintf("+%d %d\n", g.ID, g.Start))
}

// Ended notes in the groups file that the group pid leads has ended.
func Ended(pid int) error {
	path := os.Getenv(EnvGroups)
	if path == "" {
		return nil
	}

	return note(path, fmt.Sprintf("-%d\n", pid))
}

// note appends one line in one write, so lines of the processes and goroutines that note at once do not mix.
func note(path, line string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}

	_, err = f.WriteString(line)

	return errors.Join(err, f.Close())
}

// Left are the groups the file notes as started and not as ended, in the order they started.
func Left(path string) ([]Group, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	defer func() { _ = f.Close() }()

	var left []Group

	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()

		switch {
		case strings.HasPrefix(line, "+"):
			id, start, ok := strings.Cut(line[1:], " ")
			g := Group{}

			var err1, err2 error

			g.ID, err1 = strconv.Atoi(id)
			g.Start, err2 = strconv.ParseInt(start, 10, 64)

			if !ok || err1 != nil || err2 != nil || g.ID <= 1 {
				return left, fmt.Errorf("%s:%d: %q is not a group", path, n, line)
			}

			left = append(left, g)
		case strings.HasPrefix(line, "-"):
			id, err := strconv.Atoi(line[1:])
			if err != nil {
				return left, fmt.Errorf("%s:%d: %q is not a group", path, n, line)
			}

			left = slices.DeleteFunc(left, func(g Group) bool { return g.ID == id })
		case line != "":
			return left, fmt.Errorf("%s:%d: %q is not a group", path, n, line)
		}
	}

	return left, sc.Err()
}

// Same says whether the group's number still names this group, so a signal to it reaches no other. A number is not
// reused while a process of its group is left (POSIX, Process ID Reuse), so it does when its leader runs with the start
// time noted, or when no process has the leader's pid: then any process in a group of that number is one this group's
// leader left. Another start time is a later process under the same pid, and a group by that number a later one.
func (g Group) Same() bool {
	s, err := startTime(g.ID)

	switch {
	case err == nil:
		return s == g.Start
	case errors.Is(err, errors.ErrUnsupported):
		return false
	}

	return errors.Is(unix.Kill(g.ID, 0), unix.ESRCH)
}
