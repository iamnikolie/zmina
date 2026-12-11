// Package twin is the stream a twin role's copies share (twin: true): an entry for each turn a copy ended and for each it began,
// kept append only on the copy's node, carried to the other nodes of the role's place, and told to each copy once, as data in its
// hooks: what the others did since it last looked. Nothing of it ever starts a turn. It takes its facts as arguments: the crew's
// layout, the node, the clock.
package twin

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/txt"
)

// The kinds of entry.
const (
	// KindTurn is a turn a copy ended: what it was asked, what it answered, what it wrote.
	KindTurn = "turn"
	// KindBusy is a turn a copy began: what it is working on now.
	KindBusy = "busy"
	// KindIdle is a turn a copy ended with nothing to tell (a few words, an API error): the copy is idle again, and the memory
	// files the turn wrote still go to its twins.
	KindIdle = "idle"
)

// The caps of an entry. A twin is told what the other did, not given its conversation: the words are clipped, and a tool's result
// is never in an entry at all.
const (
	AskedMax    = 1500
	AnsweredMax = 1500
	BusyMax     = 300
	// AnsweredMin is the shortest answer a turn is told by: a turn that ended on less ("ok", "Done.") is no news to a twin.
	AnsweredMin = 20
	FilesMax    = 50
	TasksMax    = 20
	pathMax     = 512
	// MemoryFileMax is the most of a memory file an entry carries; a bigger file is not carried.
	MemoryFileMax = 64 << 10
	// MemoryFilesMax is how many memory files one entry carries.
	MemoryFilesMax = 8
	// EntryMax is the most one entry may be as JSON: past it, its memory files are left out from the last, so that a request of
	// one entry always fits what the mesh carries (a file of < and > is six times its size as JSON).
	EntryMax = 512 << 10
)

// MemoryFile is a file of the role's auto memory folder a turn wrote: its path in the folder, what it holds now, and the sum of the
// version the write was based on ("" for a file the copies never shared). The node that takes it keeps only the path, and where
// what came was kept as a conflict copy beside its own (Conflict, a path in the folder) when its own file was not that base.
type MemoryFile struct {
	Path     string `json:"path"`
	Content  string `json:"content,omitempty"`
	Base     string `json:"base,omitempty"`
	Conflict string `json:"conflict,omitempty"`
}

// Entry is one entry of a twin role's stream. ID names it wherever it is kept, so a copy sent twice is taken once. Seq is its place in
// the stream of the node that wrote it (what that node's cursors count); N its place in a stream another node took, which that
// node's copy is told by. Memory carries the memory files the turn wrote; the node that takes them writes them and keeps only
// their paths.
type Entry struct {
	ID       string       `json:"id"`
	Kind     string       `json:"kind"`
	Node     string       `json:"node"`
	Role     string       `json:"role"`
	Session  string       `json:"session,omitempty"`
	At       time.Time    `json:"at"`
	Asked    string       `json:"asked,omitempty"`
	Answered string       `json:"answered,omitempty"`
	Files    []string     `json:"files,omitempty"`
	Tasks    []string     `json:"tasks,omitempty"`
	Memory   []MemoryFile `json:"memory,omitempty"`
	Seq      int64        `json:"seq,omitempty"`
	N        int64        `json:"n,omitempty"`
}

var (
	idRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	nodeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
	roleRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
	taskRe = regexp.MustCompile(`^T-[0-9]{1,9}$`)
	sumRe  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// channelTag is zmina's tag of a session's start, wherever it stands: it is never told on.
	channelTag = regexp.MustCompile(`\[zmina:[a-z2-7]{12}\](?:\s+\[again [0-9]+\])?`)
	// memPathRe is what a memory file's path in the folder may be: plain names, no dot first, no way out of the folder.
	memPathRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,99}(/[A-Za-z0-9_][A-Za-z0-9._-]{0,99}){0,3}$`)
)

// Check says what is wrong with an entry read from a file or sent by a peer: an id, a node or a role that is no plain name, a kind
// it does not know, words or lists past their caps, a memory path that could leave the folder.
func Check(e Entry) error {
	switch {
	case !idRe.MatchString(e.ID):
		return fmt.Errorf("entry id %q is not a plain id", txt.Clip(e.ID, 40))
	case !nodeRe.MatchString(e.Node):
		return fmt.Errorf("entry %s: node %q is no node's name", e.ID, txt.Clip(e.Node, 40))
	case !roleRe.MatchString(e.Role):
		return fmt.Errorf("entry %s: role %q is no role's name", e.ID, txt.Clip(e.Role, 40))
	case e.Kind != KindTurn && e.Kind != KindBusy && e.Kind != KindIdle:
		return fmt.Errorf("entry %s: kind %q is none of turn, busy and idle", e.ID, txt.Clip(e.Kind, 20))
	case e.Session != "" && !idRe.MatchString(e.Session):
		return fmt.Errorf("entry %s: session %q is not a plain id", e.ID, txt.Clip(e.Session, 40))
	case e.At.IsZero():
		return fmt.Errorf("entry %s has no time", e.ID)
	case utf8.RuneCountInString(e.Asked) > max(AskedMax, BusyMax):
		return fmt.Errorf("entry %s: asked is over %d characters", e.ID, AskedMax)
	case utf8.RuneCountInString(e.Answered) > AnsweredMax:
		return fmt.Errorf("entry %s: answered is over %d characters", e.ID, AnsweredMax)
	case len(e.Files) > FilesMax || len(e.Tasks) > TasksMax || len(e.Memory) > MemoryFilesMax:
		return fmt.Errorf("entry %s: at most %d files, %d tasks and %d memory files", e.ID, FilesMax, TasksMax, MemoryFilesMax)
	}

	for _, f := range e.Files {
		if f == "" || len(f) > pathMax || strings.ContainsAny(f, "\x00\n") {
			return fmt.Errorf("entry %s: a file path that is empty, over %d bytes or not one line", e.ID, pathMax)
		}
	}

	for _, t := range e.Tasks {
		if !taskRe.MatchString(t) {
			return fmt.Errorf("entry %s: task %q is no task id", e.ID, txt.Clip(t, 20))
		}
	}

	for _, m := range e.Memory {
		if !PlainMemoryPath(m.Path) {
			return fmt.Errorf("entry %s: memory file %q is not a plain path in the folder", e.ID, txt.Clip(m.Path, 60))
		}

		if len(m.Content) > MemoryFileMax {
			return fmt.Errorf("entry %s: memory file %s is over %d bytes", e.ID, m.Path, MemoryFileMax)
		}

		if m.Base != "" && !sumRe.MatchString(m.Base) || m.Conflict != "" && !PlainMemoryPath(m.Conflict) {
			return fmt.Errorf("entry %s: memory file %s: a base that is no sum, or a conflict copy that is no plain path", e.ID, m.Path)
		}
	}

	return nil
}

// PlainMemoryPath reports whether p may be the path of a file in a memory folder: plain names, none of them . or .., none that
// starts with a dot.
func PlainMemoryPath(p string) bool {
	if !memPathRe.MatchString(p) {
		return false
	}

	for _, part := range strings.Split(p, "/") {
		if part == "." || part == ".." {
			return false
		}
	}

	return true
}

// turnID names a turn by what is sure to be written when its Stop hook runs: when it began (its opening line) and the answer it
// ended on. The transcript's own last line will not do: Claude Code may not have written the turn's reply, nor any line with an
// id, when the hook reads it, so a turn named by it went unnamed and was told as nothing, and a hook run twice named it twice.
func turnID(rec registry.TurnRecord, answered string) string {
	h := sha256.New()
	_, _ = io.WriteString(h, rec.Started.UTC().Format(time.RFC3339Nano))
	_, _ = h.Write([]byte{0})
	_, _ = io.WriteString(h, answered)

	return "t" + hex.EncodeToString(h.Sum(nil))[:24]
}

// ErrTrivial is TurnEntry's word for a turn no twin needs to hear of: one that ended on no answer, or on a few words.
var ErrTrivial = errors.New("the turn ended on too few words to tell")

// TurnEntry is the entry of a turn a copy of role on node ended in session: rec as its transcript says, reply the last reply its
// Stop hook was given (it wins over the transcript's, which may not be written yet). A file under dir is told by its path there, as
// every node's copy of the role works in the same directory. A turn that ended on fewer than AnsweredMin characters is ErrTrivial.
func TurnEntry(rec registry.TurnRecord, reply, node, role, session, dir string, now time.Time) (Entry, error) {
	answered := strings.TrimSpace(reply)
	if answered == "" {
		answered = strings.TrimSpace(rec.Answered)
	}

	if utf8.RuneCountInString(answered) < AnsweredMin {
		return Entry{}, ErrTrivial
	}

	e := Entry{ID: session + "-" + turnID(rec, answered), Kind: KindTurn, Node: node, Role: role, Session: session, At: rec.Ended,
		Asked: txt.ClipRunes(rec.Asked, AskedMax), Answered: txt.ClipRunes(answered, AnsweredMax)}
	if e.At.IsZero() {
		e.At = now
	}

	if rec.More > 0 {
		more := fmt.Sprintf(" (and %d more %s while it ran)", rec.More, txt.Plural(rec.More, "line", "lines"))
		e.Asked = txt.ClipRunes(rec.Asked, AskedMax-utf8.RuneCountInString(more)) + more
	}

	for _, f := range rec.Wrote {
		if len(e.Files) == FilesMax {
			break
		}

		if dir != "" {
			if rel, err := filepath.Rel(dir, f); err == nil && !strings.HasPrefix(rel, "..") && rel != "." {
				f = rel
			}
		}

		if f != "" && len(f) <= pathMax && !strings.ContainsAny(f, "\x00\n") {
			e.Files = append(e.Files, f)
		}
	}

	for _, t := range rec.Tasks {
		if len(e.Tasks) < TasksMax && taskRe.MatchString(t) {
			e.Tasks = append(e.Tasks, t)
		}
	}

	return e, Check(e)
}

// BusyEntry is the entry of a turn a copy of role on node began in session at now, on prompt: what it works on.
func BusyEntry(prompt, node, role, session string, now time.Time) (Entry, error) {
	// Never zmina's channel tag, the start's secret: the entry goes to another node.
	text := registry.PromptText(prompt)
	if text == "" {
		return Entry{}, errors.New("an empty prompt")
	}

	e := Entry{ID: fmt.Sprintf("%s-b%d", session, now.UnixNano()), Kind: KindBusy, Node: node, Role: role, Session: session, At: now,
		Asked: txt.ClipRunes(text, BusyMax)}

	return e, Check(e)
}

// IdleEntry is the entry of a turn a copy of role on node ended in session with nothing to tell: it is idle again, and memory are the
// memory files the turn wrote, which still go to its twins. id is the turn's own id when it has one.
func IdleEntry(id, node, role, session string, memory []MemoryFile, now time.Time) (Entry, error) {
	if id == "" {
		id = fmt.Sprintf("i%d", now.UnixNano())
	}

	e := Entry{ID: session + "-" + id, Kind: KindIdle, Node: node, Role: role, Session: session, At: now, Memory: memory}

	return e, Check(e)
}

// Clean is an entry as it may be kept and told: the words with no control character (a line break kept in an answer, a prompt and
// a busy line on one line), never zmina's channel tag, and no line that starts as zmina's own ([zmina …] becomes (zmina …]), so
// nothing a twin wrote reads as a line of zmina's. Applied on every entry a node takes, its own and a twin's, and again on print.
func Clean(e Entry) Entry {
	e.Asked = oneLine(e.Asked)
	e.Answered = lines(e.Answered)

	files := make([]string, 0, len(e.Files))
	for _, f := range e.Files {
		if f = oneLine(f); f != "" {
			files = append(files, f)
		}
	}

	e.Files = files

	return e
}

// oneLine is s on one line: control characters and runs of spaces folded to one space, the channel tag out, a leading [zmina
// neutralised.
func oneLine(s string) string {
	return neutral(strings.Join(strings.Fields(controlFree(channelTag.ReplaceAllString(s, ""), false)), " "))
}

// lines is s with its line breaks kept and every other control character a space, the channel tag out, and no line that starts as
// zmina's own.
func lines(s string) string {
	parts := strings.Split(controlFree(channelTag.ReplaceAllString(s, ""), true), "\n")
	for i, p := range parts {
		parts[i] = neutral(strings.TrimRight(p, " "))
	}

	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// controlFree is s with each control character a space; a line break stays when keepBreaks says so.
func controlFree(s string, keepBreaks bool) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' && keepBreaks:
			return r
		case r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0 || r == '\u2028' || r == '\u2029':
			return ' '
		}

		return r
	}, s)
}

// zminaMark is how a line of zmina's own begins, wherever it stands in a twin's words.
var zminaMark = regexp.MustCompile(`(?i)\[(zmina)`)

// neutral is text in which nothing reads as a line of zmina's: every [zmina becomes (zmina, at a line's start or inside it.
func neutral(text string) string { return zminaMark.ReplaceAllString(text, "($1") }
