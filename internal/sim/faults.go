package sim

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// faults are the breakages the schedule makes and mends: a file put back only when it is still as the fault left it (a
// writer that replaced it meanwhile wrote the newer one, and that one stays).
type faults struct {
	e      *Engine
	kinds  []string
	broken map[string]*broken
}

// broken is a file a fault left unreadable or half written: what it was, and what the fault made of it.
type broken struct {
	path string
	was  []byte
	left []byte
	mode fs.FileMode
}

func newFaults(e *Engine) *faults {
	f := &faults{e: e, broken: map[string]*broken{}}

	for _, k := range Faults {
		if slices.Contains(e.cfg.Faults, k) && k != FaultTickerDies {
			f.kinds = append(f.kinds, k)
		}
	}

	return f
}

func (f *faults) on(kind string) bool { return slices.Contains(f.e.cfg.Faults, kind) }

// begin makes one fault of a kind drawn from those on.
func (f *faults) begin(_ Driver, st *Step) {
	if len(f.kinds) == 0 {
		st.Detail = "none"

		return
	}

	e := f.e
	kind := f.kinds[e.rng.IntN(len(f.kinds))]
	st.Kind = "fault " + kind

	switch kind {
	case FaultTaskUnread, FaultTaskHalf:
		path := f.taskFile()
		if path == "" {
			st.Detail = "no task file yet"

			return
		}

		st.Detail = f.breakFile(path, kind == FaultTaskHalf)
	case FaultStateHalf:
		st.Detail = f.breakFile(filepath.Join(e.cfg.Dir, "state.json"), true)
	case FaultSeatDies:
		var up []string

		for _, s := range e.sortedSeats() {
			if _, ok := e.world.up(s.role); ok && (!s.dispatcher || e.rng.IntN(4) == 0) {
				up = append(up, s.role)
			}
		}

		if len(up) == 0 {
			st.Detail = "no seat up"

			return
		}

		role := up[e.rng.IntN(len(up))]
		s := e.seat(role)
		s.gen++
		s.busy, s.compacting = false, false
		e.world.die(role)
		st.Role, st.Detail = role, "the process ended"
	case FaultBlind:
		roles := e.sortedSeats()
		role := roles[e.rng.IntN(len(roles))].role
		what := []string{"probe", "registry", "transcript"}[e.rng.IntN(3)]

		if e.world.blind[role] == nil {
			e.world.blind[role] = map[string]bool{}
		}

		e.world.blind[role][what] = true
		st.Role, st.Detail = role, what+" tells nothing"
		e.at(e.world.now.Add(e.gap(30*time.Second, 6*time.Minute)), "mend", role, 0, "blind "+what)
	case FaultClockJump:
		d := e.gap(time.Hour, 12*time.Hour).Round(time.Minute)
		e.sleep(d)
		st.Detail = "slept " + d.String()
	case FaultLineCrossing:
		st.Detail = f.crossing()
	case FaultPlanLimit:
		pct := float64(88 + e.rng.IntN(13))
		resets := e.world.now.Add(e.gap(20*time.Minute, 4*time.Hour)).Truncate(time.Minute)
		e.world.fill(pct, resets)
		st.Detail = fmt.Sprintf("five-hour window at %g%%, resets %s", pct, resets.Format("15:04"))
	}
}

// taskFile draws a task file, an active task's three times in four.
func (f *faults) taskFile() string {
	e := f.e
	active, all := e.check.taskFiles()

	pool := all
	if len(active) > 0 && e.rng.IntN(4) != 0 {
		pool = active
	}

	if len(pool) == 0 {
		return ""
	}

	return pool[e.rng.IntN(len(pool))]
}

// breakFile makes a file unreadable (mode 000) or cuts it short, and schedules its mending.
func (f *faults) breakFile(path string, half bool) string {
	e := f.e
	if f.broken[path] != nil {
		return filepath.Base(path) + " is broken already"
	}

	was, err := os.ReadFile(path)
	if err != nil {
		return filepath.Base(path) + ": " + err.Error()
	}

	info, err := os.Stat(path)
	if err != nil {
		return filepath.Base(path) + ": " + err.Error()
	}

	b := &broken{path: path, was: was, mode: info.Mode().Perm()}
	what := "unreadable"

	if half && len(was) > 1 {
		b.left = was[:1+e.rng.IntN(len(was)-1)]
		what = fmt.Sprintf("cut to %d of %d bytes", len(b.left), len(was))

		if err := os.WriteFile(path, b.left, b.mode); err != nil {
			return err.Error()
		}
	} else if err := os.Chmod(path, 0); err != nil {
		return err.Error()
	}

	f.broken[path] = b
	e.at(e.world.now.Add(e.gap(time.Minute, 15*time.Minute)), "mend", "", 0, "file "+path)

	return filepath.Base(path) + " " + what
}

// end mends what a fault broke.
func (f *faults) end(ev event, st *Step) {
	e := f.e
	what, arg, _ := strings.Cut(ev.arg, " ")
	st.Kind = "mend"

	switch what {
	case "blind":
		delete(e.world.blind[ev.role], arg)
		st.Detail = ev.role + ": " + arg + " answers again"
	case "file":
		b := f.broken[arg]
		delete(f.broken, arg)

		if b == nil {
			return
		}

		st.Detail = filepath.Base(arg) + ": " + b.mend()
	}
}

// mend puts the file back as it was, when it is still as the fault left it.
func (b *broken) mend() string {
	info, err := os.Stat(b.path)
	if err != nil {
		return "gone meanwhile, left so"
	}

	if b.left == nil {
		if info.Mode().Perm() != 0 {
			return "written anew meanwhile, left so"
		}

		if err := os.Chmod(b.path, b.mode); err != nil {
			return err.Error()
		}

		return "readable again"
	}

	now, err := os.ReadFile(b.path)
	if err != nil || !bytes.Equal(now, b.left) {
		return "written anew meanwhile, left so"
	}

	if err := os.WriteFile(b.path, b.was, b.mode); err != nil {
		return err.Error()
	}

	return "whole again"
}

// stands reports whether the file is still as the fault left it, as mend reads it.
func (b *broken) stands() bool {
	if b.left == nil {
		info, err := os.Stat(b.path)

		return err == nil && info.Mode().Perm() == 0
	}

	now, err := os.ReadFile(b.path)

	return err == nil && bytes.Equal(now, b.left)
}

// inForce says what is broken now, in a fixed order.
func (f *faults) inForce() []string {
	var out []string

	for _, path := range sortedKeys(f.broken) {
		b := f.broken[path]
		what := "unreadable"

		if b.left != nil {
			what = fmt.Sprintf("cut to %d of %d bytes", len(b.left), len(b.was))
		}

		out = append(out, filepath.Base(path)+" "+what)
	}

	if p := f.e.world.plan; p.five >= 75 {
		out = append(out, fmt.Sprintf("five-hour window at %g%%", p.five))
	}

	for _, role := range sortedKeys(f.e.world.blind) {
		for _, what := range sortedKeys(f.e.world.blind[role]) {
			out = append(out, role+": "+what+" tells nothing")
		}
	}

	return out
}

// unbroken is a file's content as the world has it: what it was before a fault broke it while the file is still as the
// fault left it (cut to its bytes, unreadable), else what is on disk: a writer that replaced it, or removed it, is the truth.
func (f *faults) unbroken(path string) ([]byte, bool) {
	if b := f.broken[path]; b != nil && b.stands() {
		return b.was, true
	}

	data, err := os.ReadFile(path)

	return data, err == nil
}

// crossing has a seat and the dispatcher write each other on one task, so that the older line reaches its reader after the
// reader's newer one: the crossing mark's case.
func (f *faults) crossing() string {
	e := f.e
	active, _ := e.check.activeTasks()

	if len(active) == 0 {
		return "no active task"
	}

	t := active[e.rng.IntN(len(active))]
	at := e.world.now

	e.at(at.Add(5*time.Second), "act", e.cfg.Dispatcher, 0, "send "+t.Role+" "+t.ID+" older line on "+t.ID)
	e.at(at.Add(10*time.Second), "act", t.Role, e.seat(t.Role).gen, "send "+e.cfg.Dispatcher+" "+t.ID+" newer line on "+t.ID)

	return t.ID + " between " + e.cfg.Dispatcher + " and " + t.Role
}

// --- the crew's files, as a killed process leaves them

// lockFiles are the lock's own files: a dead process's lock is let go by the system, never by its files.
var lockFiles = []string{"lock", "lock.holder", "courier.lock"}

type snapshot struct {
	dir   string
	files map[string]snapFile
}

type snapFile struct {
	data []byte
	mode fs.FileMode
	// unread is a file that did not read (a fault made it so): left as it is.
	unread bool
}

func takeSnapshot(dir string) *snapshot {
	s := &snapshot{dir: dir, files: map[string]snapFile{}}

	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return nil
		}

		rel, _ := filepath.Rel(dir, path)
		if slices.Contains(lockFiles, rel) {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return nil
		}

		data, err := os.ReadFile(path)
		s.files[rel] = snapFile{data: data, mode: info.Mode().Perm(), unread: err != nil}

		return nil
	})

	return s
}

// restore puts the crew's files back as they were taken: what a dying process's deferred writes did after is undone.
func (s *snapshot) restore() {
	if s == nil {
		return
	}

	now := takeSnapshot(s.dir)

	for rel, f := range now.files {
		was, ok := s.files[rel]

		switch {
		case !ok:
			_ = os.Remove(filepath.Join(s.dir, rel))
		case was.unread || f.unread:
		case !bytes.Equal(was.data, f.data) || was.mode != f.mode:
			_ = os.WriteFile(filepath.Join(s.dir, rel), was.data, was.mode)
			_ = os.Chmod(filepath.Join(s.dir, rel), was.mode)
		}
	}

	for rel, was := range s.files {
		if _, ok := now.files[rel]; !ok && !was.unread {
			_ = os.MkdirAll(filepath.Dir(filepath.Join(s.dir, rel)), 0o700)
			_ = os.WriteFile(filepath.Join(s.dir, rel), was.data, was.mode)
		}
	}
}

// hash is of every file of the crew but the lock's, by path, in order.
func (s *snapshot) hash() string {
	keys := make([]string, 0, len(s.files))
	for k := range s.files {
		// The crew file's history is named by the wall clock (crew.History): no step reads it.
		if !strings.HasPrefix(k, "crew.d"+string(filepath.Separator)) {
			keys = append(keys, k)
		}
	}

	slices.Sort(keys)

	h := sha256.New()

	// The run's own directory is in many files (paths): a replay runs in another, and is the same run.
	base := []byte(filepath.Dir(s.dir))

	for _, k := range keys {
		f := s.files[k]
		data := bytes.ReplaceAll(f.data, base, []byte("<base>"))
		fmt.Fprintf(h, "%s\x00%o\x00%t\x00%d\x00", k, f.mode, f.unread, len(data))
		h.Write(data)
	}

	return hex.EncodeToString(h.Sum(nil))[:12]
}
