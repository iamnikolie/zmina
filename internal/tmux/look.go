package tmux

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// LookLines is how much of each pane's screen a Look keeps: more than any read of the ticker's beat asks for (its kept
// screen, the screen rules' windows); a longer Capture asks tmux itself.
const LookLines = 200

// lookAtOnce is how many panes a Look captures at a time.
const lookAtOnce = 8

// Look is what one look at the server saw of its sessions, by session name: each role's pane as Probe reads it, whether
// a terminal is attached to its session, and the end of its screen. A session that is not in it was not on the server.
// The ticker takes one before it takes the state lock, so that a beat's reads of tmux are not made while it holds it.
type Look struct {
	// At is when the look was done; what it saw is at most as old as the look took besides.
	At    time.Time
	Panes map[string]Seen
}

// Seen is one session in a Look.
type Seen struct {
	Pane     Pane
	Attached bool
	// Screen is Capture(name, LookLines) of the pane, when ScreenOK; a capture that failed leaves the screen to be asked
	// for again.
	Screen   string
	ScreenOK bool
}

// Capture is the last n lines of the screen seen, as Capture would read them; false when the look has no screen of that
// length to give.
func (s Seen) Capture(n int) (string, bool) {
	if !s.ScreenOK || n > LookLines {
		return "", false
	}

	lines := strings.Split(s.Screen, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}

	return strings.Join(lines, "\n"), true
}

// Look reads every session of the server in one list-panes, then the screen of each one's pane, several at a time.
// An error means tmux could not be asked; a server that is not running is a look with no session.
func (c *Client) Look() (*Look, error) {
	look := &Look{Panes: map[string]Seen{}}

	out, err := c.run("list-panes", "-a", "-F", "#{session_name}\t#{session_attached}\t"+paneFields)
	if err != nil {
		if absent(err) {
			look.At = time.Now()

			return look, nil
		}

		return nil, err
	}

	var (
		order    []string
		lines    = map[string][]string{}
		attached = map[string]bool{}
	)

	for line := range strings.SplitSeq(strings.TrimRight(out, "\r\n"), "\n") {
		f := strings.SplitN(line, "\t", 3)
		if len(f) < 3 || f[0] == "" {
			continue
		}

		if _, ok := lines[f[0]]; !ok {
			order = append(order, f[0])
		}

		lines[f[0]] = append(lines[f[0]], f[2])
		attached[f[0]] = f[1] != "" && f[1] != "0"
	}

	for _, name := range order {
		if p := c.pickPane(lines[name]); p.State != Absent {
			look.Panes[name] = Seen{Pane: p, Attached: attached[name]}
		}
	}

	// Each pane's screen is written into its own slot, and the look is filled once every capture is back.
	type capture struct {
		name string
		seen Seen
	}

	caps := make([]capture, 0, len(look.Panes))
	for _, name := range order {
		if seen, ok := look.Panes[name]; ok {
			caps = append(caps, capture{name: name, seen: seen})
		}
	}

	var (
		wg   sync.WaitGroup
		turn = make(chan struct{}, lookAtOnce)
	)

	for i := range caps {
		wg.Go(func() {
			turn <- struct{}{}
			defer func() { <-turn }()

			out, err := c.run("capture-pane", "-p", "-J", "-t", caps[i].seen.Pane.ID, "-S", "-"+strconv.Itoa(LookLines+200))
			if err != nil {
				return
			}

			caps[i].seen.Screen, caps[i].seen.ScreenOK = trimCapture(out, LookLines), true
		})
	}

	wg.Wait()

	for _, cp := range caps {
		look.Panes[cp.name] = cp.seen
	}

	look.At = time.Now()

	return look, nil
}
