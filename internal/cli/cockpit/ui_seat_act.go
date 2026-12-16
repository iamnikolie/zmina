package cockpit

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/roleops"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
)

// seatActions are what the page may do to a role's session: what zmina up, zmina down and zmina restart do from a terminal.
var seatActions = map[string]bool{"up": true, "down": true, "restart": true}

// seatRefusal is a call the page's session buttons were refused, with the status it answers.
type seatRefusal struct {
	code int
	msg  string
}

func (e *seatRefusal) Error() string { return e.msg }

func refuseSeat(code int, format string, args ...any) error {
	return &seatRefusal{code: code, msg: fmt.Sprintf(format, args...)}
}

// SeatDone is the answer to a session started, stopped or restarted: one sentence of what happened, and the seat it was done
// to (dev, or dev#2 for a copy).
type SeatDone struct {
	Line string `json:"line"`
	Seat string `json:"seat"`
}

// uiSeatActRoute adds POST api/seat: {crew, role, action: up|down|restart, as?}. as is a copy of the role (2 to 9, as zmina up
// --as N); the role may also be named as a copy (dev#2). up with no copy named starts the next free seat of a role with
// instances: (next_copy of the state). The answer is {line, seat}.
func (a *area) uiSeatActRoute(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/seat", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Crew, Role, Action string
			As                 int
		}

		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		if !seatActions[in.Action] {
			http.Error(w, "action: up, down or restart", http.StatusBadRequest)

			return
		}

		if _, _, ok := PeerCrew(in.Crew); ok {
			http.Error(w, board.NotHereYet, http.StatusNotImplemented)

			return
		}

		done, err := a.localSeatAct(ownCrewKey(in.Crew), in.Role, in.Action, in.As)
		if err != nil {
			code := http.StatusConflict

			var refusal *seatRefusal
			if errors.As(err, &refusal) {
				code = refusal.code
			}

			http.Error(w, err.Error(), code)

			return
		}

		writeJSON(w, done)
	})
}

// seatTarget reads the seat a call names: role, or a copy of it (dev#2, or role dev with as 2). n is 0 when no copy is named, 1
// for the role itself named by as 1, else the copy number. A role the crew does not have is a 404.
func seatTarget(s *shift.Shift, role string, as int) (base string, n int, err error) {
	role = strings.TrimSpace(role)
	if role == "" {
		return "", 0, refuseSeat(http.StatusBadRequest, "role: name a role")
	}

	base, n, named := shift.SplitInstance(s.Crew.Canonical(role))

	switch {
	case named && as != 0:
		return "", 0, refuseSeat(http.StatusBadRequest, "name the copy once: dev#2, or the role with as 2")
	case named && (n < 2 || n > crew.MaxInstance):
		return "", 0, refuseSeat(http.StatusBadRequest, "%s: a copy is <role>#2 to <role>#%d", role, crew.MaxInstance)
	case !named && (as < 0 || as > crew.MaxInstance):
		return "", 0, refuseSeat(http.StatusBadRequest, "as: a copy from 2 to %d", crew.MaxInstance)
	case !named:
		n = as
	}

	if _, ok := s.Crew.Roles[base]; !ok {
		return "", 0, refuseSeat(http.StatusNotFound, "no role %q in the crew", base)
	}

	return base, n, nil
}

// localSeatAct starts, stops or restarts a session of one of this node's crews, in this process as the command does, under the
// crew's state lock as "ui".
func (a *area) localSeatAct(key, role, action string, as int) (SeatDone, error) {
	c, err := a.crewArea(key)
	if err != nil {
		return SeatDone{}, refuseSeat(http.StatusNotFound, "%s", err)
	}

	// What the command would have printed goes into the answer, not to this process's terminal.
	c.Out = io.Discard

	var (
		base       string
		n          int
		dispatcher bool
	)

	if err := c.ReadState(func(s *shift.Shift) error {
		var err error

		base, n, err = seatTarget(s, role, as)
		dispatcher = base == s.Crew.Dispatcher

		return err
	}); err != nil {
		return SeatDone{}, err
	}

	switch action {
	case "up":
		return c.seatUp(base, n)
	case "down":
		if dispatcher {
			return SeatDone{}, refuseSeat(http.StatusConflict, "the dispatcher stays up; use zmina down --shift")
		}

		return c.seatDown(shift.CopyName(base, n))
	default:
		return c.seatRestart(shift.CopyName(base, n))
	}
}

// seatUp starts the seat n names (the role itself for 1, copy n above it) or, with none named (n 0), the next free seat of the
// role: the lowest copy of its instances: that is down.
func (c *area) seatUp(base string, n int) (SeatDone, error) {
	var (
		seat    string
		partial error
		resumed bool
	)

	err := c.WithState(func(s *shift.Shift) error {
		s.By = "ui"

		if n == 0 {
			next, why := shift.NextCopy(base, s.InstancesOf(base), s.IsUp)
			if next == "" {
				return refuseSeat(http.StatusConflict, "%s", why)
			}

			seat = next
		} else {
			seat = shift.CopyName(base, n)
			if s.IsUp(seat) {
				return refuseSeat(http.StatusConflict, "%s is already up", seat)
			}
		}

		err := s.UpHanding(seat, shift.UpOptions{})
		if errors.Is(err, shift.ErrPartial) {
			// Up, but its tasks were not handed: said, and the seat is reported as started.
			partial, err = err, nil
		}

		resumed = err == nil && s.Resumed(seat) != ""

		return err
	})
	if err != nil {
		return SeatDone{}, err
	}

	// A resumed conversation can end at once (claude finds no such conversation): said so, never «started». The wait is outside
	// the state lock.
	if resumed {
		time.Sleep(roleops.UpSettle)

		var why string

		if err := c.ReadState(func(s *shift.Shift) error {
			why = roleops.DeadWhy(s, seat)

			return nil
		}); err != nil {
			return SeatDone{}, err
		}

		if why != "" {
			return SeatDone{}, refuseSeat(http.StatusConflict, "%s ended right after its start: %s", seat, why)
		}
	}

	if partial != nil {
		return SeatDone{Line: fmt.Sprintf("Started %s, but its tasks were not handed to it: %s.", seat, cli.OneLine(partial.Error())), Seat: seat}, nil
	}

	return SeatDone{Line: "Started " + seat + ".", Seat: seat}, nil
}

// seatDown ends the seat as zmina down does: its /exit, then the state is finished.
func (c *area) seatDown(seat string) (SeatDone, error) {
	err := roleops.DownRoles(c.App, func(*shift.Shift) ([]string, error) { return []string{seat}, nil }, shift.DownOptions{}, false, true)
	if errors.Is(err, shift.ErrNotUp) {
		return SeatDone{}, refuseSeat(http.StatusConflict, "%s is not up", seat)
	}

	if err != nil {
		return SeatDone{}, err
	}

	return SeatDone{Line: "Stopped " + seat + ".", Seat: seat}, nil
}

// seatRestart ends the seat and starts it again as zmina restart does, on its configured resume policy; one that is down is only
// started.
func (c *area) seatRestart(seat string) (SeatDone, error) {
	var (
		opts  shift.UpOptions
		wasUp bool
	)

	if err := c.WithState(func(s *shift.Shift) error {
		s.By = "ui"
		wasUp = s.IsUp(seat)

		var err error

		opts, err = s.RestartOptions(seat, false, false)

		return err
	}); err != nil {
		return SeatDone{}, err
	}

	if err := roleops.Restart(c.App, seat, opts, false); err != nil {
		return SeatDone{}, err
	}

	if !wasUp {
		return SeatDone{Line: seat + " was down; started it.", Seat: seat}, nil
	}

	return SeatDone{Line: "Restarted " + seat + ".", Seat: seat}, nil
}
