package sim

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/peer"
	"github.com/iamnikolie/zmina/internal/registry"
)

// seat is a made-up role at work: it takes the lines that reach it, a turn at a time, accepts the tasks handed to it,
// works each for a few turns (between them it waits a while, as for a build, and goes on by itself), closes it, and acks
// what asks for an ack. A conversation zmina compacted ends that turn idle: nothing but a line starts the next. Every
// choice it makes is the engine's generator's.
type seat struct {
	role       string
	dispatcher bool
	// gen counts the seat's starts, deaths and cut turns: an event made before is stale and dropped.
	gen  int
	busy bool
	// compacting is a turn that is the /compact zmina typed; working one that works on the first task.
	compacting, working bool
	// pending are lines taken during a turn: the next turn reads them.
	pending []string
	// work are the tasks it accepted, in order, with the turns each still needs.
	work []work
	// began is when the turn in progress began.
	began time.Time
}

type work struct {
	id    string
	turns int
	// ask is how long the owner takes to answer what the work asked him, waited before the next turn (0: it asks nothing).
	ask time.Duration
}

var (
	acceptRe = regexp.MustCompile(`task accept (T-\d+) --handoff ([0-9a-f]+)`)
	ackRe    = regexp.MustCompile(`\bS-\d+\b`)
	bellRe   = regexp.MustCompile(`zmina (?:lines|inbox) show (\S+)`)
	upRe     = regexp.MustCompile(`\bup (\S+ (?:--as \d+ )?--task T-\d+)`)
	goOnRe   = regexp.MustCompile(`\[zmina\] go on: .*go on with (T-\d+)`)
)

func (e *Engine) seat(role string) *seat {
	s := e.seats[role]
	if s == nil {
		s = &seat{role: role}
		e.seats[role] = s
	}

	return s
}

// started is a pane zmina started: its session-start hook runs within seconds, and its boot turn begins.
func (e *Engine) started(role, sid string) {
	s := e.seat(role)
	s.gen++
	s.busy, s.compacting, s.pending = false, false, nil
	e.hookSoon(role, sid, "startup")
	e.turn(s, nil, e.gap(30*time.Second, 3*time.Minute), false)
}

// hookSoon runs the session-start hook of a role's session a few seconds from now, as Claude Code does at a start, a
// /clear and a compaction.
func (e *Engine) hookSoon(role, sid, source string) {
	e.at(e.world.now.Add(e.gap(time.Second, 5*time.Second)), "hook", role, 0, sid+" "+source)
}

// hook is a session-start hook running: only in the session it was run for, while the pane still runs it.
func (e *Engine) hook(d Driver, ev event, st *Step) {
	sid, source, _ := strings.Cut(ev.arg, " ")
	if now, up := e.world.up(ev.role); !up || now != sid {
		st.Detail = "stale: " + ev.arg

		return
	}

	st.Detail = source
	out, err := d.Hook(ev.role, sid, source)
	st.Out = out

	if err != nil {
		st.Err = err.Error()
	}
}

// took is a line that reached a role's input (typed, or posted to its own channel).
func (e *Engine) took(role, text string) {
	s := e.seat(role)
	line := untag(text)

	switch {
	case line == "/exit":
		s.gen++
		s.busy, s.compacting = false, false
	case line == "/clear":
		// A new conversation: whatever it was waiting for is gone with the old one.
		s.gen++
		s.busy, s.compacting = false, false

		if sid, up := e.world.up(role); up {
			e.hookSoon(role, sid, "clear")
		}
	case line == "/compact":
		s.gen++
		s.compacting = true
		e.turn(s, nil, e.gap(30*time.Second, 2*time.Minute), false)
	case strings.HasPrefix(line, "/"):
	case s.busy:
		s.pending = append(s.pending, line)
	default:
		e.turn(s, []string{line}, 0, true)
	}
}

// turn begins a turn that reads lines (none: it goes on by itself, boots or compacts); length 0 draws one. A turn that
// works goes on with the first task it holds.
func (e *Engine) turn(s *seat, lines []string, length time.Duration, works bool) {
	if length == 0 {
		length = e.turnLength(s)
	}

	e.world.begin(s.role)
	s.busy, s.began = true, e.world.now
	now := e.world.now
	within := func() time.Time { return now.Add(e.gap(5*time.Second, length)) }

	var acks []string

	for _, l := range lines {
		if m := acceptRe.FindStringSubmatch(l); m != nil {
			e.at(within(), "act", s.role, s.gen, "accept "+m[1]+" "+m[2])
		}

		if m := bellRe.FindStringSubmatch(l); m != nil {
			e.at(within(), "act", s.role, s.gen, "bell "+m[1])
		}

		if m := upRe.FindStringSubmatch(l); m != nil && s.dispatcher {
			e.at(within(), "act", s.role, s.gen, "up "+m[1])
		}

		if m := goOnRe.FindStringSubmatch(l); m != nil && !s.holds(m[1]) {
			s.work = append(s.work, work{id: m[1], turns: 1 + e.rng.IntN(2)})
		}

		if strings.Contains(l, "(zmina S-") || strings.HasPrefix(l, "[zmina] S-") || strings.Contains(l, "(still pending since") {
			acks = append(acks, ackRe.FindAllString(l, -1)...)
		}
	}

	if len(acks) > 0 {
		e.at(within(), "act", s.role, s.gen, "ack "+strings.Join(acks, " "))
	}

	// The last turn of a task closes it before it ends.
	s.working = works && len(s.work) > 0
	if s.working && s.work[0].turns == 1 {
		e.at(now.Add(length*4/5), "act", s.role, s.gen, "done "+s.work[0].id)
	}

	e.at(now.Add(length), "turn-end", s.role, s.gen, "")
}

func (s *seat) holds(id string) bool {
	for _, w := range s.work {
		if w.id == id {
			return true
		}
	}

	return false
}

// turnEnd ends a seat's turn: its conversation grows (a compaction leaves it small), and it goes on with its work after a
// wait, unless zmina compacted it: then it sits until a line comes.
func (e *Engine) turnEnd(ev event, st *Step) {
	s := e.seat(ev.role)
	if ev.gen != s.gen || !s.busy {
		st.Detail = "stale"

		return
	}

	s.busy = false
	e.metrics.busy(s.role, e.world.now.Sub(s.began))

	if s.compacting {
		s.compacting = false
		e.world.end(s.role, 15_000+e.rng.IntN(10_000), true)
		st.Detail = "compacted"

		if sid, up := e.world.up(s.role); up {
			e.hookSoon(s.role, sid, "compact")
		}
	} else {
		e.turnCost(s)

		wait := e.workGap(s)

		if s.working {
			if w := &s.work[0]; w.ask > 0 {
				// What it asked the owner holds the work until he answers.
				wait, w.ask = w.ask, 0
			}

			s.work[0].turns--
			if s.work[0].turns <= 0 {
				s.work = s.work[1:]
			}
		}

		if len(s.work) > 0 {
			e.at(e.world.now.Add(wait), "wake", s.role, s.gen, "")
		}
	}

	if len(s.pending) > 0 {
		lines := s.pending
		s.pending = nil
		e.turn(s, lines, 0, true)
	}
}

// wake is a seat going on with its work by itself (a background build ended).
func (e *Engine) wake(ev event, st *Step) {
	s := e.seat(ev.role)
	if _, up := e.world.up(s.role); ev.gen != s.gen || s.busy || !up || len(s.work) == 0 {
		st.Detail = "stale"

		return
	}

	st.Detail = "goes on with " + s.work[0].id
	e.turn(s, nil, 0, true)
}

// act is a command a seat runs during its turn.
func (e *Engine) act(d Driver, ev event, st *Step) {
	s := e.seat(ev.role)
	if !s.dispatcher && ev.gen != s.gen {
		st.Detail = "stale: " + ev.arg

		return
	}

	verb, rest, _ := strings.Cut(ev.arg, " ")
	args := strings.Fields(rest)

	var cmd []string

	switch verb {
	case "accept":
		cmd = []string{"task", "accept", args[0], "--handoff", args[1]}
	case "done":
		cmd = append([]string{"task", "done"}, args...)
	case "ack":
		cmd = append([]string{"ack"}, args...)
	case "bell":
		cmd = []string{"inbox", "show", args[0]}
	case "up":
		// As a shell would read the line: a copy's name is quoted ('dev#2').
		for _, a := range args {
			cmd = append(cmd, strings.Trim(a, "'"))
		}

		cmd = append([]string{"up"}, cmd...)
	case "send":
		cmd = []string{"send", args[0], "--when-idle", "--task", args[1], strings.Join(args[2:], " ")}
	}

	out, err := d.Run(s.role, cmd...)
	st.Out = out

	if err != nil {
		st.Err = err.Error()
	}

	switch {
	case verb == "accept" && err == nil && !s.holds(args[0]):
		s.work = append(s.work, e.newWork(s, args[0]))
		e.metrics.accepted(args[0], e.world.now)
	case verb == "done" && err == nil:
		e.metrics.done(args[0], e.world.now)
	case verb == "bell" && err == nil:
		if ids := ackRe.FindAllString(out, -1); len(ids) > 0 {
			e.at(e.world.now.Add(10*time.Second), "act", s.role, s.gen, "ack "+strings.Join(ids, " "))
		}
	case verb == "done" && err != nil && strings.Contains(err.Error(), "has no verdict"):
		// A review: closed with a verdict, as a reviewer's reading would.
		verdict := "--verdict accept"
		if e.rejects(d, args[0]) {
			verdict = "--verdict reject --note sim-finding"
		}

		e.at(e.world.now.Add(e.gap(10*time.Second, time.Minute)), "act", s.role, s.gen, "done "+args[0]+" "+verdict)
	case verb == "done" && err != nil && ev.arg != "" && !strings.Contains(err.Error(), "already"):
		// Refused (a file that does not read, a lock not had): tried again a while later, as a seat would.
		e.at(e.world.now.Add(e.gap(time.Minute, 5*time.Minute)), "act", s.role, s.gen, ev.arg)
	}
}

// againMark is the "[again n] " a line said again to the same session carries behind its tag.
var againMark = regexp.MustCompile(`^\[again [0-9]+\] `)

// untag takes the tag of a posted line off its start, and the again mark behind it.
func untag(text string) string {
	if strings.HasPrefix(text, "[zmina:") {
		if _, rest, ok := strings.Cut(text, "] "); ok {
			return againMark.ReplaceAllString(rest, "")
		}
	}

	return text
}

// Peer is the roles' own channel, Claude Code's inbox socket: a post reaches the process the session record names (its pid)
// when that one runs the conversation, and shows there once the seat's turn has read it.
type Peer struct {
	w   *World
	ids int
}

func (p *Peer) Usable(s *registry.Session) bool { return s != nil && s.SessionID != "" }

func (p *Peer) Post(_ string, s *registry.Session, text string) (string, error) {
	for _, name := range sortedKeys(p.w.panes) {
		if pn := p.w.panes[name]; pn.up && pn.pid == s.PID && pn.sid == s.SessionID {
			p.ids++
			p.w.typed = append(p.w.typed, Delivery{Role: name, Sid: pn.sid, Text: text})

			if p.w.onLine != nil {
				p.w.onLine(name, text)
			}

			return fmt.Sprintf("m-%d", p.ids), nil
		}
	}

	return "", fmt.Errorf("%w: no such session up", peer.ErrUnavailable)
}

// Delivered: a post that reached a conversation shows there.
func (p *Peer) Delivered(string, string, string) (bool, error) { return true, nil }
