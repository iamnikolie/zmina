package cockpit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/chat"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/terminal"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// The seat is the owner's own working sessions in the cockpit: interactive Claude Code sessions beside the board, one
// at first and as many more as he opens. He works in each as at his own terminal; it reads and changes the works and
// tasks of every crew here and talks to the roles through zmina. They live in tmux on a server of their own, so a
// reload, a closed tab or the phone finds each where it was; a page attaches to one as the Terminals page attaches to
// a role. None is a role: no ticker hands it work, releases it or counts it. Session 1 is ui in ~/.zmina/ui-seat; session
// n is ui-<n> in ~/.zmina/ui-seat/s<n>, a folder of its own so that each continues its own conversation, inside the
// first's so that it reads the same brief (CLAUDE.md) and Claude Code's trust in that folder holds for it too. Which are
// open is kept in seats.json in the first one's folder, beside view.json, which every session's hook reads.

const (
	seatSocket = "zmina-ui" // the sessions' own tmux server, apart from every crew's
	seatMax    = 9          // the most sessions open at once
)

// seatDir is where session 1 runs: its brief (CLAUDE.md), the files dropped on it, the page's view and the open list.
func seatDir() string { return crew.ExpandHome("~/.zmina/ui-seat") }

// seatName is session n's tmux session: ui, ui-2, ui-3.
func seatName(n int) string {
	if n <= 1 {
		return "ui"
	}

	return fmt.Sprintf("ui-%d", n)
}

// seatDirOf is where session n runs.
func seatDirOf(n int) string {
	if n <= 1 {
		return seatDir()
	}

	return filepath.Join(seatDir(), fmt.Sprintf("s%d", n))
}

// seatFiles is where a file dropped on session n lands.
func seatFiles(n int) string { return filepath.Join(seatDirOf(n), "files") }

// seatsFile keeps which sessions are open.
func seatsFile() string { return filepath.Join(seatDir(), "seats.json") }

// seatMu holds the open list while it is read and written.
var seatMu sync.Mutex

// openSeats are the sessions open, in order; session 1 when the list was never written or does not read.
func openSeats() []int {
	var v struct {
		Open []int `json:"open"`
	}

	raw, err := os.ReadFile(seatsFile())
	if err != nil || json.Unmarshal(raw, &v) != nil {
		return []int{1}
	}

	out := []int{}

	for _, n := range v.Open {
		if n >= 1 && n <= seatMax && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}

	if len(out) == 0 {
		return []int{1}
	}

	sort.Ints(out)

	return out
}

func writeSeats(open []int) error {
	if err := os.MkdirAll(seatDir(), 0o700); err != nil {
		return err
	}

	raw, _ := json.Marshal(map[string][]int{"open": open})
	tmp := seatsFile() + ".tmp"

	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}

	return os.Rename(tmp, seatsFile())
}

// uiSeatTmux talks to the sessions' tmux server.
func uiSeatTmux() (*tmux.Client, error) { return tmux.New(seatSocket) }

// seatNamespace is the CLAUDE_CONFIG_DIR the sessions run under: the default crew's namespace, as the owner's roles run
// under it, else the cockpit's own.
func seatNamespace() string {
	if cs := cli.LocalCrews(""); len(cs) > 0 {
		if cr, err := crew.Load(cs[0].Path); err == nil && cr.Namespace != "" {
			return cr.Namespace
		}
	}

	return os.Getenv("CLAUDE_CONFIG_DIR")
}

// seatUp starts session n unless it runs: claude in its folder, continuing its last conversation unless fresh (a
// session he just opened starts a new one, also in a folder an earlier session n left).
func seatUp(t *tmux.Client, n int, fresh bool) error {
	name := seatName(n)

	p, err := t.Probe(name)
	if err != nil {
		return err
	}

	if p.State == tmux.Up {
		return nil
	}

	dir := seatDirOf(n)
	if err := os.MkdirAll(seatFiles(n), 0o700); err != nil {
		return err
	}

	// The brief is the first session's folder's; the others read it from there, a folder up.
	if err := os.WriteFile(filepath.Join(seatDir(), "CLAUDE.md"), []byte(board.SeatBrief), 0o600); err != nil {
		return err
	}

	ns := seatNamespace()
	env := []string{"ZMINA_SEAT=" + name, "PATH=" + os.Getenv("PATH")}

	if ns != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+ns)
	}

	continues := !fresh && board.SeatHasConversation(ns, dir)
	if err := t.Start(name, dir, env, board.SeatArgv(seatSettings(), continues, n)); err != nil {
		return err
	}

	// The page is the frame: no tmux status line under the session.
	// Claude Code asks for focus events to know when the page is looked at.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_ = exec.CommandContext(ctx, t.Bin, "-u", "-L", t.Socket, "set-option", "-t", name, "status", "off", ";",
		"set-option", "-s", "focus-events", "on").Run()

	return nil
}

// seatOf is the session a request names (?n=, 1 when none) if it is open.
func seatOf(r *http.Request) (int, error) {
	n := 1

	if q := r.URL.Query().Get("n"); q != "" {
		v, err := strconv.Atoi(q)
		if err != nil {
			return 0, errors.New("n: a session's number")
		}

		n = v
	}

	seatMu.Lock()
	defer seatMu.Unlock()

	if !slices.Contains(openSeats(), n) {
		return 0, fmt.Errorf("session %d is not open", n)
	}

	return n, nil
}

// openSeat attaches a page's terminal to session n, starting it first.
func openSeat(n int) terminalOpen {
	return func(ctx context.Context, _, _, _ string, cols, rows uint16) (mesh.Terminal, error) {
		if cols < 2 || cols > 500 || rows < 2 || rows > 300 {
			return nil, errors.New("invalid terminal size")
		}

		t, err := uiSeatTmux()
		if err != nil {
			return nil, err
		}

		if err := seatUp(t, n, false); err != nil {
			return nil, fmt.Errorf("the session did not start: %w", err)
		}

		return terminal.Attach(ctx, t.AttachArgv(seatName(n)), cols, rows)
	}
}

// uiSeat is one open session as the page lists it: its number, and its name on the phone.
type uiSeat struct {
	N      int    `json:"n"`
	Remote string `json:"remote"`
}

func seatsJSON(open []int) map[string][]uiSeat {
	out := make([]uiSeat, 0, len(open))
	for _, n := range open {
		out = append(out, uiSeat{N: n, Remote: board.SeatRemote(n)})
	}

	return map[string][]uiSeat{"open": out}
}

// newSeat opens one more session, the lowest number free, and starts it on a conversation of its own.
func newSeat(t *tmux.Client) (int, error) {
	seatMu.Lock()
	defer seatMu.Unlock()

	open := openSeats()
	if len(open) >= seatMax {
		return 0, fmt.Errorf("%d sessions are open: close one first", seatMax)
	}

	n := 1
	for slices.Contains(open, n) {
		n++
	}

	if t != nil {
		if err := seatUp(t, n, true); err != nil {
			return 0, fmt.Errorf("the session did not start: %w", err)
		}
	}

	return n, writeSeats(append(open, n))
}

// closeSeat ends session n and takes it off the list; the last one open stays.
func closeSeat(t *tmux.Client, n int) error {
	seatMu.Lock()
	defer seatMu.Unlock()

	open := openSeats()

	switch {
	case !slices.Contains(open, n):
		return fmt.Errorf("session %d is not open", n)
	case len(open) == 1:
		return errors.New("the last session stays open")
	}

	if t != nil && t.Has(seatName(n)) {
		if err := t.Kill(seatName(n)); err != nil {
			return err
		}
	}

	return writeSeats(slices.DeleteFunc(open, func(m int) bool { return m == n }))
}

// uiSeatRoutes: GET api/seat/connect?n= attaches a page to a session (a WebSocket, as a role's terminal); POST
// api/seat/file?n= keeps a dropped file in its files/ and answers its path, for the page to type into the terminal;
// GET api/seats lists the sessions open, POST api/seats opens one more, POST api/seats/close {n} ends one.
func (a *area) uiSeatRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/seat/connect", func(w http.ResponseWriter, r *http.Request) {
		n, err := seatOf(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)

			return
		}

		serveBrowserTerminal(w, r, openSeat(n))
	})
	mux.HandleFunc("GET /api/seats", func(w http.ResponseWriter, _ *http.Request) {
		seatMu.Lock()
		open := openSeats()
		seatMu.Unlock()

		cli.WriteJSON(w, seatsJSON(open))
	})
	mux.HandleFunc("POST /api/seats", func(w http.ResponseWriter, _ *http.Request) {
		t, err := uiSeatTmux()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)

			return
		}

		n, err := newSeat(t)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)

			return
		}

		cli.WriteJSON(w, uiSeat{N: n, Remote: board.SeatRemote(n)})
	})
	mux.HandleFunc("POST /api/seats/close", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			N int `json:"n"`
		}

		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		t, err := uiSeatTmux()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)

			return
		}

		if err := closeSeat(t, in.N); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)

			return
		}

		cli.WriteJSON(w, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/seat/file", func(w http.ResponseWriter, r *http.Request) {
		n, err := seatOf(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)

			return
		}

		var up chat.Upload
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 12<<20)).Decode(&up); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)

			return
		}

		if len(up.Data) > chat.MaxFileBytes {
			http.Error(w, "file exceeds 8 MiB", http.StatusRequestEntityTooLarge)

			return
		}

		if err := os.MkdirAll(seatFiles(n), 0o700); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)

			return
		}

		name := board.SeatFileName(up.Name, time.Now())
		if err := os.WriteFile(filepath.Join(seatFiles(n), name), up.Data, 0o600); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)

			return
		}

		cli.WriteJSON(w, map[string]string{"path": "./files/" + name})
	})
}
