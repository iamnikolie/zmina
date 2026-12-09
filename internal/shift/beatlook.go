package shift

import (
	"encoding/json"
	"errors"
	"sync"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/tmux"
)

// BeatLook is what a beat reads instead of asking while it holds the state lock, taken by the caller before it took the
// lock (TakeLook): the crew's tmux server, and Claude Code's registry for the sessions that server showed up (the session
// of each pane's process, the end and the start of its conversation). Roles is each role's state as it was read just
// before: a role whose state differs once the beat holds the lock was started, restarted, typed into or put down by
// another command since, and nothing of the look is used for it (lookTmux, lookRegistry).
type BeatLook struct {
	Tmux *tmux.Look
	// Roles is each role's state, as RoleMarks gives it; nil: every role is read live.
	Roles map[string]string
	// Sessions is the registry's entry of each up pane's process, by pid (nil: none written yet).
	Sessions map[int]*registry.Session
	// Turns and Starts are the end (Registry.Last) and the fresh start (starter) of each of those sessions' conversations,
	// by session id.
	Turns  map[string]registry.Turn
	Starts map[string]registry.Start
}

// RoleMarks is each role's state as one string apiece, to tell later whether it changed.
func RoleMarks(st *State) map[string]string {
	if st == nil {
		return nil
	}

	marks := make(map[string]string, len(st.Roles))

	for name, rs := range st.Roles {
		raw, err := json.Marshal(rs)
		if err != nil {
			continue
		}

		marks[name] = string(raw)
	}

	return marks
}

// changedSince lists the roles whose state differs from marks: changed after them, or not in them.
func changedSince(st *State, marks map[string]string) map[string]bool {
	changed := map[string]bool{}
	now := RoleMarks(st)

	for name, mark := range now {
		if marks == nil || marks[name] != mark {
			changed[name] = true
		}
	}

	// A role the marks had and the state no longer has (an instance put down and forgotten) changed too.
	for name := range marks {
		if _, ok := now[name]; !ok {
			changed[name] = true
		}
	}

	return changed
}

// Looker is a tmux that looks at its whole server at once (tmux.Client.Look).
type Looker interface {
	Look() (*tmux.Look, error)
}

// lookRegistryAtOnce is how many roles' sessions TakeLook reads at a time.
const lookRegistryAtOnce = 8

// TakeLook takes the look a beat reads from (BeatLook), for a caller about to take the state lock, on a shift over the
// state as read without the lock: its roles are marked before tmux is asked, so a command that changes a role after that
// shows as a changed role. Each role placed here whose pane is up has its session read (Claude's registry; a Codex role's
// bridge record), with the end of its conversation (Claude) and its fresh start (both: a Codex rollout is found by a walk
// of its CODEX_HOME).
func (s *Shift) TakeLook(tm Looker) (*BeatLook, error) {
	marks := RoleMarks(s.State)

	tl, err := tm.Look()
	if err != nil {
		return nil, err
	}

	look := &BeatLook{Tmux: tl, Roles: marks, Sessions: map[int]*registry.Session{}, Turns: map[string]registry.Turn{},
		Starts: map[string]registry.Start{}}
	// No state read (every role is read live) or nothing to read sessions with: the look is tmux's alone.
	if s.State == nil || s.Reg == nil || s.Crew == nil {
		return look, nil
	}

	type read struct {
		r     *crew.Role
		reg   Registry
		pid   int
		sess  *registry.Session
		turn  *registry.Turn
		start *registry.Start
		ok    bool
	}

	var reads []*read

	for _, name := range s.Names() {
		r, err := s.Role(name)
		if err != nil || !s.Crew.PlacedHere(r) {
			continue
		}

		seen, ok := tl.Panes[name]
		if !ok || seen.Pane.State != tmux.Up || seen.Pane.PID <= 0 {
			continue
		}

		reads = append(reads, &read{r: r, reg: s.registryFor(name), pid: seen.Pane.PID})
	}

	sem := make(chan struct{}, lookRegistryAtOnce)

	var wg sync.WaitGroup

	for _, rd := range reads {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()

			sess, err := rd.reg.ByPID(rd.pid)
			if err != nil {
				return
			}

			rd.sess, rd.ok = sess, true
			if sess == nil || sess.SessionID == "" {
				return
			}

			if rd.r.IsClaude() {
				if t, err := rd.reg.Last(sess.SessionID); err == nil {
					rd.turn = &t
				}
			}

			if st, ok := readStart(rd.r, rd.reg, sess.SessionID); ok {
				rd.start = &st
			}
		})
	}

	wg.Wait()

	for _, rd := range reads {
		if !rd.ok {
			continue
		}

		// The beat's registry stands for Claude's only (lookRegistry): a Codex role's session is asked again, cheaply.
		if rd.r.IsClaude() {
			look.Sessions[rd.pid] = rd.sess
		}

		if rd.sess == nil {
			continue
		}

		if rd.turn != nil {
			look.Turns[rd.sess.SessionID] = *rd.turn
		}

		if rd.start != nil {
			look.Starts[rd.sess.SessionID] = *rd.start
		}
	}

	return look, nil
}

// errNoStart is Start asked of a registry that reads no fresh start.
var errNoStart = errors.New("the registry reads no fresh start")

// lookRegistry is the beat's registry: a session, and the end and the start of its conversation, are read from the beat's
// look while the role whose pane the look saw that session in is still read from the look (lookTmux); every other read,
// and every read of a role the beat touched or another command changed, asks the registry.
type lookRegistry struct {
	Registry
	look    *BeatLook
	tm      *lookTmux
	pidRole map[int]string
	sidRole map[string]string
}

func newLookRegistry(inner Registry, look *BeatLook, tm *lookTmux) *lookRegistry {
	r := &lookRegistry{Registry: inner, look: look, tm: tm, pidRole: map[int]string{}, sidRole: map[string]string{}}

	for name, seen := range look.Tmux.Panes {
		pid := seen.Pane.PID
		if pid <= 0 {
			continue
		}

		r.pidRole[pid] = name

		if sess := look.Sessions[pid]; sess != nil && sess.SessionID != "" {
			r.sidRole[sess.SessionID] = name
		}
	}

	return r
}

// startOf is the fresh start of a role's conversation as the look read it, while the role is read from the look.
func (r *lookRegistry) startOf(role, sessionID string) (registry.Start, bool) {
	st, ok := r.look.Starts[sessionID]

	return st, ok && r.fromLook(role)
}

// fromLook says whether a read of the role may come from the look.
func (r *lookRegistry) fromLook(role string) bool {
	return role != "" && !r.tm.touched[role]
}

func (r *lookRegistry) ByPID(pid int) (*registry.Session, error) {
	if sess, ok := r.look.Sessions[pid]; ok && r.fromLook(r.pidRole[pid]) {
		if sess == nil {
			return nil, nil
		}

		c := *sess

		return &c, nil
	}

	return r.Registry.ByPID(pid)
}

func (r *lookRegistry) Last(sessionID string) (registry.Turn, error) {
	if t, ok := r.look.Turns[sessionID]; ok && r.fromLook(r.sidRole[sessionID]) {
		return t, nil
	}

	return r.Registry.Last(sessionID)
}

// Start is the fresh start of the conversation (starter): from the look as Last is, else the registry's own when it reads
// one.
func (r *lookRegistry) Start(sessionID string) (registry.Start, error) {
	if st, ok := r.look.Starts[sessionID]; ok && r.fromLook(r.sidRole[sessionID]) {
		return st, nil
	}

	if s, ok := r.Registry.(starter); ok {
		return s.Start(sessionID)
	}

	return registry.Start{}, errNoStart
}

// Activity and CompactedFrom are always the registry's: the beat reads them to decide a restart and a line it owes, and
// they are as a registry without them would answer when it has none.
func (r *lookRegistry) Activity(sessionID string) (registry.Activity, error) {
	if a, ok := r.Registry.(activityReader); ok {
		return a.Activity(sessionID)
	}

	return registry.Activity{}, errNoWholeRead
}

func (r *lookRegistry) CompactedFrom(sessionID string, from int64) (bool, int64, error) {
	if w, ok := r.Registry.(interface {
		CompactedFrom(sessionID string, from int64) (bool, int64, error)
	}); ok {
		return w.CompactedFrom(sessionID, from)
	}

	return false, 0, errNoWholeRead
}
