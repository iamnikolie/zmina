package seatfolder

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/space"
)

// Limit bounds one sync: at most Files files published, written or removed and Bytes bytes read or written; what is past it
// waits for the next. Zero is no bound.
type Limit struct {
	Files int
	Bytes int64
}

// Beat is the bound of a sync on the beat.
var Beat = Limit{Files: 200, Bytes: 50 << 20}

// opBytes is the most content one publication carries: a bigger folder goes over several.
const opBytes = 64 << 20

// tmpPrefix starts the name of a file the sync writes before it takes its name: hidden, so no sync reads it; one a crash
// left goes after tmpAge.
const (
	tmpPrefix = ".seat-folder-"
	tmpAge    = time.Hour
)

// Config is one role's seat folder on this node.
type Config struct {
	// Space is the organization's space on this node; Author the crew, this node and the role, who publishes.
	Space  space.Org
	Author space.Author
	// Folder is the folder on this node, absolute.
	Folder string
	// State and Lock are the sync's state file and lock (crew.Layout's SeatFolderState and SeatFolderLock).
	State, Lock string
	// Budget is the space's budget; Max what the folder's shelf may take (0: no cap of its own).
	Budget, Max int64
	// Skip are the folder_skip globs.
	Skip  []string
	Limit Limit
	// Wait is how long to wait for another sync of the folder to end; 0 does not wait (ErrBusy).
	Wait time.Duration
	// Dry does everything but the writes: nothing is published, written or kept, and the report says what would be.
	Dry bool
	// AllowRemovals publishes the removals of a sync the guard would hold (MassRemoval): the owner's word that they are meant.
	AllowRemovals bool
	// Seed is a seed run by hand: the only sync that starts the folder on a node that never seeded it (no state file yet). Any
	// other waits for it (ErrSeedFirst), so the operator sees what the first sync would do (Dry) before it does it.
	Seed bool
	Now  func() time.Time
}

// Shelf is where the folder is kept in the space.
func (c Config) Shelf() string { return space.SeatShelf(c.Author.Crew, c.Author.Role) }

// beforePublish and publishOn are the step before a publication and the publication itself: tests put a refresh or a failure
// there.
var (
	beforePublish = func() {}
	publishOn     = func(o space.Org, a space.Author, op space.Operation, blobs map[string][]byte, budget int64, base string) (space.Published, error) {
		return o.PublishOn(a, op, blobs, budget, base)
	}
)

// ErrBusy is a sync that found another sync of the same folder running.
var ErrBusy = errors.New("another sync of this seat folder is running")

// ErrSeedFirst is a sync, not a seed, of a folder this node never seeded: nothing of it syncs here until a seed is run.
var ErrSeedFirst = errors.New("waits for its first seed on this node")

// Seeded reports whether this node seeded the folder whose state file is at p: the file is there. A seed's first write makes it
// (its publications wait in it before the journal takes them); a node that synced the folder before the seed came first has
// one, and goes on as it did.
func Seeded(p string) (bool, error) {
	_, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}

	return err == nil, err
}

// ErrFolderGone is a folder, or a folder in it, that is not there or does not read: the sync stops rather than take its files
// for removed.
var ErrFolderGone = errors.New("the seat folder cannot be read whole")

// Change is a publication of a file of the folder: a put or a rm, and the bytes it carries.
type Change struct {
	Path   string `json:"path"`
	Action string `json:"action"`
	Size   int64  `json:"size,omitempty"`
}

// HeldFile is a file held here, and why.
type HeldFile struct {
	Path string `json:"path"`
	Held
}

// Report is what one sync did (or, dry, would do).
type Report struct {
	Rev       string         `json:"rev,omitempty"`
	Queued    []Change       `json:"queued,omitempty"`
	Wrote     []string       `json:"wrote,omitempty"`
	Deleted   []string       `json:"deleted,omitempty"`
	Conflicts []ConflictCopy `json:"conflicts,omitempty"`
	// Held are the files held here that were not before (or held for another reason): each is said once.
	Held []HeldFile `json:"held,omitempty"`
	// Landed and Refused are the files whose publication this sync saw land or refused.
	Landed, Refused int
	// Waiting are the files whose publication still waits; Deferred those left for the next sync, past the bound.
	Waiting, Deferred int
	// Err is what the sync could not do for now (the space full), PrevErr what the last one said.
	Err, PrevErr string
	// Guard says the removals this sync held back (too many at once), PrevGuard what the last one said.
	Guard, PrevGuard string `json:",omitempty"`
}

// Sync syncs the folder once, holding its lock: the publications of the folder that landed or were refused are read, then
// the folder and the space's copy of the shelf are compared with what both last agreed on, and each file goes the way it
// changed. A sync cut short at any step leaves what the next finishes: a file's agreed content moves only once its
// publication landed or its write here is done.
func Sync(cfg Config) (Report, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	var rep Report

	err := lock(cfg.Lock, cfg.Wait, func() error {
		err := run(cfg, &rep)
		if err != nil && !cfg.Dry {
			// What stopped the sync is kept for status and doctor; a state that does not read keeps nothing, and neither does a
			// folder never seeded here: a seed that failed before its first write leaves the folder waiting for its seed.
			if ok, _ := Seeded(cfg.State); !ok {
				return err
			}

			if st, rerr := ReadState(cfg.State); rerr == nil {
				rep.PrevErr = st.Err
				st.Err, st.ErrAt = err.Error(), cfg.Now().UTC()
				_ = st.write(cfg.State)
			}
		}

		return err
	})

	return rep, err
}

// lock runs fn holding the flock at p, waiting up to wait for another holder.
func lock(p string, wait time.Duration, fn func() error) error {
	if err := fsx.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}

	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	deadline := time.Now().Add(wait)

	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}

		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}

		if !time.Now().Before(deadline) {
			return ErrBusy
		}

		time.Sleep(50 * time.Millisecond)
	}

	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()

	return fn()
}

// local is a file of the folder as this sync found it.
type local struct {
	present bool
	// sha is its content's SHA-256; empty for a file held without being read.
	sha   string
	size  int64
	mtime int64
	ctime int64
	ino   uint64
	perm  fs.FileMode
	// held says why it is not published; unknown is a file the bound left unread this time.
	held    *Held
	unknown bool
}

type syncer struct {
	cfg   Config
	now   time.Time
	shelf string
	st    State
	rep   *Report
	// before is the held files as the last sync left them: a file held again for the same reason is not said again.
	before map[string]Held
	log    []space.Revision
	cp     space.Copy
	// space are the shelf's files the folder carries, by path relative to the folder; copies home's conflict copies on it.
	space  map[string]space.File
	copies map[string]space.File
	local  map[string]local
	// used is what the shelf takes, with the publications waiting and queued.
	used int64
	// left is what the bound leaves of this sync.
	files int
	bytes int64
	puts  []item
	// missing is a folder not there yet: the first file brought makes it.
	missing bool
}

// item is a publication to make: a put of the file here with its content's sum and size, or a rm.
type item struct {
	rel  string
	rm   bool
	sha  string
	size int64
	solo bool
}

func run(cfg Config, rep *Report) error {
	if !cfg.Seed {
		ok, err := Seeded(cfg.State)
		if err != nil {
			return err
		}

		if !ok {
			return ErrSeedFirst
		}
	}

	st, err := ReadState(cfg.State)
	if err != nil {
		return err
	}

	s := &syncer{cfg: cfg, now: cfg.Now().UTC(), shelf: cfg.Shelf(), st: st, rep: rep, before: maps(st.Held), files: cfg.Limit.Files,
		bytes: cfg.Limit.Bytes}
	rep.PrevErr, rep.PrevGuard = st.Err, st.Guard

	if s.log, err = cfg.Space.Log(); err != nil {
		return err
	}

	if err := s.resolve(); err != nil {
		return err
	}

	// The copy is read after the outcomes: a publication the journal no longer holds landed in a view at least as new.
	s.cp = cfg.Space.Copy()
	s.readSpace()

	if err := s.walk(); err != nil {
		return err
	}

	if err := s.merge(); err != nil {
		return err
	}

	if err := s.publish(); err != nil {
		return err
	}

	s.st.Rev, s.st.Synced, s.st.Deferred = s.cp.Rev, s.now, rep.Deferred
	s.st.Err, s.st.ErrAt = rep.Err, time.Time{}

	if rep.Err != "" {
		s.st.ErrAt = s.now
	}

	rep.Rev, rep.Waiting = s.cp.Rev, len(s.st.Pending)

	for _, p := range sortedKeys(s.st.Held) {
		// What folder_skip leaves out is said by a dry run only, which is there to show what a sync would and would not carry.
		h := s.st.Held[p]
		if strings.HasPrefix(h.Why, skipWhy) && !cfg.Dry {
			continue
		}

		if b, ok := s.before[p]; !ok || !sameHeld(b, h) {
			rep.Held = append(rep.Held, HeldFile{Path: p, Held: h})
		}
	}

	if cfg.Dry {
		return nil
	}

	if err := s.st.write(cfg.State); err != nil {
		return err
	}

	return s.tidyJournal()
}

func maps(m map[string]Held) map[string]Held {
	out := make(map[string]Held, len(m))
	for k, v := range m {
		out[k] = v
	}

	return out
}

// sameHeld reports whether two holds are one: the same reason for the same file.
func sameHeld(a, b Held) bool {
	if a.Kind != b.Kind || a.Why != b.Why || a.SHA != b.SHA {
		return false
	}

	return a.SHA != "" || a.Size == b.Size && a.MTime == b.MTime
}

const skipWhy = "skipped by folder_skip"

// full is a path of the folder in the space.
func (s *syncer) full(rel string) string { return s.shelf + "/" + rel }

// resolve reads what came of each publication waiting: still in the journal, it waits; refused, the file is held here (or,
// refused with others, goes alone next); landed (the copy's log names its operation), the file's agreed content is what
// landed at its path; in none of them, it was never queued (a sync cut short before the journal took it) and is tried again.
func (s *syncer) resolve() error {
	byOp := map[string]space.Revision{}
	for _, r := range s.log {
		byOp[r.OpID] = r
	}

	ops := map[string][]string{}
	for rel, pe := range s.st.Pending {
		ops[pe.Op] = append(ops[pe.Op], rel)
	}

	j := s.cfg.Space.Journal()

	for _, id := range sortedKeys(ops) {
		paths := ops[id]

		e, err := j.Get(id)

		switch {
		case err == nil && e.Rejected == "":
			continue
		case err == nil:
			for _, rel := range paths {
				pe := s.st.Pending[rel]
				delete(s.st.Pending, rel)

				s.rep.Refused++

				if pe.SHA == "" {
					continue
				}

				if len(paths) > 1 {
					s.st.Solo[rel] = true

					continue
				}

				s.st.Held[rel] = Held{Kind: KindRefused, Why: "home refused it: " + e.Rejected, SHA: pe.SHA, Size: pe.Size, At: s.now}
			}
		case errors.Is(err, fs.ErrNotExist):
			r, landed := byOp[id]

			for _, rel := range paths {
				pe := s.st.Pending[rel]
				delete(s.st.Pending, rel)

				if !landed {
					continue
				}

				s.rep.Landed++

				for _, it := range r.Items {
					if it.Path != s.full(rel) {
						continue
					}

					switch {
					case it.Action == space.ActionPut && pe.SHA != "" && it.SHA256 == pe.SHA:
						s.st.Agreed[rel] = pe.SHA
					case it.Action == space.ActionRm && pe.SHA == "":
						delete(s.st.Agreed, rel)
					}
				}
			}
		default:
			return err
		}
	}

	return nil
}

// readSpace takes the shelf's files from the copy: those the folder carries, home's conflict copies on it, and what the shelf
// takes, with the publications that still wait.
func (s *syncer) readSpace() {
	s.space, s.copies = map[string]space.File{}, map[string]space.File{}
	prefix := s.shelf + "/"

	for _, f := range s.cp.Files {
		rel, ok := strings.CutPrefix(f.Path, prefix)
		if !ok {
			continue
		}

		s.used += f.Size

		switch {
		case hidden(rel) || skipped(s.cfg.Skip, rel) != "":
		case conflictName(rel):
			s.copies[rel] = f
		default:
			s.space[rel] = f
		}
	}

	for rel, pe := range s.st.Pending {
		if pe.SHA != "" {
			s.used += pe.Size - s.space[rel].Size
		}
	}
}

// take asks the bound for files and bytes; false when the sync has done its share.
func (s *syncer) take(files int, bytes int64) bool {
	if s.cfg.Limit == (Limit{}) {
		return true
	}

	if s.files < files || s.bytes < bytes {
		return false
	}

	s.files -= files
	s.bytes -= bytes

	return true
}

// walk reads the folder: each file it carries with its content's sum (read again only when its size or time changed), and
// each it holds and why. Dotfiles and dot folders, conflict copies, links and what is no regular file are not looked at.
func (s *syncer) walk() error {
	s.local = map[string]local{}
	root := s.cfg.Folder

	fi, err := os.Lstat(root)

	switch {
	case errors.Is(err, fs.ErrNotExist) && len(s.st.Agreed) > 0:
		// A folder gone (moved, renamed, its volume not mounted) is no removal of its files.
		return fmt.Errorf("%w: %s, which held %d agreed files, is not there (moved, renamed, or its volume not mounted): "+
			"nothing of it is read as removed, and the sync waits until it is back", ErrFolderGone, root, len(s.st.Agreed))
	case errors.Is(err, fs.ErrNotExist):
		s.missing = true
		s.st.Held, s.st.Cache = map[string]Held{}, map[string]Stamp{}

		return nil
	case err != nil:
		return err
	case fi.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("the seat folder %s is a symbolic link: the sync follows no link, make it a folder", root)
	case !fi.IsDir():
		return fmt.Errorf("the seat folder %s is not a folder", root)
	}

	carried := s.st.Held
	held := map[string]Held{}
	cache := map[string]Stamp{}

	hold := func(rel string, l *local, kind, why, sha string) {
		h := Held{Kind: kind, Why: why, SHA: sha, Size: l.size, MTime: l.mtime, At: s.now}
		if b, ok := s.before[rel]; ok && sameHeld(b, h) {
			h.At = b.At
		}

		l.held, held[rel] = &h, h
	}

	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			// A folder that does not read is no removal of what it holds: the sync stops until it reads.
			return fmt.Errorf("%w: %s: %w: nothing under it is read as removed, and the sync waits until it reads", ErrFolderGone, p, err)
		}

		if p == root {
			return nil
		}

		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}

		rel = filepath.ToSlash(rel)
		name := d.Name()

		if d.IsDir() {
			if strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}

			if g := skipped(s.cfg.Skip, rel); g != "" {
				held[rel+"/"] = Held{Kind: KindNotCarried, Why: skipWhy + " " + g, At: s.now}
				if b, ok := s.before[rel+"/"]; ok && b.Why == held[rel+"/"].Why {
					held[rel+"/"] = b
				}

				return filepath.SkipDir
			}

			return nil
		}

		if strings.HasPrefix(name, tmpPrefix) && strings.HasSuffix(name, ".tmp") {
			if info, err := d.Info(); err == nil && s.now.Sub(info.ModTime()) > tmpAge && !s.cfg.Dry {
				_ = os.Remove(p)
			}

			return nil
		}

		if !d.Type().IsRegular() || hidden(rel) || conflictName(rel) {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			// Gone between the listing and the look, or not readable: not known this time, never a removal.
			s.local[rel] = local{present: true, unknown: true}

			return nil
		}

		l := local{present: true, size: info.Size(), mtime: info.ModTime().UnixNano(), perm: info.Mode().Perm()}
		l.ctime, l.ino = inodeOf(info)

		if g := skipped(s.cfg.Skip, rel); g != "" {
			hold(rel, &l, KindNotCarried, skipWhy+" "+g, "")
			s.local[rel] = l

			return nil
		}

		if l.size > space.MaxFile {
			hold(rel, &l, KindNotCarried, fmt.Sprintf("too big: %s, and the space takes files of %s at most", space.FormatSize(l.size),
				space.FormatSize(space.MaxFile)), "")
			s.local[rel] = l

			return nil
		}

		if kind, ok := space.Archive(rel, nil); ok {
			hold(rel, &l, KindNotCarried, "an archive ("+kind+"): the space takes none", "")
			s.local[rel] = l

			return nil
		}

		if err := space.CheckPath(s.full(rel)); err != nil {
			hold(rel, &l, KindRefused, err.Error(), "")
			s.local[rel] = l

			return nil
		}

		if c, ok := s.st.Cache[rel]; ok && c.Size == l.size && c.MTime == l.mtime && c.CTime == l.ctime && c.Ino == l.ino {
			l.sha = c.SHA
			cache[rel] = c
		} else if !s.take(0, l.size) {
			l.unknown = true

			if ok {
				cache[rel] = c
			}
		} else if b, err := space.ReadSource(p); err != nil {
			l.unknown = true
		} else {
			l.sha = space.Sum(b)
			cache[rel] = Stamp{Size: l.size, MTime: l.mtime, CTime: l.ctime, Ino: l.ino, SHA: l.sha}

			if kind, ok := space.Archive(rel, b); ok {
				hold(rel, &l, KindNotCarried, "an archive ("+kind+"): the space takes none", l.sha)
			} else if found := space.Scan(b); len(found) > 0 {
				hold(rel, &l, KindRefused, (&space.ScanError{Path: rel, Findings: found}).Error(), l.sha)
			}
		}

		// A file held for its content stays held while its content is the same.
		if c, ok := carried[rel]; ok && l.held == nil && !l.unknown && c.SHA != "" && c.SHA == l.sha && c.Kind != KindFull &&
			c.Kind != KindUnwritable {
			hold(rel, &l, c.Kind, c.Why, c.SHA)
		}

		s.local[rel] = l

		return nil
	})
	if err != nil {
		return err
	}

	s.st.Held, s.st.Cache = held, cache

	return nil
}

// merge takes each file the way it changed since both sides last agreed: changed here, it is published; changed in the
// space, it is written here; changed on both, both are kept.
func (s *syncer) merge() error {
	keys := map[string]bool{}
	for rel := range s.local {
		keys[rel] = true
	}

	for rel := range s.space {
		keys[rel] = true
	}

	for rel := range s.st.Agreed {
		keys[rel] = true
	}

	guard := s.massRemoval(keys)

	for _, rel := range sortedKeys(keys) {
		if _, ok := s.st.Pending[rel]; ok {
			continue
		}

		l := s.local[rel]
		if l.unknown {
			s.rep.Deferred++

			continue
		}

		sf, inSpace := s.space[rel]
		agreed := s.st.Agreed[rel]

		there := ""
		if inSpace {
			there = sf.SHA256
		}

		if l.held != nil {
			// Held here: what the space changed meanwhile is kept beside it, never over it.
			if there != agreed {
				switch {
				case inSpace && there != l.sha:
					if ok, err := s.conflictCopy(rel, sf); err != nil || !ok {
						continue
					}

					s.st.Agreed[rel] = there
				case inSpace:
					s.st.Agreed[rel] = there
				default:
					delete(s.st.Agreed, rel)
				}
			}

			continue
		}

		here := ""
		if l.present {
			here = l.sha
		}

		switch {
		case here == there:
			s.agree(rel, here)
		case here == agreed:
			// Only the space changed it.
			if inSpace {
				s.pull(rel, sf, l)
			} else {
				s.removeHere(rel, agreed)
			}
		case there == agreed && !l.present && guard:
			// One of too many removals at once: held back, the file stays in the space and on the other nodes.
		case there == agreed:
			// Only this node changed it.
			s.queue(rel, l)
		case !l.present:
			// Removed here, changed in the space: the edit is kept.
			s.pull(rel, sf, l)
		case !inSpace:
			// Changed here, removed in the space: the edit is kept, published again.
			delete(s.st.Agreed, rel)
			s.queue(rel, l)
		default:
			// Changed on both sides: the version that landed first (the space's) takes the path, and this node's, which came
			// second, is kept beside it here. No version a node published and saw land is ever replaced by a later one that did
			// not see it.
			if s.keepOwnBeside(rel, l, sf) {
				s.pull(rel, sf, l)
			}
		}
	}

	// Home's conflict copy of a file of the folder that holds what the file holds now is no other version: it goes.
	for _, rel := range sortedKeys(s.copies) {
		base, ok := homeCopyOf(rel)
		if !ok {
			continue
		}

		if _, waits := s.st.Pending[rel]; waits {
			continue
		}

		if f, held := s.space[base]; held && f.SHA256 == s.copies[rel].SHA256 && s.take(1, 0) {
			s.puts = append(s.puts, item{rel: rel, rm: true})
		}
	}

	return nil
}

// Mass removal: more than half of the files agreed gone from the folder in one sync (at least massMin of them), or more than
// massMax, is taken for a folder emptied by mistake (a volume mounted empty, a move gone wrong), not for removals meant: none
// of them is published until the owner says so (Config.AllowRemovals: zmina seat folder seed <role> --allow-removals).
const (
	massMin = 3
	massMax = 100
)

// massRemoval counts the files agreed that are gone from the folder while the space still holds them as agreed, and says
// whether they are too many to publish as removals; the state says so (Guard) while they are.
func (s *syncer) massRemoval(keys map[string]bool) bool {
	n := 0

	for rel := range keys {
		l := s.local[rel]
		agreed := s.st.Agreed[rel]

		if _, waits := s.st.Pending[rel]; waits || l.present || agreed == "" || s.space[rel].SHA256 != agreed {
			continue
		}

		n++
	}

	s.st.Guard = ""

	if s.cfg.AllowRemovals || n < massMin || n*2 <= len(s.st.Agreed) && n <= massMax {
		return false
	}

	s.st.Guard = fmt.Sprintf("%d of the %d files agreed are gone from the folder at once: their removal is not published (a folder "+
		"emptied by mistake, a volume mounted empty, looks the same); they stay in the space and on the other nodes. Put them back, "+
		"or, if the removal is meant: zmina seat folder seed %s --allow-removals", n, len(s.st.Agreed), s.cfg.Author.Role)
	s.rep.Guard = s.st.Guard

	return true
}

// refund gives the bound back what a step took and did not do.
func (s *syncer) refund(files int, bytes int64) {
	if s.cfg.Limit != (Limit{}) {
		s.files += files
		s.bytes += bytes
	}
}

// errChanged is a file here that changed between the sync's look and its write: the next sync takes it as it is then.
var errChanged = errors.New("changed meanwhile")

// cannotWrite holds a file of the space the sync could not write (or remove) here, with why, said once and warned of by doctor;
// one that changed meanwhile is the next sync's, silently. The bound gets back what the step took.
func (s *syncer) cannotWrite(rel, sha string, size int64, err error) {
	s.refund(1, size)

	if errors.Is(err, errChanged) {
		return
	}

	h := Held{Kind: KindUnwritable, Why: err.Error(), SHA: sha, Size: size, At: s.now}
	if b, ok := s.before[rel]; ok && sameHeld(b, h) {
		h.At = b.At
	}

	s.st.Held[rel] = h
}

var homeCopyRe = regexp.MustCompile(`^(.+)\.conflict-[0-9a-f]{32}$`)

// homeCopyOf is the path home's conflict copy rel stands beside.
func homeCopyOf(rel string) (string, bool) {
	m := homeCopyRe.FindStringSubmatch(rel)
	if m == nil {
		return "", false
	}

	return m[1], true
}

func (s *syncer) agree(rel, sha string) {
	if sha == "" {
		delete(s.st.Agreed, rel)
	} else {
		s.st.Agreed[rel] = sha
	}
}

// queue makes the file's publication: its rm when it is gone here, else a put of it, which the shelf's cap may hold back.
func (s *syncer) queue(rel string, l local) {
	if !l.present {
		if s.take(1, 0) {
			s.puts = append(s.puts, item{rel: rel, rm: true})
		} else {
			s.rep.Deferred++
		}

		return
	}

	grow := l.size - s.space[rel].Size
	if s.cfg.Max > 0 && grow > 0 && s.used+grow > s.cfg.Max {
		h := Held{Kind: KindFull, Why: fmt.Sprintf("the shelf %s/ holds %s of its %s (folder_max), and this file would take it past",
			s.shelf, space.FormatSize(s.used), space.FormatSize(s.cfg.Max)), SHA: l.sha, Size: l.size, At: s.now}
		if b, ok := s.before[rel]; ok && b.Kind == KindFull && b.SHA == l.sha {
			h.Why, h.At = b.Why, b.At
		}

		s.st.Held[rel] = h

		return
	}

	if !s.take(1, l.size) {
		s.rep.Deferred++

		return
	}

	s.used += grow
	s.puts = append(s.puts, item{rel: rel, sha: l.sha, size: l.size, solo: s.st.Solo[rel]})
}

// pull writes the space's file here: in place of the file the sync found (its content checked again just before), or
// where none was (never over one made meanwhile).
func (s *syncer) pull(rel string, f space.File, l local) {
	if !s.take(1, f.Size) {
		s.rep.Deferred++

		return
	}

	if s.cfg.Dry {
		s.rep.Wrote = append(s.rep.Wrote, rel)

		return
	}

	data, err := s.readCopy(f)
	if err != nil {
		// The copy moved on under the sync (a refresh replaced the view): the next sync reads the new one.
		s.refund(1, f.Size)

		return
	}

	expect := ""
	if l.present {
		expect = l.sha
	}

	if err := s.place(rel, data, l, expect); err != nil {
		s.cannotWrite(rel, f.SHA256, f.Size, err)

		return
	}

	s.st.Agreed[rel] = f.SHA256
	s.rep.Wrote = append(s.rep.Wrote, rel)
}

// removeHere removes the file the space removed, when it is still the content both last agreed on.
func (s *syncer) removeHere(rel, agreed string) {
	if !s.take(1, 0) {
		s.rep.Deferred++

		return
	}

	if s.cfg.Dry {
		s.rep.Deleted = append(s.rep.Deleted, rel)

		return
	}

	p := filepath.Join(s.cfg.Folder, filepath.FromSlash(rel))
	if sumOf(p) != agreed {
		s.refund(1, 0)

		return
	}

	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.cannotWrite(rel, "", 0, fmt.Errorf("the space removed it, and it cannot be removed here: %w", err))

		return
	}

	delete(s.st.Agreed, rel)
	delete(s.st.Cache, rel)
	s.rep.Deleted = append(s.rep.Deleted, rel)
}

// conflictCopy keeps the space's version of rel beside the file held here, after the node and time of the revision that made
// it. It reports whether the version is kept here.
func (s *syncer) conflictCopy(rel string, f space.File) (bool, error) {
	node, at := "space", s.now

	for i := len(s.log) - 1; i >= 0; i-- {
		if slices.ContainsFunc(s.log[i].Items, func(it space.Item) bool {
			return it.Path == s.full(rel) && it.SHA256 == f.SHA256 && it.Action != space.ActionRm
		}) {
			node, at = s.log[i].Node, s.log[i].At

			break
		}
	}

	return s.keepBeside(rel, f.SHA256, f.Size, node, at, "", func() ([]byte, error) { return s.readCopy(f) })
}

// keepOwnBeside keeps this node's version of rel beside it, before the space's takes the path: the space's landed first. It
// reports whether this node's is kept (only then is the path written over).
func (s *syncer) keepOwnBeside(rel string, l local, over space.File) bool {
	by := "space"

	for i := len(s.log) - 1; i >= 0; i-- {
		if slices.ContainsFunc(s.log[i].Items, func(it space.Item) bool { return it.Path == s.full(rel) && it.SHA256 == over.SHA256 }) {
			by = s.log[i].Node

			break
		}
	}

	ok, err := s.keepBeside(rel, l.sha, l.size, s.cfg.Author.Node, s.now, by, func() ([]byte, error) {
		b, err := space.ReadSource(filepath.Join(s.cfg.Folder, filepath.FromSlash(rel)))
		if err == nil && space.Sum(b) != l.sha {
			err = errChanged
		}

		return b, err
	})

	return err == nil && ok
}

// keepBeside writes a version of rel (sha, size, read by content) beside it, name.conflict-<node>-<time>.ext after the node
// whose version it is and when; over is the node whose version keeps the path, when it is not the file here. A copy of that
// content already beside it (a sync cut short after writing it) is the copy: none is written twice. It reports whether the
// version is kept here.
func (s *syncer) keepBeside(rel, sha string, size int64, node string, at time.Time, over string, content func() ([]byte, error)) (bool, error) {
	if !s.take(1, size) {
		s.rep.Deferred++

		return false, nil
	}

	f := space.File{SHA256: sha, Size: size}

	dir := filepath.Join(s.cfg.Folder, filepath.FromSlash(path.Dir(rel)))
	ext := path.Ext(rel)
	stem := strings.TrimSuffix(path.Base(rel), ext) + ".conflict-"

	if names, err := os.ReadDir(dir); err == nil {
		for _, n := range names {
			if strings.HasPrefix(n.Name(), stem) && strings.HasSuffix(n.Name(), ext) && n.Type().IsRegular() &&
				sumOf(filepath.Join(dir, n.Name())) == f.SHA256 {
				return true, nil
			}
		}
	}

	name := ""

	for n := 1; n < 1000 && name == ""; n++ {
		cand := stem + node + "-" + at.UTC().Format("20060102-150405")
		if n > 1 {
			cand += fmt.Sprintf("-%d", n)
		}

		cand += ext
		if _, err := os.Lstat(filepath.Join(dir, cand)); errors.Is(err, fs.ErrNotExist) {
			name = cand
		}
	}

	if name == "" {
		return false, fmt.Errorf("no free name for a conflict copy of %s", rel)
	}

	cp := path.Join(path.Dir(rel), name)
	c := ConflictCopy{Path: rel, Copy: cp, From: node, Over: over, At: s.now}

	if s.cfg.Dry {
		s.rep.Conflicts = append(s.rep.Conflicts, c)

		return true, nil
	}

	data, err := content()
	if err != nil {
		s.refund(1, size)

		return false, err
	}

	if err := s.place(cp, data, local{}, ""); err != nil {
		s.cannotWrite(rel, sha, size, fmt.Errorf("its other version cannot be kept beside it as %s: %w", cp, err))

		return false, err
	}

	s.st.Conflicts = append(s.st.Conflicts, c)
	if len(s.st.Conflicts) > maxConflicts {
		s.st.Conflicts = s.st.Conflicts[len(s.st.Conflicts)-maxConflicts:]
	}

	s.rep.Conflicts = append(s.rep.Conflicts, c)

	return true, nil
}

// readCopy is the content of the copy's file f, checked against its size and SHA-256.
func (s *syncer) readCopy(f space.File) ([]byte, error) {
	if s.cp.Dir == "" {
		return nil, errors.New("no copy of the space")
	}

	b, err := os.ReadFile(filepath.Join(s.cp.Dir, filepath.FromSlash(f.Path)))
	if err != nil {
		return nil, err
	}

	if int64(len(b)) != f.Size || space.Sum(b) != f.SHA256 {
		return nil, fmt.Errorf("%s: the copy does not hold what its view names", f.Path)
	}

	return b, nil
}

// sumOf is the SHA-256 of the regular file at p, empty when there is none.
func sumOf(p string) string {
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return ""
	}

	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}

	return space.Sum(b)
}

// place writes data at rel in the folder, whole: a hidden file beside it first, which then takes the name. With expect empty
// it takes a name nothing holds (never over a file made meanwhile); else the file there must still be expect's content. The
// folders on the way are made as the folder is (never through a link); a new file is 0644, or 0600 in a folder others may not
// read, and a file written over keeps its mode.
func (s *syncer) place(rel string, data []byte, was local, expect string) error {
	root := s.cfg.Folder

	if s.missing {
		if err := os.MkdirAll(root, 0o755); err != nil {
			return err
		}

		s.missing = false
	}

	rfi, err := os.Lstat(root)
	if err != nil {
		return err
	}

	if !rfi.IsDir() {
		return fmt.Errorf("%s is not a folder", root)
	}

	dirPerm := rfi.Mode().Perm()
	perm := fs.FileMode(0o600)

	if dirPerm&0o044 != 0 {
		perm = 0o644
	}

	if was.present && was.perm != 0 {
		perm = was.perm & 0o666
	}

	dir := root

	for seg := range strings.SplitSeq(path.Dir(rel), "/") {
		if seg == "." {
			continue
		}

		dir = filepath.Join(dir, seg)

		fi, err := os.Lstat(dir)

		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := os.Mkdir(dir, dirPerm|0o700); err != nil {
				return err
			}
		case err != nil:
			return err
		case !fi.IsDir():
			return fmt.Errorf("%s is a file where a folder goes", strings.TrimPrefix(filepath.ToSlash(strings.TrimPrefix(dir, root)), "/"))
		}
	}

	target := filepath.Join(root, filepath.FromSlash(rel))

	tmp, err := os.CreateTemp(dir, tmpPrefix+"*.tmp")
	if err != nil {
		return err
	}

	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()

		return err
	}

	if !fsx.NoSync {
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()

			return err
		}
	}

	if err := tmp.Close(); err != nil {
		return err
	}

	if err := os.Chmod(name, perm); err != nil {
		return err
	}

	if expect == "" {
		if err := os.Link(name, target); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return taken(dir, path.Base(rel))
			}

			return err
		}

		// The temporary name goes before the file's stamp is taken: its removal moves the file's change time.
		_ = os.Remove(name)
	} else {
		if fi, err := os.Lstat(target); err == nil && fi.IsDir() {
			return fmt.Errorf("a folder is where %s goes", rel)
		}

		if sumOf(target) != expect {
			return errChanged
		}

		if err := os.Rename(name, target); err != nil {
			return err
		}
	}

	if err := fsx.SyncDir(dir); err != nil {
		return err
	}

	if fi, err := os.Lstat(target); err == nil {
		ctime, ino := inodeOf(fi)
		s.st.Cache[rel] = Stamp{Size: fi.Size(), MTime: fi.ModTime().UnixNano(), CTime: ctime, Ino: ino, SHA: space.Sum(data)}
	}

	return nil
}

// taken says why a name the sync writes is taken in dir: a file made there meanwhile (errChanged: the next sync takes it), a
// folder, or a file of the same letters in another case on a disk that does not tell them apart (neither goes by itself).
func taken(dir, name string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}

	for _, e := range entries {
		switch {
		case e.Name() == name && e.IsDir():
			return fmt.Errorf("a folder is where %s goes", name)
		case e.Name() == name:
			return errChanged
		case strings.EqualFold(e.Name(), name):
			return fmt.Errorf("%s holds this name in another case here, and this disk does not tell the two apart", e.Name())
		}
	}

	return errChanged
}

// publish hands what is queued to the space's journal: each file whose publication with others home refused alone, the rest
// together, at most space.MaxItems and opBytes a publication.
func (s *syncer) publish() error {
	var group []item

	var size int64

	flush := func() error {
		if len(group) == 0 {
			return nil
		}

		err := s.publishGroup(group)
		group, size = nil, 0

		return err
	}

	for _, it := range s.puts {
		if it.solo {
			if err := s.publishGroup([]item{it}); err != nil {
				return err
			}

			continue
		}

		if len(group) >= space.MaxItems || size+it.size > opBytes {
			if err := flush(); err != nil {
				return err
			}
		}

		group = append(group, it)
		size += it.size
	}

	return flush()
}

// publishGroup journals one publication of items. Each file waits in the state under the publication's id before the journal
// takes it, so a sync cut short between them finds it in neither and tries it again, and never queues it twice. A file whose
// content changed since it was read waits for the next sync. A publication the space's rules refuse is tried a file at a time:
// the file refused is held here; one the space cannot take for now (it is full) waits for the next sync.
func (s *syncer) publishGroup(items []item) error {
	if s.cfg.Dry {
		for _, it := range items {
			s.rep.Queued = append(s.rep.Queued, change(it))
		}

		return nil
	}

	op := space.Operation{V: space.Version, OpID: space.NewOpID(), Org: s.cfg.Space.Name}
	blobs := map[string][]byte{}

	var took []item

	for _, it := range items {
		if it.rm {
			op.Items = append(op.Items, space.Item{Action: space.ActionRm, Path: s.full(it.rel)})
			took = append(took, it)

			continue
		}

		b, err := space.ReadSource(filepath.Join(s.cfg.Folder, filepath.FromSlash(it.rel)))
		if err != nil || space.Sum(b) != it.sha {
			continue
		}

		blobs[it.sha] = b
		op.Items = append(op.Items, space.Item{Action: space.ActionPut, Path: s.full(it.rel), SHA256: it.sha, Size: it.size})
		took = append(took, it)
	}

	if len(took) == 0 {
		return nil
	}

	for _, it := range took {
		s.st.Pending[it.rel] = Pending{Op: op.OpID, SHA: it.sha, Size: it.size, Since: s.now}
	}

	if err := s.st.write(s.cfg.State); err != nil {
		return err
	}

	// The publication is based on the revision the sync decided on, never a later one a refresh brought meanwhile: home then
	// judges what another node changed since as the conflict it is.
	beforePublish()

	_, err := publishOn(s.cfg.Space, s.cfg.Author, op, blobs, s.cfg.Budget, s.cp.Rev)

	// The journal took it and a later step failed (the usage read after it): it is queued all the same, and never queued twice.
	if err != nil {
		if e, gerr := s.cfg.Space.Journal().Get(op.OpID); gerr == nil && e.Rejected == "" {
			err = nil
		}
	}

	if err == nil {
		for _, it := range took {
			delete(s.st.Solo, it.rel)
			s.rep.Queued = append(s.rep.Queued, change(it))
		}

		return nil
	}

	for _, it := range took {
		delete(s.st.Pending, it.rel)
	}

	if !refusal(err) {
		s.rep.Err = err.Error()

		return s.st.write(s.cfg.State)
	}

	if len(took) > 1 {
		for _, it := range took {
			if err := s.publishGroup([]item{it}); err != nil {
				return err
			}
		}

		return nil
	}

	if it := took[0]; !it.rm {
		kind := KindRefused

		var ae *space.ArchiveError
		if errors.As(err, &ae) || errors.Is(err, space.ErrTooBig) {
			kind = KindNotCarried
		}

		s.st.Held[it.rel] = Held{Kind: kind, Why: err.Error(), SHA: it.sha, Size: it.size, At: s.now}
	}

	return s.st.write(s.cfg.State)
}

func change(it item) Change {
	if it.rm {
		return Change{Path: it.rel, Action: space.ActionRm}
	}

	return Change{Path: it.rel, Action: space.ActionPut, Size: it.size}
}

// refusal reports whether err is the space refusing the publication by its rules (the file, its path), rather than for now.
func refusal(err error) bool {
	var (
		pe *space.PathError
		se *space.ScanError
		ae *space.ArchiveError
	)

	return errors.As(err, &pe) || errors.As(err, &se) || errors.As(err, &ae) || errors.Is(err, space.ErrTooBig)
}

// tidyJournal forgets the refused publications of this folder whose refusal the state holds: they are no publication any more.
func (s *syncer) tidyJournal() error {
	j := s.cfg.Space.Journal()

	rejected, err := j.Rejected()
	if err != nil {
		return err
	}

	waits := map[string]bool{}
	for _, pe := range s.st.Pending {
		waits[pe.Op] = true
	}

	for _, e := range rejected {
		if e.Op.Export || waits[e.Op.OpID] || e.Meta.Crew != s.cfg.Author.Crew || e.Meta.Node != s.cfg.Author.Node {
			continue
		}

		if len(e.Op.Items) == 0 || slices.ContainsFunc(e.Op.Items, func(it space.Item) bool { return !strings.HasPrefix(it.Path, s.shelf+"/") }) {
			continue
		}

		if err := j.Forget(e.Op.OpID); err != nil {
			return err
		}
	}

	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}

	sort.Strings(out)

	return out
}
