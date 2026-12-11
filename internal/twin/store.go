package twin

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
)

// Keep is how many entries a stream file keeps: past twice as many it is cut to the newest Keep, under the lock. The cursors count
// Seq and N, which a cut keeps, so a cut moves none of them.
const Keep = 300

// lockWait is how long a step waits for the role's stream lock: a hook's whole time is a few seconds.
const lockWait = 2 * time.Second

// ErrBusy is the refusal of the lock another step holds past lockWait.
var ErrBusy = errors.New("another step of this twin's stream is running on this node")

// Lock takes the role's stream lock (twin/<role>.lock): every read-modify-write of the role's stream files (its own stream, the
// streams its twins sent, the cursors, the memory sums) is done under it, the file read again there. The lock is the process's, so
// it is free again when the process dies.
func Lock(l crew.Layout, role string) (func(), error) {
	if err := fsx.MkdirAll(l.Twin(), 0o700); err != nil {
		return nil, err
	}

	f, err := os.OpenFile(l.TwinLock(role), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}

	deadline := time.Now().Add(lockWait)

	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}

		if !errors.Is(err, syscall.EWOULDBLOCK) || !time.Now().Before(deadline) {
			_ = f.Close()

			if errors.Is(err, syscall.EWOULDBLOCK) {
				return nil, ErrBusy
			}

			return nil, err
		}

		time.Sleep(10 * time.Millisecond)
	}
}

// readStream reads a stream file: no file is no entry. A line that does not read, or that is no entry, is skipped: one torn line
// costs that entry, never the stream.
func readStream(path string) ([]Entry, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	var out []Entry

	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)

	for sc.Scan() {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) == nil && Check(e) == nil {
			out = append(out, e)
		}
	}

	return out, nil
}

// appendStream adds entries to a stream file, a line each, and cuts it to the newest Keep once it holds past twice as many. The
// caller holds the lock and read the file under it.
func appendStream(path string, had []Entry, add []Entry) error {
	if len(add) == 0 {
		return nil
	}

	if len(had)+len(add) > 2*Keep {
		all := append(append([]Entry{}, had...), add...)
		all = all[len(all)-Keep:]

		var b bytes.Buffer

		for _, e := range all {
			raw, err := json.Marshal(e)
			if err != nil {
				return err
			}

			b.Write(raw)
			b.WriteByte('\n')
		}

		return fsx.WriteFile(path, b.Bytes(), 0o600)
	}

	var b bytes.Buffer

	for _, e := range add {
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}

		b.Write(raw)
		b.WriteByte('\n')
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}

	if _, err := f.Write(b.Bytes()); err != nil {
		_ = f.Close()

		return err
	}

	if !fsx.NoSync {
		if err := f.Sync(); err != nil {
			_ = f.Close()

			return err
		}
	}

	return f.Close()
}

// Append adds an entry of this node's copy to the role's own stream, under the lock: its Seq one past the stream's last. An entry
// whose id the stream holds already (a Stop hook run twice for one turn) is not added again; ok says whether it was.
func Append(l crew.Layout, role string, e Entry) (Entry, bool, error) {
	if err := Check(e); err != nil {
		return Entry{}, false, err
	}

	release, err := Lock(l, role)
	if err != nil {
		return Entry{}, false, err
	}
	defer release()

	had, err := readStream(l.TwinLog(role))
	if err != nil {
		return Entry{}, false, err
	}

	var last int64

	for _, h := range had {
		if h.ID == e.ID {
			return h, false, nil
		}

		last = max(last, h.Seq)
	}

	e.Seq, e.N = last+1, 0

	if err := appendStream(l.TwinLog(role), had, []Entry{e}); err != nil {
		return Entry{}, false, err
	}

	// What this copy wrote is what its twins will hold: a later write of theirs is based on it. Recorded after the entry: a death
	// between the two makes the twin's next write of the file a conflict here, both kept; the other order could overwrite this
	// copy's write with a twin's that never saw it.
	return e, true, agreeMemory(l, role, e.Memory)
}

// sentFile is the role's cursors of its own stream: for each other node, the last Seq it took.
type sentFile struct {
	Nodes map[string]int64 `json:"nodes"`
}

func readSent(l crew.Layout, role string) (sentFile, error) {
	var s sentFile

	raw, err := os.ReadFile(l.TwinSent(role))

	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return s, err
	case json.Unmarshal(raw, &s) != nil:
		// A cursor that does not read sends the stream again: the node it goes to takes each entry once.
		s = sentFile{}
	}

	if s.Nodes == nil {
		s.Nodes = map[string]int64{}
	}

	return s, nil
}

// Unsent are the entries of the role's own stream node has not taken yet, oldest first, as many as fit in budget bytes (one at
// least, when any waits), and how many wait in all.
func Unsent(l crew.Layout, role, node string, budget int) ([]Entry, int, error) {
	release, err := Lock(l, role)
	if err != nil {
		return nil, 0, err
	}
	defer release()

	all, err := readStream(l.TwinLog(role))
	if err != nil {
		return nil, 0, err
	}

	sent, err := readSent(l, role)
	if err != nil {
		return nil, 0, err
	}

	var (
		out        []Entry
		size, wait int
		full       bool
	)

	// In order and without a gap: the node's cursor is the last Seq it took, so an entry left out goes before any after it.
	for _, e := range all {
		if e.Seq <= sent.Nodes[node] {
			continue
		}

		wait++

		raw, _ := json.Marshal(e)
		if full || len(out) > 0 && size+len(raw) > budget {
			full = true

			continue
		}

		out, size = append(out, e), size+len(raw)
	}

	return out, wait, nil
}

// MarkSent records that node took the role's entries up to seq, under the lock, the cursor read again there: it only goes up, so a
// late answer of an earlier send moves nothing back.
func MarkSent(l crew.Layout, role, node string, seq int64) error {
	release, err := Lock(l, role)
	if err != nil {
		return err
	}
	defer release()

	sent, err := readSent(l, role)
	if err != nil {
		return err
	}

	if seq <= sent.Nodes[node] {
		return nil
	}

	sent.Nodes[node] = seq

	raw, err := json.Marshal(sent)
	if err != nil {
		return err
	}

	return fsx.WriteFile(l.TwinSent(role), append(raw, '\n'), 0o600)
}

// Waiting is how many entries of the role's own stream node has not taken, and when the oldest of them was made.
func Waiting(l crew.Layout, role, node string) (int, time.Time, error) {
	all, err := readStream(l.TwinLog(role))
	if err != nil {
		return 0, time.Time{}, err
	}

	sent, err := readSent(l, role)
	if err != nil {
		return 0, time.Time{}, err
	}

	var (
		n      int
		oldest time.Time
	)

	for _, e := range all {
		if e.Seq > sent.Nodes[node] {
			if n == 0 {
				oldest = e.At
			}

			n++
		}
	}

	return n, oldest, nil
}

// Take keeps the entries the role's copy on node sent, under the lock: each it does not hold yet by id appended to the role's
// stream from node, with N one past the last, its memory files written into this node's folder (TakeMemory) and only their paths
// kept. It returns how many were new and the highest Seq of what was sent, which the sender records as taken.
func Take(l crew.Layout, role, node string, entries []Entry, now time.Time) (int, int64, error) {
	for _, e := range entries {
		if err := Check(e); err != nil {
			return 0, 0, err
		}

		if e.Node != node || e.Role != role {
			return 0, 0, fmt.Errorf("entry %s is %s's on %s: a node sends only its own copy's entries of this role", e.ID, e.Role, e.Node)
		}
	}

	release, err := Lock(l, role)
	if err != nil {
		return 0, 0, err
	}
	defer release()

	path := l.TwinFrom(role, node)

	had, err := readStream(path)
	if err != nil {
		return 0, 0, err
	}

	seen := map[string]bool{}

	var last int64

	for _, h := range had {
		seen[h.ID] = true
		last = max(last, h.N)
	}

	var (
		add []Entry
		top int64
	)

	for _, e := range entries {
		top = max(top, e.Seq)

		if seen[e.ID] {
			continue
		}

		seen[e.ID] = true

		if len(e.Memory) > 0 {
			if err := takeMemory(l, role, node, e.Memory, now); err != nil {
				return 0, 0, err
			}

			kept := make([]MemoryFile, 0, len(e.Memory))
			for _, m := range e.Memory {
				kept = append(kept, MemoryFile{Path: m.Path})
			}

			e.Memory = kept
		}

		last++
		e.N = last
		add = append(add, e)
	}

	if err := appendStream(path, had, add); err != nil {
		return 0, 0, err
	}

	return len(add), top, nil
}

// fromNodes are the nodes whose streams of role this node holds, by the names of the files.
func fromNodes(l crew.Layout, role string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(l.Twin(), role+".from-*.jsonl"))
	if err != nil {
		return nil, err
	}

	var out []string

	for _, m := range matches {
		node := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(m), role+".from-"), ".jsonl")
		if nodeRe.MatchString(node) {
			out = append(out, node)
		}
	}

	return out, nil
}
