package space

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/org"
)

// Home is the space on its home node, the node its declaration names: the history (history.git, a bare repository
// only home writes), what each publication came to (ops/<op_id>.json), the files of the head with their SHA-256
// (manifests/<rev>.json) and the content uploaded for publications not yet decided (incoming/<node>/<op_id>/).
type Home struct {
	Org string
	Dir string
}

// Home is the space's home part, used on the node that is its home.
func (o Org) Home() Home { return Home{Org: o.Name, Dir: filepath.Join(o.Dir, "home")} }

func (h Home) repo() string { return filepath.Join(h.Dir, "history.git") }

// MaxFiles is how many files a space holds at most: every node keeps the list of them, and gets it whole on a refresh.
const MaxFiles = 50000

// Caller is who asks home for something: the node the session proved and the crew it speaks for (the declaration must
// bind that crew to that node), and the role it reports, as data.
type Caller struct {
	Node string
	Crew string
	Role string
}

// String is the caller as history's author text: role@node/crew. It is text, never identity.
func (c Caller) String() string { return reportedRole(c.Role) + "@" + c.Node + "/" + c.Crew }

var roleRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// reportedRole is a role as a caller reported it, when it can name one; "unknown" when not.
func reportedRole(r string) string {
	if roleRe.MatchString(r) {
		return r
	}

	return "unknown"
}

// AdmitError is a caller home does not serve: its node is not bound to its crew by the declaration, its crew is not a
// member, or this node is not home. It is no answer about the publication: the publication waits.
type AdmitError struct{ Err error }

func (e *AdmitError) Error() string { return e.Err.Error() }
func (e *AdmitError) Unwrap() error { return e.Err }

// Admit says whether home, on node here, serves c in the organization d declares: here is d's home, c's crew is a
// member and d binds it to c's node. It is checked for every read and every write, against the declaration home holds now.
func Admit(d org.Declaration, here string, c Caller) error {
	if d.Home != here {
		return &AdmitError{fmt.Errorf("this node (%s) is not the home of organization %s rev %d: its home is %s", here, d.Name, d.Rev, d.Home)}
	}

	if err := org.Member(d, org.Side{Crew: c.Crew, Node: c.Node}); err != nil {
		return &AdmitError{err}
	}

	return nil
}

// Budget is the budget of the space d declares: its space_max, else the default.
func Budget(d org.Declaration) int64 {
	if d.SpaceMax > 0 {
		return d.SpaceMax
	}

	return DefaultBudget
}

// What home says of a publication (Outcome.Status).
const (
	// Landed: it is in the history at Rev.
	Landed = "landed"
	// Refused: nothing of it landed, and nothing will: Reason says why.
	Refused = "refused"
	// Need: home holds the operation and needs the content of Need before it decides. Never kept.
	Need = "need"
)

// Outcome is what came of a publication at home. An op_id has one outcome, kept: the same operation again gets it back
// (Replayed), another operation under that id is refused.
type Outcome struct {
	V        int       `json:"v"`
	OpID     string    `json:"op_id"`
	Hash     string    `json:"hash"`
	Status   string    `json:"status"`
	Rev      string    `json:"rev,omitempty"`
	Reason   string    `json:"reason,omitempty"`
	Node     string    `json:"node,omitempty"`
	Crew     string    `json:"crew,omitempty"`
	At       time.Time `json:"at"`
	Replayed bool      `json:"replayed,omitempty"`
	// Need, with Status Need, are the contents home waits for, and how much of each it holds.
	Need []Want `json:"need,omitempty"`
	// Conflicts, with Status Landed, are the paths another node or crew changed after the publication's base, and what
	// home did with each.
	Conflicts []Conflict `json:"conflicts,omitempty"`
}

// Want is content home needs: its SHA-256, its size, and how many of its bytes home holds already.
type Want struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Have   int64  `json:"have"`
}

// File is one file of a revision: its path, size and SHA-256.
type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// HeadInfo is the space as home has it: its head, the size of the history it keeps, and the files of the head.
type HeadInfo struct {
	Rev     string `json:"rev"`
	History int64  `json:"history"`
	Files   []File `json:"files"`
}

// manifestEntry is a file of the head as home keeps it: what a client sees, and its Git object.
type manifestEntry struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	OID    string `json:"oid"`
}

// Revision is one revision of the history as clients get it: who published it (the role reported; node and crew as home
// admitted them), when home took it, and what changed.
type Revision struct {
	Rev    string    `json:"rev"`
	Parent string    `json:"parent,omitempty"`
	OpID   string    `json:"op_id"`
	Role   string    `json:"role"`
	Node   string    `json:"node"`
	Crew   string    `json:"crew"`
	At     time.Time `json:"at"`
	Items  []Item    `json:"items"`
	// Conflicts are the paths another changed after the publication's base, and what home did with each; Items are
	// what the revision changed once they were settled.
	Conflicts []Conflict `json:"conflicts,omitempty"`
}

// revisionMeta is what a commit's message carries, on its last line after metaPrefix.
type revisionMeta struct {
	V     int       `json:"v"`
	OpID  string    `json:"op_id"`
	Hash  string    `json:"hash"`
	Role  string    `json:"role"`
	Node  string    `json:"node"`
	Crew  string    `json:"crew"`
	At    time.Time `json:"at"`
	Items []Item    `json:"items"`
	// Conflicts are as Revision's.
	Conflicts []Conflict `json:"conflicts,omitempty"`
}

const metaPrefix = "zmina-space "

// Blobs gives the content of a put by its SHA-256; content it does not hold is fs.ErrNotExist.
type Blobs func(sum string) ([]byte, error)

// lock holds home while fn runs: one publication at a time decides and moves the head.
func (h Home) lock(fn func() error) error {
	if err := fsx.MkdirAll(h.Dir, 0o700); err != nil {
		return err
	}

	path := filepath.Join(h.Dir, "lock")

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	deadline := time.Now().Add(time.Minute)

	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}

		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}

		if time.Now().After(deadline) {
			return fmt.Errorf("%s is held by another zmina", path)
		}

		time.Sleep(50 * time.Millisecond)
	}

	defer func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }()

	return fn()
}

func (h Home) outcomePath(id string) string { return filepath.Join(h.Dir, "ops", id+".json") }

// outcome is what home keeps for op id, fs.ErrNotExist for none.
func (h Home) outcome(id string) (Outcome, error) {
	raw, err := os.ReadFile(h.outcomePath(id))
	if err != nil {
		return Outcome{}, err
	}

	var o Outcome
	if err := json.Unmarshal(raw, &o); err != nil {
		return Outcome{}, fmt.Errorf("%s: %w", h.outcomePath(id), err)
	}

	return o, nil
}

func (h Home) keep(o Outcome) error {
	if err := fsx.MkdirAll(filepath.Dir(h.outcomePath(o.OpID)), 0o700); err != nil {
		return err
	}

	raw, err := json.MarshalIndent(o, "", "  ")
	if err != nil {
		return err
	}

	return fsx.WriteFile(h.outcomePath(o.OpID), append(raw, '\n'), 0o600)
}

// repair makes sure the head's publication has its outcome kept: a crash between the head's move and that write leaves it
// out, and the next publication writes it before anything else. It returns the head.
func (h Home) repair(ctx context.Context) (string, error) {
	head, err := h.head(ctx)
	if err != nil || head == "" {
		return head, err
	}

	m, err := h.meta(ctx, head)
	if err != nil {
		return "", err
	}

	if !ValidOpID(m.OpID) {
		return head, nil
	}

	if _, err := h.outcome(m.OpID); !errors.Is(err, fs.ErrNotExist) {
		return head, err
	}

	return head, h.keep(Outcome{V: Version, OpID: m.OpID, Hash: m.Hash, Status: Landed, Rev: head, Node: m.Node, Crew: m.Crew, At: m.At,
		Conflicts: m.Conflicts})
}

func (h Home) incoming(node, id string) string { return filepath.Join(h.Dir, "incoming", node, id) }

// Publish decides an operation c sent (raw, its encoding) on node here, the space's home, against the declaration d home
// holds: it lands whole in a new revision, or is refused whole, or home needs its content first (Status Need: the content
// is given to Stage, then Publish is asked again). blobs gives content the caller has already handed over, besides what
// Stage holds. A caller home does not serve is an AdmitError and nothing is decided. A landed or refused outcome is kept:
// the same operation again gets it back, another under its id is refused.
func (h Home) Publish(ctx context.Context, d org.Declaration, here string, c Caller, raw []byte, blobs Blobs) (Outcome, error) {
	if err := Admit(d, here, c); err != nil {
		return Outcome{}, err
	}

	op, err := Decode(raw)
	if err != nil {
		return Outcome{}, err
	}

	hash, err := op.Hash()
	if err != nil {
		return Outcome{}, err
	}

	var out Outcome

	err = h.lock(func() error {
		if err := h.initRepo(ctx); err != nil {
			return err
		}

		head, err := h.repair(ctx)
		if err != nil {
			return err
		}

		if have, err := h.outcome(op.OpID); err == nil {
			if have.Hash != hash {
				out = Outcome{V: Version, OpID: op.OpID, Hash: hash, Status: Refused, At: now(),
					Reason: fmt.Sprintf("operation %s: %v", op.OpID, ErrOpConflict)}

				return nil
			}

			have.Replayed = true
			out = have

			return nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}

		h.sweep()

		out, err = h.decide(ctx, d, c, op, raw, hash, head, blobs)

		return err
	})

	return out, err
}

// refusal is a reason home refuses a publication for good.
type refusal struct{ why string }

func (r refusal) Error() string { return r.why }

func refuse(err error) error { return refusal{why: err.Error()} }

// decide is Publish under the lock, once the operation has no outcome yet.
func (h Home) decide(ctx context.Context, d org.Declaration, c Caller, op Operation, raw []byte, hash, head string, blobs Blobs) (Outcome, error) {
	base := Outcome{V: Version, OpID: op.OpID, Hash: hash, Node: c.Node, Crew: c.Crew}

	settle := func(o Outcome) (Outcome, error) {
		o.At = now()
		if err := h.keep(o); err != nil {
			return Outcome{}, err
		}

		_ = os.RemoveAll(h.incoming(c.Node, op.OpID))

		return o, nil
	}

	manifest, err := h.manifest(ctx, head)
	if err != nil {
		return Outcome{}, err
	}

	pl, u, add, err := h.check(ctx, d, c, op, head, manifest)
	if err != nil {
		if r, ok := errors.AsType[refusal](err); ok {
			base.Status, base.Reason = Refused, r.why

			return settle(base)
		}

		return Outcome{}, err
	}

	content, need, err := h.content(op, c, blobs)
	if err != nil {
		if r, ok := errors.AsType[refusal](err); ok {
			base.Status, base.Reason = Refused, r.why

			return settle(base)
		}

		return Outcome{}, err
	}

	if len(need) > 0 {
		// The operation waits beside the content it needs: Stage takes only what it names, and from now on it holds
		// room for all of it in staging (waiting), so uploads that interleave never pass what this decision counted.
		if err := u.Stages(d.Name, Budget(d), reserve(op, raw), add > 0); err != nil {
			base.Status, base.Reason = Refused, err.Error()

			return settle(base)
		}

		dir := h.incoming(c.Node, op.OpID)
		if err := fsx.MkdirAll(dir, 0o700); err != nil {
			return Outcome{}, err
		}

		if err := fsx.WriteFile(filepath.Join(dir, opFile), raw, 0o600); err != nil {
			return Outcome{}, err
		}

		base.Status, base.Need, base.At = Need, need, now()

		return base, nil
	}

	rev, err := h.land(ctx, c, op, hash, head, manifest, pl, content)
	if err != nil {
		return Outcome{}, err
	}

	base.Status, base.Rev, base.Conflicts = Landed, rev, pl.conflicts

	return settle(base)
}

// check is every check of a publication that needs no content: the caller's shelves, the conflicts since its base and
// how they land (resolve), the paths against the head, the count of files and the budget. A refusal is a refusal value;
// any other error is home's. It returns how the publication lands, the space's usage but for it, and what landing it
// adds.
func (h Home) check(ctx context.Context, d org.Declaration, c Caller, op Operation, head string, manifest map[string]manifestEntry) (plan, Usage, int64, error) {
	if op.Org != d.Name {
		return plan{}, Usage{}, 0, refuse(fmt.Errorf("operation %s is for organization %s, not %s", op.OpID, op.Org, d.Name))
	}

	for _, it := range op.Items {
		for _, p := range []string{it.Path, it.From} {
			if p == "" {
				continue
			}

			if err := op.CheckAuthor(c.Crew, c.Node, p); err != nil {
				return plan{}, Usage{}, 0, refuse(err)
			}
		}

		if it.Action != ActionRm {
			if err := CheckTarget(it.Path); err != nil {
				return plan{}, Usage{}, 0, refuse(err)
			}
		}

		if it.Action == ActionMv {
			if kind, ok := Archive(it.Path, nil); ok {
				return plan{}, Usage{}, 0, refuse(&ArchiveError{Path: it.Path, Kind: kind})
			}
		}
	}

	pl, err := h.resolve(ctx, op, head, c, manifest)
	if err != nil {
		return plan{}, Usage{}, 0, err
	}

	// Each path the planned items touch is touched once: two that meet (two conflict copies of one name, should that ever
	// be) would land one over the other, so nothing of the publication lands.
	touched := map[string]string{}

	for _, it := range pl.items {
		if err := CheckPath(it.Path); err != nil {
			return plan{}, Usage{}, 0, refuse(err)
		}

		for _, q := range []string{it.Path, it.From} {
			if q == "" {
				continue
			}

			if prev, ok := touched[fold(q)]; ok {
				return plan{}, Usage{}, 0, refuse(fmt.Errorf("conflict: %q and %q would land at the same path once its conflicts are settled: "+
					"nothing of it lands", prev, q))
			}

			touched[fold(q)] = q
		}
	}

	files := map[string]int64{}
	for p, e := range manifest {
		files[p] = e.Size
	}

	tree := NewTree(files)
	if err := tree.Apply(pl.op(op.OpID)); err != nil {
		return plan{}, Usage{}, 0, refuse(err)
	}

	if n := len(tree.files); n > MaxFiles {
		return plan{}, Usage{}, 0, refuse(fmt.Errorf("the space would hold %d files, and it holds %d at most", n, MaxFiles))
	}

	u, err := h.usage(op.OpID, c.Node, manifest)
	if err != nil {
		return plan{}, Usage{}, 0, err
	}

	// What landing it adds is the space as it would be after, not the put bytes once: the live tree's change (a rm
	// gives back), and each content history does not hold yet, which history keeps beside the live copy for good.
	held := map[string]bool{}
	for _, e := range manifest {
		held[e.SHA256] = true
	}

	for sum := range pl.oids {
		held[sum] = true
	}

	add := tree.Size() - NewTree(files).Size() + NewContent(pl.op(op.OpID), func(sum string) bool { return held[sum] })

	// A publication that does not grow the space is always taken: a full space can still be tidied.
	if add <= 0 {
		return pl, u, add, nil
	}

	if err := u.Fits(d.Name, Budget(d), add); err != nil {
		return plan{}, Usage{}, 0, refuse(err)
	}

	return pl, u, add, nil
}

// content reads and checks what the puts of op carry: from blobs, else from what Stage holds for the caller. Content
// still missing is need; content that is not what the operation names, an archive, or a secret is a refusal.
func (h Home) content(op Operation, c Caller, blobs Blobs) (map[string][]byte, []Want, error) {
	out := map[string][]byte{}

	var need []Want

	for _, it := range op.Items {
		if it.Action != ActionPut {
			continue
		}

		if _, ok := out[it.SHA256]; ok {
			continue
		}

		b, err := h.blob(op.OpID, c, it.SHA256, blobs)
		if errors.Is(err, fs.ErrNotExist) {
			if !slicesContainsWant(need, it.SHA256) {
				need = append(need, Want{SHA256: it.SHA256, Size: it.Size, Have: h.staged(c.Node, op.OpID, it.SHA256)})
			}

			continue
		}

		if err != nil {
			return nil, nil, err
		}

		if int64(len(b)) != it.Size || Sum(b) != it.SHA256 {
			return nil, nil, refuse(fmt.Errorf("the content of %s is not the %s bytes of sha256 %s it names", it.Path, FormatSize(it.Size), it.SHA256))
		}

		if int64(len(b)) > MaxFile {
			return nil, nil, refuse(tooBig(it.Path, int64(len(b))))
		}

		if kind, ok := Archive(it.Path, b); ok {
			return nil, nil, refuse(&ArchiveError{Path: it.Path, Kind: kind})
		}

		if found := Scan(b); len(found) > 0 {
			return nil, nil, refuse(&ScanError{Path: it.Path, Findings: found})
		}

		out[it.SHA256] = b
	}

	return out, need, nil
}

func slicesContainsWant(ws []Want, sum string) bool {
	for _, w := range ws {
		if w.SHA256 == sum {
			return true
		}
	}

	return false
}

// blob is the content sum of a put: from blobs when given, else what Stage holds whole.
func (h Home) blob(id string, c Caller, sum string, blobs Blobs) ([]byte, error) {
	if blobs != nil {
		b, err := blobs(sum)
		if !errors.Is(err, fs.ErrNotExist) {
			return b, err
		}
	}

	return os.ReadFile(filepath.Join(h.incoming(c.Node, id), sum))
}

// staged is how many bytes of sum Stage holds for op id of node.
func (h Home) staged(node, id, sum string) int64 {
	if fi, err := os.Stat(filepath.Join(h.incoming(node, id), sum)); err == nil {
		return fi.Size()
	}

	if fi, err := os.Stat(filepath.Join(h.incoming(node, id), sum+".part")); err == nil {
		return fi.Size()
	}

	return 0
}

// StageMax is the most content one Stage carries: a transfer goes in chunks of at most this, each checked.
const StageMax = 4 << 20

// Stage takes a chunk of content a publication home holds needs: data at offset of the content sum, whose size the
// operation names. It returns how many bytes of it home now holds; a chunk that does not start where home's copy ends
// is not written, and the answer says where to go on from. A content is checked against its SHA-256 when it is whole.
// decided says the publication already has an outcome: nothing more is needed.
func (h Home) Stage(d org.Declaration, here string, c Caller, id, sum string, offset int64, data []byte) (have int64, decided bool, err error) {
	if err := Admit(d, here, c); err != nil {
		return 0, false, err
	}

	if !ValidOpID(id) || !shaRe.MatchString(sum) {
		return 0, false, errors.New("an operation id and a sha256")
	}

	if len(data) > StageMax {
		return 0, false, fmt.Errorf("a chunk of %s: a chunk is at most %s", FormatSize(int64(len(data))), FormatSize(StageMax))
	}

	if _, err := h.outcome(id); err == nil {
		return 0, true, nil
	}

	dir := h.incoming(c.Node, id)

	raw, err := os.ReadFile(filepath.Join(dir, opFile))
	if err != nil {
		return 0, false, fmt.Errorf("operation %s: home holds no publication of it waiting for content (publish it first)", id)
	}

	op, err := Decode(raw)
	if err != nil {
		return 0, false, err
	}

	size := int64(-1)

	for _, it := range op.Items {
		if it.Action == ActionPut && it.SHA256 == sum {
			size = it.Size
		}
	}

	if size < 0 {
		return 0, false, fmt.Errorf("operation %s puts no content of sha256 %s", id, sum)
	}

	whole := filepath.Join(dir, sum)
	if _, err := os.Stat(whole); err == nil {
		return size, false, nil
	}

	part := whole + ".part"

	var cur int64
	if fi, err := os.Stat(part); err == nil {
		cur = fi.Size()
	}

	if offset != cur || cur+int64(len(data)) > size {
		return cur, false, nil
	}

	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, false, err
	}

	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}

	if werr != nil {
		return 0, false, werr
	}

	cur += int64(len(data))
	if cur < size {
		return cur, false, nil
	}

	b, err := os.ReadFile(part)
	if err != nil {
		return 0, false, err
	}

	if Sum(b) != sum {
		_ = os.Remove(part)

		return 0, false, fmt.Errorf("content %s: what arrived does not hash to it; it is sent again", shortRev(sum))
	}

	if err := os.Rename(part, whole); err != nil {
		return 0, false, err
	}

	return size, false, nil
}

// sweep takes away content uploaded for publications that never came back to be decided, after a day.
func (h Home) sweep() {
	nodes, _ := os.ReadDir(filepath.Join(h.Dir, "incoming"))

	for _, n := range nodes {
		ops, _ := os.ReadDir(filepath.Join(h.Dir, "incoming", n.Name()))

		for _, o := range ops {
			if fi, err := o.Info(); err == nil && time.Since(fi.ModTime()) > 24*time.Hour {
				_ = os.RemoveAll(filepath.Join(h.Dir, "incoming", n.Name(), o.Name()))
			}
		}
	}
}

// usage is what the space takes at home: the head's files, the history, and the room the publications waiting for their
// content hold in staging (but for the publication being decided, whose puts count in full).
func (h Home) usage(id, node string, manifest map[string]manifestEntry) (Usage, error) {
	var u Usage

	for _, e := range manifest {
		u.Live += e.Size
	}

	var err error
	if u.History, err = dirSize(h.repo()); err != nil {
		return Usage{}, err
	}

	if u.Staging, err = h.waiting(node, id); err != nil {
		return Usage{}, err
	}

	return u, nil
}

// count adds what home takes on its node to u, when this node is the space's home: the repository for the history (the
// size it has now, not the one the copy's last refresh was told), and the uploads it waits for and the content a landing
// is writing as staging. Home's own checks are the space's (usage); this is the node's share of them. It reads them under
// home's lock: a landing moves its content from tmp into the repository, and a count read across that would find it in
// neither.
func (h Home) count(u *Usage) error {
	if _, err := os.Stat(h.repo()); errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	var history, waiting, landing int64

	err := h.lock(func() error {
		var err error
		if history, err = dirSize(h.repo()); err != nil {
			return err
		}

		if waiting, err = h.waiting("", ""); err != nil {
			return err
		}

		landing, err = dirSize(filepath.Join(h.Dir, "tmp"))

		return err
	})
	if err != nil {
		return err
	}

	u.History = history
	u.Staging += waiting + landing

	return nil
}

// waiting is the room staging takes at home but for op id of node: a publication told Need holds its operation and
// the whole of every content it puts from that moment, however much has arrived, so uploads in any order, from any
// session, stay within what the decisions that let them in counted. Anything else under incoming counts as it lies.
func (h Home) waiting(node, id string) (int64, error) {
	root := filepath.Join(h.Dir, "incoming")

	nodes, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}

	if err != nil {
		return 0, err
	}

	var n int64

	for _, nd := range nodes {
		dir := filepath.Join(root, nd.Name())

		if !nd.IsDir() {
			size, err := dirSize(dir)
			if err != nil {
				return 0, err
			}

			n += size

			continue
		}

		ops, err := os.ReadDir(dir)
		if err != nil {
			return 0, err
		}

		for _, o := range ops {
			if nd.Name() == node && o.Name() == id {
				continue
			}

			size, err := held(filepath.Join(dir, o.Name()))
			if err != nil {
				return 0, err
			}

			n += size
		}
	}

	return n, nil
}

// held is the room the publication waiting in dir holds: its reserve, or what dir holds when that is more or the
// operation there does not read.
func held(dir string) (int64, error) {
	size, err := dirSize(dir)
	if err != nil {
		return 0, err
	}

	raw, err := os.ReadFile(filepath.Join(dir, opFile))
	if err != nil {
		return size, nil //nolint:nilerr // no operation that reads: what lies there is what it takes
	}

	op, err := Decode(raw)
	if err != nil {
		return size, nil //nolint:nilerr // as above
	}

	return max(size, reserve(op, raw)), nil
}

// reserve is the room a publication waiting for its content holds in staging: its operation and each content it puts,
// whole.
func reserve(op Operation, raw []byte) int64 {
	n := int64(len(raw))

	seen := map[string]bool{}

	for _, it := range op.Items {
		if it.Action == ActionPut && !seen[it.SHA256] {
			seen[it.SHA256] = true
			n += it.Size
		}
	}

	return n
}

// land writes the operation into the history as pl plans it: its content as objects, its tree, its commit, the head's
// manifest, and last the branch, moved from head to the new revision in one step. The manifest of the head it replaces
// stays until the next landing, so a client reading that head in pages finds it; older ones go.
func (h Home) land(ctx context.Context, c Caller, op Operation, hash, head string, manifest map[string]manifestEntry, pl plan,
	content map[string][]byte) (string, error) {
	tmp := filepath.Join(h.Dir, "tmp")
	if err := fsx.MkdirAll(tmp, 0o700); err != nil {
		return "", err
	}

	dir, err := os.MkdirTemp(tmp, "blobs-")
	if err != nil {
		return "", err
	}

	defer func() { _ = os.RemoveAll(dir) }()

	sums := make([]string, 0, len(content))
	for s := range content {
		sums = append(sums, s)
	}

	sort.Strings(sums)

	paths := make([]string, 0, len(sums))

	for _, s := range sums {
		p := filepath.Join(dir, s)
		if err := os.WriteFile(p, content[s], 0o600); err != nil {
			return "", err
		}

		paths = append(paths, p)
	}

	oids, err := h.hashObjects(ctx, paths)
	if err != nil {
		return "", err
	}

	oidOf := maps.Clone(pl.oids)
	for i, s := range sums {
		oidOf[s] = oids[i]
	}

	next := maps.Clone(manifest)

	changes := map[string]string{}

	for _, it := range pl.items {
		switch it.Action {
		case ActionPut:
			next[it.Path] = manifestEntry{Size: it.Size, SHA256: it.SHA256, OID: oidOf[it.SHA256]}
			changes[it.Path] = oidOf[it.SHA256]
		case ActionRm:
			delete(next, it.Path)
			changes[it.Path] = ""
		case ActionMv:
			e := next[it.From]
			delete(next, it.From)
			next[it.Path] = e
			changes[it.From] = ""
			changes[it.Path] = e.OID
		}
	}

	tree, err := h.writeTree(ctx, head, changes)
	if err != nil {
		return "", err
	}

	at := now()
	meta := revisionMeta{V: Version, OpID: op.OpID, Hash: hash, Role: reportedRole(c.Role), Node: c.Node, Crew: c.Crew, At: at,
		Items: pl.items, Conflicts: pl.conflicts}
	if meta.Items == nil {
		meta.Items = []Item{}
	}

	rawMeta, err := json.Marshal(meta)
	if err != nil {
		return "", err
	}

	msg := clipLine(op.Describe(), 200) + "\n\n" + metaPrefix + string(rawMeta) + "\n"

	rev, err := h.commitTree(ctx, tree, head, c.String(), at, msg)
	if err != nil {
		return "", err
	}

	if err := h.writeManifest(rev, next); err != nil {
		return "", err
	}

	if err := h.moveRef(ctx, rev, head); err != nil {
		_ = os.Remove(h.manifestPath(rev))

		return "", err
	}

	h.pruneManifests(rev, head)

	return rev, nil
}

// pruneManifests takes away every manifest but those of keep: one a crash left beside a head that never moved, or one a
// read of an older head rebuilt.
func (h Home) pruneManifests(keep ...string) {
	names, _ := os.ReadDir(filepath.Dir(h.manifestPath("x")))

	for _, n := range names {
		rev, ok := strings.CutSuffix(n.Name(), ".json")
		if !ok || slices.Contains(keep, rev) {
			continue
		}

		_ = os.Remove(filepath.Join(filepath.Dir(h.manifestPath("x")), n.Name()))
	}
}

func clipLine(s string, n int) string {
	if len(s) <= n {
		return s
	}

	return s[:n] + "…"
}

func (h Home) manifestPath(rev string) string { return filepath.Join(h.Dir, "manifests", rev+".json") }

func (h Home) writeManifest(rev string, m map[string]manifestEntry) error {
	if err := fsx.MkdirAll(filepath.Dir(h.manifestPath(rev)), 0o700); err != nil {
		return err
	}

	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}

	return fsx.WriteFile(h.manifestPath(rev), raw, 0o600)
}

// manifest is the files of rev with their SHA-256: kept beside the head; rebuilt from the history when it is not there
// (a crash between the head's move and the manifest's write, or a manifest lost).
func (h Home) manifest(ctx context.Context, rev string) (map[string]manifestEntry, error) {
	out := map[string]manifestEntry{}
	if rev == "" {
		return out, nil
	}

	if raw, err := os.ReadFile(h.manifestPath(rev)); err == nil {
		if err := json.Unmarshal(raw, &out); err == nil {
			return out, nil
		}
	}

	files, err := h.lsTree(ctx, rev)
	if err != nil {
		return nil, err
	}

	paths := make([]string, 0, len(files))
	oids := make([]string, 0, len(files))

	for p, e := range files {
		paths = append(paths, p)
		oids = append(oids, e.oid)
	}

	sums, err := h.sumObjects(ctx, oids)
	if err != nil {
		return nil, err
	}

	for i, p := range paths {
		out[p] = sums[i]
	}

	return out, h.writeManifest(rev, out)
}

// Head is the space as home has it now, for c: its head revision, the size of its history, and its files, sorted by
// path. A rev names an earlier head instead, one the history holds on the way to now: a client that reads a head in
// pages reads every page of the same one, whatever lands meanwhile.
func (h Home) Head(ctx context.Context, d org.Declaration, here string, c Caller, rev string) (HeadInfo, error) {
	if err := Admit(d, here, c); err != nil {
		return HeadInfo{}, err
	}

	if rev != "" && !revRe.MatchString(rev) {
		return HeadInfo{}, fmt.Errorf("%q is not a revision", rev)
	}

	if _, err := os.Stat(h.repo()); errors.Is(err, fs.ErrNotExist) {
		if rev != "" {
			return HeadInfo{}, fmt.Errorf("space %s has no revision %s: its history is empty", h.Org, rev)
		}

		return HeadInfo{Files: []File{}}, nil
	}

	head, err := h.head(ctx)
	if err != nil {
		return HeadInfo{}, err
	}

	if rev != "" && rev != head {
		if !h.isAncestor(ctx, rev, head) {
			return HeadInfo{}, fmt.Errorf("space %s has no revision %s on the way to its head", h.Org, rev)
		}

		head = rev
	}

	m, err := h.manifest(ctx, head)
	if err != nil {
		return HeadInfo{}, err
	}

	info := HeadInfo{Rev: head, Files: make([]File, 0, len(m))}

	for p, e := range m {
		info.Files = append(info.Files, File{Path: p, Size: e.Size, SHA256: e.SHA256})
	}

	sort.Slice(info.Files, func(a, b int) bool { return info.Files[a].Path < info.Files[b].Path })

	if info.History, err = dirSize(h.repo()); err != nil {
		return HeadInfo{}, err
	}

	return info, nil
}

// LogMax is the most revisions one Log gives.
const LogMax = 200

// Log is the revisions after since, oldest first, at most LogMax of them, and whether more follow. A since that is not in
// the history (a copy of another home's) gives the history from its start.
func (h Home) Log(ctx context.Context, d org.Declaration, here string, c Caller, since string) ([]Revision, bool, error) {
	if err := Admit(d, here, c); err != nil {
		return nil, false, err
	}

	if _, err := os.Stat(h.repo()); errors.Is(err, fs.ErrNotExist) {
		return []Revision{}, false, nil
	}

	head, err := h.head(ctx)
	if err != nil {
		return nil, false, err
	}

	if since != "" && !h.isAncestor(ctx, since, head) {
		since = ""
	}

	ids, err := h.revList(ctx, since, head)
	if err != nil {
		return nil, false, err
	}

	more := len(ids) > LogMax
	if more {
		ids = ids[:LogMax]
	}

	revs, err := h.revisions(ctx, ids)

	return revs, more, err
}

// Read is a chunk of a file of the head, by its SHA-256, for c: at most max bytes from offset, and its whole size. A rev
// names an earlier head instead, one the history holds on the way to now: the content a line names at that revision is
// read so, after a later one changed or removed it. Only what that revision holds is read.
func (h Home) Read(ctx context.Context, d org.Declaration, here string, c Caller, rev, sum string, offset int64, max int) ([]byte, int64, error) {
	if err := Admit(d, here, c); err != nil {
		return nil, 0, err
	}

	if rev != "" && !revRe.MatchString(rev) {
		return nil, 0, fmt.Errorf("%q is not a revision", rev)
	}

	head, err := h.head(ctx)
	if err != nil {
		return nil, 0, err
	}

	if rev != "" && rev != head {
		if !h.isAncestor(ctx, rev, head) {
			return nil, 0, fmt.Errorf("space %s has no revision %s on the way to its head", h.Org, rev)
		}

		head = rev
	}

	m, err := h.manifest(ctx, head)
	if err != nil {
		return nil, 0, err
	}

	oid := ""

	for _, e := range m {
		if e.SHA256 == sum {
			oid = e.OID

			break
		}
	}

	if oid == "" {
		return nil, 0, fmt.Errorf("revision %s of space %s holds no content of sha256 %s", shortRev(head), h.Org, sum)
	}

	got, err := h.catFile(ctx, []string{oid})
	if err != nil {
		return nil, 0, err
	}

	b := got[0]
	if offset < 0 || offset > int64(len(b)) {
		return nil, 0, fmt.Errorf("offset %d of a content of %d bytes", offset, len(b))
	}

	end := min(int64(len(b)), offset+int64(max))

	return b[offset:end], int64(len(b)), nil
}

// meta is what the commit rev's message carries.
func (h Home) meta(ctx context.Context, rev string) (revisionMeta, error) {
	got, err := h.catFile(ctx, []string{rev})
	if err != nil {
		return revisionMeta{}, err
	}

	_, meta := parseCommit(got[0])

	return meta, nil
}

// revisions reads the commits ids as clients get them.
func (h Home) revisions(ctx context.Context, ids []string) ([]Revision, error) {
	got, err := h.catFile(ctx, ids)
	if err != nil {
		return nil, err
	}

	out := make([]Revision, 0, len(ids))

	for i, raw := range got {
		parent, meta := parseCommit(raw)
		out = append(out, Revision{Rev: ids[i], Parent: parent, OpID: meta.OpID, Role: meta.Role, Node: meta.Node, Crew: meta.Crew,
			At: meta.At, Items: meta.Items, Conflicts: meta.Conflicts})
	}

	return out, nil
}

// parseCommit reads a commit's first parent and the meta its message carries (zero when it carries none).
func parseCommit(raw []byte) (string, revisionMeta) {
	header, msg, _ := bytes.Cut(raw, []byte("\n\n"))

	parent := ""

	for line := range strings.SplitSeq(string(header), "\n") {
		if p, ok := strings.CutPrefix(line, "parent "); ok && parent == "" {
			parent = p
		}
	}

	var meta revisionMeta

	for line := range strings.SplitSeq(string(msg), "\n") {
		if j, ok := strings.CutPrefix(line, metaPrefix); ok {
			_ = json.Unmarshal([]byte(j), &meta)
		}
	}

	return parent, meta
}

// shortRev is the first 12 characters of a revision, or "none" for none.
func shortRev(rev string) string {
	switch {
	case rev == "":
		return "none"
	case len(rev) > 12:
		return rev[:12]
	}

	return rev
}
